package outcome

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"devicesync/internal/auth"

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
		run  func(t *testing.T, env *outcomeTestEnv)
	}{
		{
			name: "Validate valid payload with existing machine",
			run: func(t *testing.T, env *outcomeTestEnv) {
				err := env.svc.Validate(context.Background(), env.payload("success"))
				require.NoError(t, err)
			},
		},
		{
			name: "Validate machine_id not in DB",
			run: func(t *testing.T, env *outcomeTestEnv) {
				payload := env.payload("success")
				payload.MachineID = "00000000-0000-0000-0000-000000000000"

				err := env.svc.Validate(context.Background(), payload)
				requireServiceError(t, err, "MACHINE_NOT_FOUND")
			},
		},
		{
			name: "Validate invalid result value",
			run: func(t *testing.T, env *outcomeTestEnv) {
				err := env.svc.Validate(context.Background(), env.payload("broken"))
				requireServiceError(t, err, "INVALID_PAYLOAD")
			},
		},
		{
			name: "Persist inserts row into outcomes",
			run: func(t *testing.T, env *outcomeTestEnv) {
				ctx := context.Background()
				err := env.svc.Persist(ctx, env.payload("success"))
				require.NoError(t, err)

				var count int
				err = env.db.QueryRow(ctx, "SELECT COUNT(*) FROM outcomes WHERE machine_id=$1", env.machineID).Scan(&count)
				require.NoError(t, err)
				require.Equal(t, 1, count)
			},
		},
		{
			name: "RecalcCompatScore all success outcomes",
			run: func(t *testing.T, env *outcomeTestEnv) {
				ctx := context.Background()
				vendorID := env.prefix + "-success"
				env.insertOutcome(t, vendorID, "dev", "14.4.1", "success")
				env.insertOutcome(t, vendorID, "dev", "14.4.1", "success")
				env.insertOutcome(t, vendorID, "dev", "14.4.1", "success")

				err := env.svc.RecalcCompatScore(ctx, vendorID, "dev", "14.4.1")
				require.NoError(t, err)
				env.requireCompatibility(t, vendorID, "dev", "14.4.1", 1.0, "low", 3)
			},
		},
		{
			name: "RecalcCompatScore mixed outcomes",
			run: func(t *testing.T, env *outcomeTestEnv) {
				ctx := context.Background()
				vendorID := env.prefix + "-mixed"
				env.insertOutcome(t, vendorID, "dev", "14.4.1", "success")
				env.insertOutcome(t, vendorID, "dev", "14.4.1", "failure")

				err := env.svc.RecalcCompatScore(ctx, vendorID, "dev", "14.4.1")
				require.NoError(t, err)
				env.requireCompatibility(t, vendorID, "dev", "14.4.1", 0.5, "medium", 2)
			},
		},
		{
			name: "RecalcCompatScore all failures",
			run: func(t *testing.T, env *outcomeTestEnv) {
				ctx := context.Background()
				vendorID := env.prefix + "-failure"
				env.insertOutcome(t, vendorID, "dev", "14.4.1", "failure")
				env.insertOutcome(t, vendorID, "dev", "14.4.1", "failure")

				err := env.svc.RecalcCompatScore(ctx, vendorID, "dev", "14.4.1")
				require.NoError(t, err)
				env.requireCompatibility(t, vendorID, "dev", "14.4.1", 0.0, "high", 2)
			},
		},
		{
			name: "RecalcCompatScore upsert updates existing row",
			run: func(t *testing.T, env *outcomeTestEnv) {
				ctx := context.Background()
				vendorID := env.prefix + "-upsert"
				_, err := env.db.Exec(ctx, `
					INSERT INTO compatibility (vendor_id, device_id, os_version, avg_score, risk_level, sample_count, updated_at)
					VALUES ($1, 'dev', '14.4.1', 0.1, 'high', 1, NOW() - INTERVAL '1 hour')
				`, vendorID)
				require.NoError(t, err)

				var before time.Time
				err = env.db.QueryRow(ctx, `
					SELECT updated_at FROM compatibility
					WHERE vendor_id=$1 AND device_id='dev' AND os_version='14.4.1'
				`, vendorID).Scan(&before)
				require.NoError(t, err)

				env.insertOutcome(t, vendorID, "dev", "14.4.1", "success")
				err = env.svc.RecalcCompatScore(ctx, vendorID, "dev", "14.4.1")
				require.NoError(t, err)

				var avgScore float64
				var riskLevel string
				var sampleCount int
				var after time.Time
				err = env.db.QueryRow(ctx, `
					SELECT avg_score, risk_level, sample_count, updated_at FROM compatibility
					WHERE vendor_id=$1 AND device_id='dev' AND os_version='14.4.1'
				`, vendorID).Scan(&avgScore, &riskLevel, &sampleCount, &after)
				require.NoError(t, err)
				require.Equal(t, 1.0, avgScore)
				require.Equal(t, "low", riskLevel)
				require.Equal(t, 1, sampleCount)
				require.True(t, after.After(before))
			},
		},
		{
			name: "InvalidateCache deletes Redis key",
			run: func(t *testing.T, env *outcomeTestEnv) {
				ctx := context.Background()
				key := compatKey(env.prefix+"-cache", "dev", "14.4.1")
				env.redisKeys = append(env.redisKeys, key)
				err := env.rdb.Set(ctx, key, "cached", 24*time.Hour).Err()
				require.NoError(t, err)

				err = env.svc.InvalidateCache(ctx, env.prefix+"-cache", "dev", "14.4.1")
				require.NoError(t, err)
				exists, err := env.rdb.Exists(ctx, key).Result()
				require.NoError(t, err)
				require.Equal(t, int64(0), exists)
			},
		},
		{
			name: "MaybeEnqueueRetrain below threshold",
			run: func(t *testing.T, env *outcomeTestEnv) {
				ctx := context.Background()
				called := false
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					called = true
					w.WriteHeader(http.StatusOK)
				}))
				defer server.Close()
				env.svc.mlURL = server.URL

				err := env.rdb.Set(ctx, retrainCounterKey, 400, 0).Err()
				require.NoError(t, err)
				err = env.svc.MaybeEnqueueRetrain(ctx)
				require.NoError(t, err)

				value, err := env.rdb.Get(ctx, retrainCounterKey).Int()
				require.NoError(t, err)
				require.Equal(t, 401, value)
				require.False(t, called)
			},
		},
		{
			name: "MaybeEnqueueRetrain hits threshold",
			run: func(t *testing.T, env *outcomeTestEnv) {
				ctx := context.Background()
				env.svc.mlURL = "http://127.0.0.1:1"
				err := env.rdb.Set(ctx, retrainCounterKey, 499, 0).Err()
				require.NoError(t, err)

				err = env.svc.MaybeEnqueueRetrain(ctx)
				require.NoError(t, err)

				value, err := env.rdb.Get(ctx, retrainCounterKey).Int()
				require.NoError(t, err)
				require.Equal(t, 0, value)
			},
		},
	}

	for index := range tests {
		tt := tests[index]
		t.Run(tt.name, func(t *testing.T) {
			env := newOutcomeTestEnv(t)
			tt.run(t, env)
		})
	}
}

func TestHandler(t *testing.T) {
	tests := []struct {
		name           string
		body           func(env *outcomeTestEnv) string
		expectedStatus int
		expectedCode   string
	}{
		{
			name: "happy path",
			body: func(env *outcomeTestEnv) string {
				return `{
					"machine_id": "` + env.machineID + `",
					"vendor_id": "` + env.prefix + `-handler",
					"device_id": "dev",
					"driver_version": "1.0.0",
					"os_version": "14.4.1",
					"result": "success",
					"error_code": ""
				}`
			},
			expectedStatus: http.StatusNoContent,
		},
		{
			name: "missing machine_id field",
			body: func(env *outcomeTestEnv) string {
				return `{
					"vendor_id": "` + env.prefix + `-handler",
					"device_id": "dev",
					"driver_version": "1.0.0",
					"os_version": "14.4.1",
					"result": "success"
				}`
			},
			expectedStatus: http.StatusBadRequest,
			expectedCode:   "INVALID_PAYLOAD",
		},
		{
			name: "machine_id not in DB",
			body: func(env *outcomeTestEnv) string {
				return `{
					"machine_id": "00000000-0000-0000-0000-000000000000",
					"vendor_id": "` + env.prefix + `-handler",
					"device_id": "dev",
					"driver_version": "1.0.0",
					"os_version": "14.4.1",
					"result": "success"
				}`
			},
			expectedStatus: http.StatusUnprocessableEntity,
			expectedCode:   "MACHINE_NOT_FOUND",
		},
	}

	for index := range tests {
		tt := tests[index]
		t.Run(tt.name, func(t *testing.T) {
			env := newOutcomeTestEnv(t)
			router := gin.New()
			router.POST("/api/v1/agent/outcome", auth.RequireAPIKey(env.db), Handler(env.svc))

			request := httptest.NewRequest(http.MethodPost, "/api/v1/agent/outcome", bytes.NewBufferString(tt.body(env)))
			request.Header.Set("Authorization", "Bearer "+env.rawAPIKey)
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()

			router.ServeHTTP(response, request)

			require.Equal(t, tt.expectedStatus, response.Code)
			if tt.expectedCode != "" {
				require.Contains(t, response.Body.String(), `"code":"`+tt.expectedCode+`"`)
				return
			}

			require.Empty(t, response.Body.String())
			time.Sleep(100 * time.Millisecond)
		})
	}
}

type outcomeTestEnv struct {
	db        *pgxpool.Pool
	rdb       *redis.Client
	svc       *Service
	orgID     string
	machineID string
	rawAPIKey string
	prefix    string
	redisKeys []string
}

func newOutcomeTestEnv(t *testing.T) *outcomeTestEnv {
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

	prefix := "outcome-test-" + uuid.NewString()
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

	env := &outcomeTestEnv{
		db:        dbPool,
		rdb:       rdb,
		svc:       NewService(dbPool, rdb, "http://127.0.0.1:1"),
		orgID:     orgID.String(),
		machineID: machineID.String(),
		rawAPIKey: rawAPIKey,
		prefix:    prefix,
		redisKeys: []string{retrainCounterKey},
	}

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		env.cleanup(cleanupCtx, t)
	})

	return env
}

func (env *outcomeTestEnv) payload(result string) OutcomePayload {
	return OutcomePayload{
		MachineID:     env.machineID,
		VendorID:      env.prefix + "-vendor",
		DeviceID:      "device",
		DriverVersion: "1.0.0",
		OSVersion:     "14.4.1",
		Result:        result,
		ErrorCode:     "",
	}
}

func (env *outcomeTestEnv) insertOutcome(t *testing.T, vendorID, deviceID, osVersion, result string) {
	t.Helper()

	_, err := env.db.Exec(context.Background(), `
		INSERT INTO outcomes
			(machine_id, vendor_id, device_id, driver_version, os_version, result, error_code, reported_at)
		VALUES ($1, $2, $3, '1.0.0', $4, $5, NULL, NOW())
	`, env.machineID, vendorID, deviceID, osVersion, result)
	require.NoError(t, err)
}

func (env *outcomeTestEnv) requireCompatibility(t *testing.T, vendorID, deviceID, osVersion string, expectedScore float64, expectedRisk string, expectedCount int) {
	t.Helper()

	var avgScore float64
	var riskLevel string
	var sampleCount int
	err := env.db.QueryRow(context.Background(), `
		SELECT avg_score, risk_level, sample_count FROM compatibility
		WHERE vendor_id=$1 AND device_id=$2 AND os_version=$3
	`, vendorID, deviceID, osVersion).Scan(&avgScore, &riskLevel, &sampleCount)
	require.NoError(t, err)
	require.InDelta(t, expectedScore, avgScore, 0.0001)
	require.Equal(t, expectedRisk, riskLevel)
	require.Equal(t, expectedCount, sampleCount)
}

func (env *outcomeTestEnv) cleanup(ctx context.Context, t *testing.T) {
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

func requireServiceError(t *testing.T, err error, expectedCode string) {
	t.Helper()

	var serviceErr *ServiceError
	require.True(t, errors.As(err, &serviceErr), "expected ServiceError, got %v", err)
	require.Equal(t, expectedCode, serviceErr.Code)
}
