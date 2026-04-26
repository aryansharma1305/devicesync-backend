package driver

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"devicesync/internal/auth"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestService(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T, env *driverTestEnv)
	}{
		{
			name: "GetDriver known vendor device",
			run: func(t *testing.T, env *driverTestEnv) {
				info, err := env.svc.GetDriver(context.Background(), env.vendorID, env.deviceID)
				require.NoError(t, err)
				require.Equal(t, env.vendorID, info.VendorID)
				require.Equal(t, env.deviceID, info.DeviceID)
				require.Equal(t, "7.00.1126", info.RecommendedDriver)
				require.Equal(t, "low", info.RiskLevel)
				require.Contains(t, info.DownloadURL, env.vendorID+"/"+env.deviceID+"/7.00.1126")
				require.Empty(t, info.Checksum)
			},
		},
		{
			name: "GetDriver unknown vendor device",
			run: func(t *testing.T, env *driverTestEnv) {
				_, err := env.svc.GetDriver(context.Background(), "ffff-"+env.prefix, "ffff")
				requireServiceError(t, err, "DEVICE_NOT_FOUND")
			},
		},
		{
			name: "GetDriver vendor exists but device does not",
			run: func(t *testing.T, env *driverTestEnv) {
				_, err := env.svc.GetDriver(context.Background(), env.vendorID, "ffff")
				requireServiceError(t, err, "DEVICE_NOT_FOUND")
			},
		},
	}

	for index := range tests {
		tt := tests[index]
		t.Run(tt.name, func(t *testing.T) {
			env := newDriverTestEnv(t)
			tt.run(t, env)
		})
	}
}

func TestHandler(t *testing.T) {
	tests := []struct {
		name           string
		path           func(env *driverTestEnv) string
		expectedStatus int
		expectedCode   string
	}{
		{
			name: "happy path",
			path: func(env *driverTestEnv) string {
				return "/api/v1/agent/drivers/" + env.vendorID + "/" + env.deviceID
			},
			expectedStatus: http.StatusOK,
		},
		{
			name: "unknown device",
			path: func(env *driverTestEnv) string {
				return "/api/v1/agent/drivers/ffff-" + env.prefix + "/ffff"
			},
			expectedStatus: http.StatusNotFound,
			expectedCode:   "DEVICE_NOT_FOUND",
		},
	}

	for index := range tests {
		tt := tests[index]
		t.Run(tt.name, func(t *testing.T) {
			env := newDriverTestEnv(t)
			router := gin.New()
			router.GET("/api/v1/agent/drivers/:vendor_id/:device_id", auth.RequireAPIKey(env.db), Handler(env.svc))

			request := httptest.NewRequest(http.MethodGet, tt.path(env), nil)
			request.Header.Set("Authorization", "Bearer "+env.rawAPIKey)
			response := httptest.NewRecorder()

			router.ServeHTTP(response, request)

			require.Equal(t, tt.expectedStatus, response.Code)
			if tt.expectedCode != "" {
				require.Contains(t, response.Body.String(), `"code":"`+tt.expectedCode+`"`)
				return
			}

			require.Contains(t, response.Body.String(), `"vendor_id":"`+env.vendorID+`"`)
			require.Contains(t, response.Body.String(), `"device_id":"`+env.deviceID+`"`)
			require.Contains(t, response.Body.String(), `"recommended_driver":"7.00.1126"`)
		})
	}
}

type driverTestEnv struct {
	db        *pgxpool.Pool
	svc       *Service
	orgID     string
	machineID string
	rawAPIKey string
	prefix    string
	vendorID  string
	deviceID  string
}

func newDriverTestEnv(t *testing.T) *driverTestEnv {
	t.Helper()

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}

	gin.SetMode(gin.TestMode)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	dbPool, err := pgxpool.New(ctx, databaseURL)
	require.NoError(t, err)

	prefix := "driver-test-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	rawAPIKey := prefix + "-raw-key"
	hash, err := bcrypt.GenerateFromPassword([]byte(rawAPIKey), bcrypt.MinCost)
	require.NoError(t, err)

	var orgID uuid.UUID
	err = dbPool.QueryRow(ctx, `
		INSERT INTO orgs (name, plan, api_key_hash)
		VALUES ($1, 'free', $2)
		RETURNING id
	`, prefix+" org", string(hash)).Scan(&orgID)
	require.NoError(t, err)

	var machineID uuid.UUID
	err = dbPool.QueryRow(ctx, `
		INSERT INTO machines (machine_hash, os, os_version, org_id)
		VALUES ($1, 'darwin', '14.4.1', $2)
		RETURNING id
	`, prefix+"-machine", orgID).Scan(&machineID)
	require.NoError(t, err)

	vendorID := "046d-" + prefix
	deviceID := "c52b"
	_, err = dbPool.Exec(ctx, `
		INSERT INTO compatibility
			(vendor_id, device_id, os_version, recommended_driver, avg_score, risk_level, sample_count)
		VALUES ($1, $2, '14.4.1', '7.00.1126', 1.0, 'low', 1)
	`, vendorID, deviceID)
	require.NoError(t, err)

	env := &driverTestEnv{
		db:        dbPool,
		svc:       NewService(dbPool),
		orgID:     orgID.String(),
		machineID: machineID.String(),
		rawAPIKey: rawAPIKey,
		prefix:    prefix,
		vendorID:  vendorID,
		deviceID:  deviceID,
	}

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		env.cleanup(cleanupCtx, t)
	})

	return env
}

func (env *driverTestEnv) cleanup(ctx context.Context, t *testing.T) {
	t.Helper()

	_, err := env.db.Exec(ctx, "DELETE FROM compatibility WHERE vendor_id=$1", env.vendorID)
	require.NoError(t, err)
	_, err = env.db.Exec(ctx, "DELETE FROM orgs WHERE id=$1", env.orgID)
	require.NoError(t, err)
	env.db.Close()
}

func requireServiceError(t *testing.T, err error, expectedCode string) {
	t.Helper()

	var serviceErr *ServiceError
	require.True(t, errors.As(err, &serviceErr), "expected ServiceError, got %v", err)
	require.Equal(t, expectedCode, serviceErr.Code)
}
