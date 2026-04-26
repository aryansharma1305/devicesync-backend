package fleet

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
)

func TestService(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T, env *fleetTestEnv)
	}{
		{
			name: "ListDevices no filter no cursor",
			run: func(t *testing.T, env *fleetTestEnv) {
				rows, nextCursor, err := env.svc.ListDevices(context.Background(), env.orgID, "", 20, "")
				require.NoError(t, err)
				require.Len(t, rows, 4)
				require.Empty(t, nextCursor)
			},
		},
		{
			name: "ListDevices limit two",
			run: func(t *testing.T, env *fleetTestEnv) {
				rows, nextCursor, err := env.svc.ListDevices(context.Background(), env.orgID, "", 2, "")
				require.NoError(t, err)
				require.Len(t, rows, 2)
				require.NotEmpty(t, nextCursor)
				_, err = uuid.Parse(nextCursor)
				require.NoError(t, err)
			},
		},
		{
			name: "ListDevices after cursor",
			run: func(t *testing.T, env *fleetTestEnv) {
				firstRows, nextCursor, err := env.svc.ListDevices(context.Background(), env.orgID, "", 2, "")
				require.NoError(t, err)
				require.Len(t, firstRows, 2)
				require.NotEmpty(t, nextCursor)

				rows, finalCursor, err := env.svc.ListDevices(context.Background(), env.orgID, nextCursor, 2, "")
				require.NoError(t, err)
				require.Len(t, rows, 2)
				require.Empty(t, finalCursor)
			},
		},
		{
			name: "ListDevices low risk filter",
			run: func(t *testing.T, env *fleetTestEnv) {
				rows, nextCursor, err := env.svc.ListDevices(context.Background(), env.orgID, "", 20, "low")
				require.NoError(t, err)
				require.Empty(t, nextCursor)
				require.NotEmpty(t, rows)
				for index := range rows {
					require.Equal(t, "low", rows[index].RiskLevel)
				}
			},
		},
		{
			name: "ListDevices unknown risk filter",
			run: func(t *testing.T, env *fleetTestEnv) {
				rows, nextCursor, err := env.svc.ListDevices(context.Background(), env.orgID, "", 20, "unknown")
				require.NoError(t, err)
				require.Empty(t, nextCursor)
				require.Len(t, rows, 1)
				require.Equal(t, "unknown", rows[0].RiskLevel)
			},
		},
		{
			name: "GetSummary correct counts",
			run: func(t *testing.T, env *fleetTestEnv) {
				row, err := env.svc.GetSummary(context.Background(), env.orgID)
				require.NoError(t, err)
				require.Equal(t, SummaryRow{
					TotalDevices: 4,
					LowRisk:      1,
					MediumRisk:   1,
					HighRisk:     1,
					UnknownRisk:  1,
				}, row)
			},
		},
		{
			name: "ListMachines returns both machines",
			run: func(t *testing.T, env *fleetTestEnv) {
				rows, nextCursor, err := env.svc.ListMachines(context.Background(), env.orgID, "", 20)
				require.NoError(t, err)
				require.Len(t, rows, 2)
				require.Empty(t, nextCursor)
			},
		},
		{
			name: "ListMachines limit one",
			run: func(t *testing.T, env *fleetTestEnv) {
				rows, nextCursor, err := env.svc.ListMachines(context.Background(), env.orgID, "", 1)
				require.NoError(t, err)
				require.Len(t, rows, 1)
				require.NotEmpty(t, nextCursor)
			},
		},
		{
			name: "GetMachine known machine",
			run: func(t *testing.T, env *fleetTestEnv) {
				row, err := env.svc.GetMachine(context.Background(), env.orgID, env.machineOneID)
				require.NoError(t, err)
				require.Equal(t, env.machineOneID, row.ID)
				require.Len(t, row.Devices, 3)
			},
		},
		{
			name: "GetMachine wrong org id",
			run: func(t *testing.T, env *fleetTestEnv) {
				_, err := env.svc.GetMachine(context.Background(), env.otherOrgID, env.machineOneID)
				requireServiceError(t, err, "MACHINE_NOT_FOUND")
			},
		},
		{
			name: "GetMachine non existent machine id",
			run: func(t *testing.T, env *fleetTestEnv) {
				_, err := env.svc.GetMachine(context.Background(), env.orgID, "00000000-0000-0000-0000-000000000000")
				requireServiceError(t, err, "MACHINE_NOT_FOUND")
			},
		},
	}

	for index := range tests {
		tt := tests[index]
		t.Run(tt.name, func(t *testing.T) {
			env := newFleetTestEnv(t)
			tt.run(t, env)
		})
	}
}

func TestHandler(t *testing.T) {
	tests := []struct {
		name           string
		method         string
		path           func(env *fleetTestEnv) string
		register       func(router *gin.Engine, svc *Service)
		expectedStatus int
		expectedCode   string
		expectedBody   string
	}{
		{
			name:   "ListDevices valid JWT",
			method: http.MethodGet,
			path: func(env *fleetTestEnv) string {
				return "/api/v1/fleet/devices"
			},
			register: func(router *gin.Engine, svc *Service) {
				router.GET("/api/v1/fleet/devices", auth.RequireJWT(), ListDevicesHandler(svc))
			},
			expectedStatus: http.StatusOK,
			expectedBody:   `"data":`,
		},
		{
			name:   "GetSummary valid JWT",
			method: http.MethodGet,
			path: func(env *fleetTestEnv) string {
				return "/api/v1/fleet/summary"
			},
			register: func(router *gin.Engine, svc *Service) {
				router.GET("/api/v1/fleet/summary", auth.RequireJWT(), GetSummaryHandler(svc))
			},
			expectedStatus: http.StatusOK,
			expectedBody:   `"total_devices":`,
		},
		{
			name:   "GetMachine known id",
			method: http.MethodGet,
			path: func(env *fleetTestEnv) string {
				return "/api/v1/fleet/machines/" + env.machineOneID
			},
			register: func(router *gin.Engine, svc *Service) {
				router.GET("/api/v1/fleet/machines/:id", auth.RequireJWT(), GetMachineHandler(svc))
			},
			expectedStatus: http.StatusOK,
			expectedBody:   `"devices":`,
		},
		{
			name:   "GetMachine unknown id",
			method: http.MethodGet,
			path: func(env *fleetTestEnv) string {
				return "/api/v1/fleet/machines/00000000-0000-0000-0000-000000000000"
			},
			register: func(router *gin.Engine, svc *Service) {
				router.GET("/api/v1/fleet/machines/:id", auth.RequireJWT(), GetMachineHandler(svc))
			},
			expectedStatus: http.StatusNotFound,
			expectedCode:   "MACHINE_NOT_FOUND",
		},
	}

	for index := range tests {
		tt := tests[index]
		t.Run(tt.name, func(t *testing.T) {
			env := newFleetTestEnv(t)
			token, err := auth.IssueToken("fleet-test-user", env.orgID)
			require.NoError(t, err)

			router := gin.New()
			tt.register(router, env.svc)

			request := httptest.NewRequest(tt.method, tt.path(env), nil)
			request.Header.Set("Authorization", "Bearer "+token)
			response := httptest.NewRecorder()

			router.ServeHTTP(response, request)

			require.Equal(t, tt.expectedStatus, response.Code)
			if tt.expectedCode != "" {
				require.Contains(t, response.Body.String(), `"code":"`+tt.expectedCode+`"`)
				return
			}
			require.Contains(t, response.Body.String(), tt.expectedBody)
		})
	}
}

type fleetTestEnv struct {
	db           *pgxpool.Pool
	svc          *Service
	orgID        string
	otherOrgID   string
	machineOneID string
	machineTwoID string
	prefix       string
}

func newFleetTestEnv(t *testing.T) *fleetTestEnv {
	t.Helper()

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}

	t.Setenv("JWT_SECRET", "fleet-test-secret")
	gin.SetMode(gin.TestMode)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	dbPool, err := pgxpool.New(ctx, databaseURL)
	require.NoError(t, err)

	prefix := "fleet-test-" + strings.ReplaceAll(uuid.NewString(), "-", "")

	orgID := insertFleetOrg(t, dbPool, prefix+" org")
	otherOrgID := insertFleetOrg(t, dbPool, prefix+" other org")
	machineOneID := insertFleetMachine(t, dbPool, prefix+"-machine-1", orgID)
	machineTwoID := insertFleetMachine(t, dbPool, prefix+"-machine-2", orgID)

	insertFleetDevice(t, dbPool, machineOneID, prefix+"-low", "dev-low", "USB", "Low Device", "1.0.0")
	insertFleetDevice(t, dbPool, machineOneID, prefix+"-medium", "dev-medium", "PCI", "Medium Device", "1.0.0")
	insertFleetDevice(t, dbPool, machineOneID, prefix+"-unknown", "dev-unknown", "Bluetooth", "Unknown Device", "1.0.0")
	insertFleetDevice(t, dbPool, machineTwoID, prefix+"-high", "dev-high", "Network", "High Device", "1.0.0")

	insertFleetCompat(t, dbPool, prefix+"-low", "dev-low", "14.4.1", "low", 1.0)
	insertFleetCompat(t, dbPool, prefix+"-medium", "dev-medium", "14.4.1", "medium", 0.5)
	insertFleetCompat(t, dbPool, prefix+"-high", "dev-high", "14.4.1", "high", 0.0)

	env := &fleetTestEnv{
		db:           dbPool,
		svc:          NewService(dbPool),
		orgID:        orgID,
		otherOrgID:   otherOrgID,
		machineOneID: machineOneID,
		machineTwoID: machineTwoID,
		prefix:       prefix,
	}

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		env.cleanup(cleanupCtx, t)
	})

	return env
}

func insertFleetOrg(t *testing.T, dbPool *pgxpool.Pool, name string) string {
	t.Helper()

	var orgID uuid.UUID
	err := dbPool.QueryRow(context.Background(), `
		INSERT INTO orgs (name, plan, api_key_hash)
		VALUES ($1, 'free', $2)
		RETURNING id
	`, name, name+"-hash").Scan(&orgID)
	require.NoError(t, err)
	return orgID.String()
}

func insertFleetMachine(t *testing.T, dbPool *pgxpool.Pool, machineHash string, orgID string) string {
	t.Helper()

	var machineID uuid.UUID
	err := dbPool.QueryRow(context.Background(), `
		INSERT INTO machines (machine_hash, os, os_version, org_id)
		VALUES ($1, 'darwin', '14.4.1', $2)
		RETURNING id
	`, machineHash, orgID).Scan(&machineID)
	require.NoError(t, err)
	return machineID.String()
}

func insertFleetDevice(t *testing.T, dbPool *pgxpool.Pool, machineID, vendorID, deviceID, class, name, currentDriver string) {
	t.Helper()

	_, err := dbPool.Exec(context.Background(), `
		INSERT INTO devices (machine_id, vendor_id, device_id, class, name, current_driver, status)
		VALUES ($1, $2, $3, $4, $5, $6, 'unknown')
	`, machineID, vendorID, deviceID, class, name, currentDriver)
	require.NoError(t, err)
}

func insertFleetCompat(t *testing.T, dbPool *pgxpool.Pool, vendorID, deviceID, osVersion, riskLevel string, avgScore float64) {
	t.Helper()

	_, err := dbPool.Exec(context.Background(), `
		INSERT INTO compatibility (vendor_id, device_id, os_version, recommended_driver, avg_score, risk_level, sample_count)
		VALUES ($1, $2, $3, 'fleet-driver', $4, $5, 1)
	`, vendorID, deviceID, osVersion, avgScore, riskLevel)
	require.NoError(t, err)
}

func (env *fleetTestEnv) cleanup(ctx context.Context, t *testing.T) {
	t.Helper()

	_, err := env.db.Exec(ctx, "DELETE FROM compatibility WHERE vendor_id LIKE $1", env.prefix+"%")
	require.NoError(t, err)
	_, err = env.db.Exec(ctx, "DELETE FROM orgs WHERE id=$1 OR id=$2", env.orgID, env.otherOrgID)
	require.NoError(t, err)
	env.db.Close()
}

func requireServiceError(t *testing.T, err error, expectedCode string) {
	t.Helper()

	var serviceErr *ServiceError
	require.True(t, errors.As(err, &serviceErr), "expected ServiceError, got %v", err)
	require.Equal(t, expectedCode, serviceErr.Code)
}
