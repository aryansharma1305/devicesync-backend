package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"devicesync/internal/auth"
	"devicesync/internal/models"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestService(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T, env *scanTestEnv)
	}{
		{
			name: "UpsertMachine new machine",
			run: func(t *testing.T, env *scanTestEnv) {
				ctx := context.Background()
				machineHash := env.prefix + "-new-machine"

				machineID, err := env.svc.UpsertMachine(ctx, env.orgID, machineHash, "darwin", "14.4.1")
				require.NoError(t, err)
				require.NotEmpty(t, machineID)
				_, err = uuid.Parse(machineID)
				require.NoError(t, err)

				var count int
				err = env.db.QueryRow(ctx, "SELECT COUNT(*) FROM machines WHERE id=$1 AND machine_hash=$2", machineID, machineHash).Scan(&count)
				require.NoError(t, err)
				require.Equal(t, 1, count)
			},
		},
		{
			name: "UpsertMachine existing machine",
			run: func(t *testing.T, env *scanTestEnv) {
				ctx := context.Background()
				machineHash := env.prefix + "-existing-machine"

				firstID, err := env.svc.UpsertMachine(ctx, env.orgID, machineHash, "darwin", "14.4.1")
				require.NoError(t, err)

				var firstSeen time.Time
				err = env.db.QueryRow(ctx, "SELECT last_seen FROM machines WHERE id=$1", firstID).Scan(&firstSeen)
				require.NoError(t, err)

				time.Sleep(10 * time.Millisecond)

				secondID, err := env.svc.UpsertMachine(ctx, env.orgID, machineHash, "darwin", "14.4.1")
				require.NoError(t, err)
				require.Equal(t, firstID, secondID)

				var secondSeen time.Time
				err = env.db.QueryRow(ctx, "SELECT last_seen FROM machines WHERE id=$1", secondID).Scan(&secondSeen)
				require.NoError(t, err)
				require.True(t, secondSeen.After(firstSeen))
			},
		},
		{
			name: "UpsertDevices new devices",
			run: func(t *testing.T, env *scanTestEnv) {
				ctx := context.Background()
				machineID := env.createMachine(t, env.prefix+"-devices-new")
				devices := []models.DeviceInput{
					{VendorID: env.prefix + "-046d", DeviceID: "c52b", Class: "USB", Name: "Receiver", CurrentDriver: "7.00.1126"},
					{VendorID: env.prefix + "-8086", DeviceID: "a123", Class: "PCI", Name: "Network", CurrentDriver: "1.0.0"},
				}

				err := env.svc.UpsertDevices(ctx, machineID, devices)
				require.NoError(t, err)

				var count int
				err = env.db.QueryRow(ctx, "SELECT COUNT(*) FROM devices WHERE machine_id=$1", machineID).Scan(&count)
				require.NoError(t, err)
				require.Equal(t, 2, count)
			},
		},
		{
			name: "UpsertDevices existing devices",
			run: func(t *testing.T, env *scanTestEnv) {
				ctx := context.Background()
				machineID := env.createMachine(t, env.prefix+"-devices-existing")
				firstDevices := []models.DeviceInput{
					{VendorID: env.prefix + "-046d", DeviceID: "c52b", Class: "USB", Name: "Receiver", CurrentDriver: "old-driver"},
				}
				err := env.svc.UpsertDevices(ctx, machineID, firstDevices)
				require.NoError(t, err)

				var firstUpdatedAt time.Time
				err = env.db.QueryRow(ctx, `
					SELECT updated_at FROM devices
					WHERE machine_id=$1 AND vendor_id=$2 AND device_id=$3
				`, machineID, firstDevices[0].VendorID, firstDevices[0].DeviceID).Scan(&firstUpdatedAt)
				require.NoError(t, err)

				time.Sleep(10 * time.Millisecond)

				secondDevices := []models.DeviceInput{
					{VendorID: firstDevices[0].VendorID, DeviceID: firstDevices[0].DeviceID, Class: "USB", Name: "Receiver", CurrentDriver: "new-driver"},
				}
				err = env.svc.UpsertDevices(ctx, machineID, secondDevices)
				require.NoError(t, err)

				var currentDriver string
				var secondUpdatedAt time.Time
				err = env.db.QueryRow(ctx, `
					SELECT current_driver, updated_at FROM devices
					WHERE machine_id=$1 AND vendor_id=$2 AND device_id=$3
				`, machineID, secondDevices[0].VendorID, secondDevices[0].DeviceID).Scan(&currentDriver, &secondUpdatedAt)
				require.NoError(t, err)
				require.Equal(t, "new-driver", currentDriver)
				require.True(t, secondUpdatedAt.After(firstUpdatedAt))
			},
		},
		{
			name: "LookupCompat Redis cache hit",
			run: func(t *testing.T, env *scanTestEnv) {
				ctx := context.Background()
				vendorID := env.prefix + "-cache"
				deviceID := "hit"
				osVersion := "14.4.1"
				expected := models.CompatResult{
					VendorID:          vendorID,
					DeviceID:          deviceID,
					RiskLevel:         "low",
					AvgScore:          0.97,
					RecommendedDriver: "7.00.1126",
				}
				payload, err := json.Marshal(expected)
				require.NoError(t, err)
				key := compatKey(vendorID, deviceID, osVersion)
				env.redisKeys = append(env.redisKeys, key)
				err = env.rdb.Set(ctx, key, payload, 24*time.Hour).Err()
				require.NoError(t, err)

				result, err := env.svc.LookupCompat(ctx, vendorID, deviceID, osVersion)
				require.NoError(t, err)
				require.Equal(t, expected, result)
			},
		},
		{
			name: "LookupCompat Postgres hit Redis miss",
			run: func(t *testing.T, env *scanTestEnv) {
				ctx := context.Background()
				vendorID := env.prefix + "-pg"
				deviceID := "hit"
				osVersion := "14.4.1"
				key := compatKey(vendorID, deviceID, osVersion)
				env.redisKeys = append(env.redisKeys, key)
				err := env.rdb.Del(ctx, key).Err()
				require.NoError(t, err)
				_, err = env.db.Exec(ctx, `
					INSERT INTO compatibility (vendor_id, device_id, os_version, recommended_driver, avg_score, risk_level, sample_count)
					VALUES ($1, $2, $3, $4, $5, $6, $7)
				`, vendorID, deviceID, osVersion, "7.00.1126", 0.97, "low", 12)
				require.NoError(t, err)

				result, err := env.svc.LookupCompat(ctx, vendorID, deviceID, osVersion)
				require.NoError(t, err)
				require.Equal(t, vendorID, result.VendorID)
				require.Equal(t, deviceID, result.DeviceID)
				require.Equal(t, "low", result.RiskLevel)
				require.Equal(t, 0.97, result.AvgScore)
				require.Equal(t, "7.00.1126", result.RecommendedDriver)

				cached, err := env.rdb.Get(ctx, key).Result()
				require.NoError(t, err)
				require.NotEmpty(t, cached)
			},
		},
		{
			name: "LookupCompat full miss",
			run: func(t *testing.T, env *scanTestEnv) {
				ctx := context.Background()
				vendorID := env.prefix + "-missing"
				deviceID := "none"
				osVersion := "14.4.1"
				key := compatKey(vendorID, deviceID, osVersion)
				env.redisKeys = append(env.redisKeys, key)
				err := env.rdb.Del(ctx, key).Err()
				require.NoError(t, err)

				result, err := env.svc.LookupCompat(ctx, vendorID, deviceID, osVersion)
				require.NoError(t, err)
				require.Equal(t, models.CompatResult{
					VendorID:          vendorID,
					DeviceID:          deviceID,
					RiskLevel:         "unknown",
					AvgScore:          -1,
					RecommendedDriver: "",
				}, result)
			},
		},
	}

	for index := range tests {
		tt := tests[index]
		t.Run(tt.name, func(t *testing.T) {
			env := newScanTestEnv(t)
			tt.run(t, env)
		})
	}
}

func TestHandler(t *testing.T) {
	tests := []struct {
		name           string
		body           string
		expectedStatus int
		expectedCode   string
		expectResults  int
	}{
		{
			name: "full happy path",
			body: `{
				"machine_hash": "handler-happy",
				"os": "darwin",
				"os_version": "14.4.1",
				"devices": [
					{"vendor_id":"046d","device_id":"c52b","class":"USB","name":"Logitech Receiver","current_driver":"7.00.1126"}
				]
			}`,
			expectedStatus: http.StatusOK,
			expectResults:  1,
		},
		{
			name: "missing machine_hash",
			body: `{
				"os": "darwin",
				"os_version": "14.4.1",
				"devices": [
					{"vendor_id":"046d","device_id":"c52b","class":"USB"}
				]
			}`,
			expectedStatus: http.StatusBadRequest,
			expectedCode:   "INVALID_PAYLOAD",
		},
		{
			name: "invalid OS value",
			body: `{
				"machine_hash": "handler-invalid-os",
				"os": "plan9",
				"os_version": "14.4.1",
				"devices": [
					{"vendor_id":"046d","device_id":"c52b","class":"USB"}
				]
			}`,
			expectedStatus: http.StatusBadRequest,
			expectedCode:   "INVALID_PAYLOAD",
		},
	}

	for index := range tests {
		tt := tests[index]
		t.Run(tt.name, func(t *testing.T) {
			env := newScanTestEnv(t)
			router := gin.New()
			router.POST("/api/v1/agent/scan", auth.RequireAPIKey(env.db), Handler(env.svc))

			body := bytes.ReplaceAll([]byte(tt.body), []byte("handler-"), []byte(env.prefix+"-handler-"))
			request := httptest.NewRequest(http.MethodPost, "/api/v1/agent/scan", bytes.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", "Bearer "+env.rawAPIKey)
			response := httptest.NewRecorder()

			router.ServeHTTP(response, request)

			require.Equal(t, tt.expectedStatus, response.Code)
			if tt.expectedCode != "" {
				require.Contains(t, response.Body.String(), `"code":"`+tt.expectedCode+`"`)
				return
			}

			var payload struct {
				MachineID string                `json:"machine_id"`
				Results   []models.CompatResult `json:"results"`
			}
			err := json.Unmarshal(response.Body.Bytes(), &payload)
			require.NoError(t, err)
			require.NotEmpty(t, payload.MachineID)
			_, err = uuid.Parse(payload.MachineID)
			require.NoError(t, err)
			require.Len(t, payload.Results, tt.expectResults)
		})
	}
}

type scanTestEnv struct {
	db        *pgxpool.Pool
	rdb       *redis.Client
	svc       *Service
	orgID     string
	rawAPIKey string
	prefix    string
	redisKeys []string
}

func newScanTestEnv(t *testing.T) *scanTestEnv {
	t.Helper()

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://localhost:6379"
	}

	gin.SetMode(gin.TestMode)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	dbPool, err := pgxpool.New(ctx, databaseURL)
	require.NoError(t, err)

	redisOptions, err := redis.ParseURL(redisURL)
	require.NoError(t, err)
	rdb := redis.NewClient(redisOptions)
	err = rdb.Ping(ctx).Err()
	require.NoError(t, err)

	prefix := "scan-test-" + uuid.NewString()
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

	env := &scanTestEnv{
		db:        dbPool,
		rdb:       rdb,
		svc:       NewService(dbPool, rdb),
		orgID:     orgID.String(),
		rawAPIKey: rawAPIKey,
		prefix:    prefix,
		redisKeys: []string{},
	}

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		env.cleanup(cleanupCtx, t)
	})

	return env
}

func (env *scanTestEnv) createMachine(t *testing.T, machineHash string) string {
	t.Helper()

	machineID, err := env.svc.UpsertMachine(context.Background(), env.orgID, machineHash, "darwin", "14.4.1")
	require.NoError(t, err)
	return machineID
}

func (env *scanTestEnv) cleanup(ctx context.Context, t *testing.T) {
	t.Helper()

	for index := range env.redisKeys {
		err := env.rdb.Del(ctx, env.redisKeys[index]).Err()
		require.NoError(t, err)
	}

	_, err := env.db.Exec(ctx, "DELETE FROM compatibility WHERE vendor_id LIKE $1", env.prefix+"%")
	require.NoError(t, err)
	_, err = env.db.Exec(ctx, "DELETE FROM orgs WHERE id=$1", env.orgID)
	require.NoError(t, err)

	err = env.rdb.Close()
	require.NoError(t, err)
	env.db.Close()
}
