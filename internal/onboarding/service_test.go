package onboarding

import (
	"bytes"
	"context"
	"encoding/json"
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

func TestRegisterOrg(t *testing.T) {
	tests := []struct {
		name         string
		run          func(t *testing.T, env *onboardingTestEnv)
		expectedCode string
	}{
		{
			name: "happy path",
			run: func(t *testing.T, env *onboardingTestEnv) {
				email := env.email()
				result, err := env.svc.RegisterOrg(context.Background(), env.orgName(), email, "securepass123")
				require.NoError(t, err)
				require.NotEmpty(t, result.OrgID)
				require.NotEmpty(t, result.UserID)
				require.Equal(t, email, result.Email)
				require.True(t, strings.HasPrefix(result.APIKey, "ds_"))
				require.Equal(t, result.APIKey[:8], result.KeyPrefix)

				var role string
				err = env.db.QueryRow(context.Background(), "SELECT role FROM users WHERE id=$1", result.UserID).Scan(&role)
				require.NoError(t, err)
				require.Equal(t, "owner", role)

				var apiKeyCount int
				err = env.db.QueryRow(context.Background(), "SELECT COUNT(*) FROM api_keys WHERE org_id=$1", result.OrgID).Scan(&apiKeyCount)
				require.NoError(t, err)
				require.Equal(t, 1, apiKeyCount)
			},
		},
		{
			name: "duplicate email",
			run: func(t *testing.T, env *onboardingTestEnv) {
				email := env.email()
				_, err := env.svc.RegisterOrg(context.Background(), env.orgName(), email, "securepass123")
				require.NoError(t, err)
				_, err = env.svc.RegisterOrg(context.Background(), env.orgName(), email, "securepass123")
				requireServiceError(t, err, CodeEmailTaken)
			},
		},
		{
			name: "password too short",
			run: func(t *testing.T, env *onboardingTestEnv) {
				_, err := env.svc.RegisterOrg(context.Background(), env.orgName(), env.email(), "short")
				requireServiceError(t, err, CodeInvalidPayload)
			},
		},
		{
			name: "invalid email format",
			run: func(t *testing.T, env *onboardingTestEnv) {
				_, err := env.svc.RegisterOrg(context.Background(), env.orgName(), "invalid-email", "securepass123")
				requireServiceError(t, err, CodeInvalidPayload)
			},
		},
	}

	for index := range tests {
		tt := tests[index]
		t.Run(tt.name, func(t *testing.T) {
			env := newOnboardingTestEnv(t)
			tt.run(t, env)
		})
	}
}

func TestLogin(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T, env *onboardingTestEnv)
	}{
		{
			name: "valid credentials",
			run: func(t *testing.T, env *onboardingTestEnv) {
				email := env.email()
				registration, err := env.svc.RegisterOrg(context.Background(), env.orgName(), email, "securepass123")
				require.NoError(t, err)

				login, err := env.svc.Login(context.Background(), email, "securepass123")
				require.NoError(t, err)
				require.NotEmpty(t, login.Token)
				require.Equal(t, registration.UserID, login.UserID)
				require.Equal(t, registration.OrgID, login.OrgID)
				require.NotEmpty(t, login.ExpiresAt)
			},
		},
		{
			name: "wrong password",
			run: func(t *testing.T, env *onboardingTestEnv) {
				email := env.email()
				_, err := env.svc.RegisterOrg(context.Background(), env.orgName(), email, "securepass123")
				require.NoError(t, err)

				_, err = env.svc.Login(context.Background(), email, "wrongpass")
				requireServiceError(t, err, CodeInvalidCredentials)
			},
		},
		{
			name: "unknown email",
			run: func(t *testing.T, env *onboardingTestEnv) {
				_, err := env.svc.Login(context.Background(), env.email(), "securepass123")
				requireServiceError(t, err, CodeInvalidCredentials)
			},
		},
	}

	for index := range tests {
		tt := tests[index]
		t.Run(tt.name, func(t *testing.T) {
			env := newOnboardingTestEnv(t)
			tt.run(t, env)
		})
	}
}

func TestAPIKeys(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T, env *onboardingTestEnv)
	}{
		{
			name: "GenerateAPIKey happy path",
			run: func(t *testing.T, env *onboardingTestEnv) {
				registration := env.registerOrg(t)
				key, err := env.svc.GenerateAPIKey(context.Background(), registration.OrgID, "Office laptop key")
				require.NoError(t, err)
				require.NotEmpty(t, key.KeyID)
				require.Equal(t, "Office laptop key", key.Name)
				require.True(t, strings.HasPrefix(key.APIKey, "ds_"))

				var count int
				err = env.db.QueryRow(context.Background(), "SELECT COUNT(*) FROM api_keys WHERE id=$1", key.KeyID).Scan(&count)
				require.NoError(t, err)
				require.Equal(t, 1, count)
			},
		},
		{
			name: "ListAPIKeys returns all keys for org",
			run: func(t *testing.T, env *onboardingTestEnv) {
				registration := env.registerOrg(t)
				_, err := env.svc.GenerateAPIKey(context.Background(), registration.OrgID, "Office laptop key")
				require.NoError(t, err)
				_, err = env.svc.GenerateAPIKey(context.Background(), registration.OrgID, "Lab desktop key")
				require.NoError(t, err)

				keys, err := env.svc.ListAPIKeys(context.Background(), registration.OrgID)
				require.NoError(t, err)
				require.Len(t, keys, 3)
				for index := range keys {
					require.NotEmpty(t, strings.TrimSpace(keys[index].KeyPrefix))
				}
			},
		},
		{
			name: "RevokeAPIKey happy path",
			run: func(t *testing.T, env *onboardingTestEnv) {
				registration := env.registerOrg(t)
				key, err := env.svc.GenerateAPIKey(context.Background(), registration.OrgID, "Office laptop key")
				require.NoError(t, err)
				err = env.svc.RevokeAPIKey(context.Background(), registration.OrgID, key.KeyID)
				require.NoError(t, err)

				var count int
				err = env.db.QueryRow(context.Background(), "SELECT COUNT(*) FROM api_keys WHERE id=$1", key.KeyID).Scan(&count)
				require.NoError(t, err)
				require.Equal(t, 0, count)
			},
		},
		{
			name: "RevokeAPIKey wrong org",
			run: func(t *testing.T, env *onboardingTestEnv) {
				orgA := env.registerOrg(t)
				orgB := env.registerOrg(t)
				key, err := env.svc.GenerateAPIKey(context.Background(), orgA.OrgID, "Office laptop key")
				require.NoError(t, err)

				err = env.svc.RevokeAPIKey(context.Background(), orgB.OrgID, key.KeyID)
				requireServiceError(t, err, CodeKeyNotFound)
			},
		},
	}

	for index := range tests {
		tt := tests[index]
		t.Run(tt.name, func(t *testing.T) {
			env := newOnboardingTestEnv(t)
			tt.run(t, env)
		})
	}
}

func TestHandlers(t *testing.T) {
	env := newOnboardingTestEnv(t)
	gin.SetMode(gin.TestMode)

	router := gin.New()
	router.POST("/api/v1/auth/register", RegisterHandler(env.svc))
	router.POST("/api/v1/auth/login", LoginHandler(env.svc))
	router.POST("/api/v1/org/keys", auth.RequireJWT(), CreateAPIKeyHandler(env.svc))
	router.GET("/api/v1/org/keys", auth.RequireJWT(), ListAPIKeysHandler(env.svc))
	router.DELETE("/api/v1/org/keys/:key_id", auth.RequireJWT(), RevokeAPIKeyHandler(env.svc))

	email := env.email()
	registerResp := performJSON(router, http.MethodPost, "/api/v1/auth/register", map[string]string{
		"org_name": env.orgName(),
		"email":    email,
		"password": "securepass123",
	}, "")
	require.Equal(t, http.StatusCreated, registerResp.Code)

	var registration OrgRegistration
	err := json.Unmarshal(registerResp.Body.Bytes(), &registration)
	require.NoError(t, err)
	require.NotEmpty(t, registration.APIKey)

	loginResp := performJSON(router, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"email":    email,
		"password": "securepass123",
	}, "")
	require.Equal(t, http.StatusOK, loginResp.Code)

	var login LoginResult
	err = json.Unmarshal(loginResp.Body.Bytes(), &login)
	require.NoError(t, err)
	require.NotEmpty(t, login.Token)

	keyResp := performJSON(router, http.MethodPost, "/api/v1/org/keys", map[string]string{
		"name": "Office laptop key",
	}, login.Token)
	require.Equal(t, http.StatusCreated, keyResp.Code)

	var key APIKeyResult
	err = json.Unmarshal(keyResp.Body.Bytes(), &key)
	require.NoError(t, err)
	require.NotEmpty(t, key.APIKey)

	listResp := performJSON(router, http.MethodGet, "/api/v1/org/keys", nil, login.Token)
	require.Equal(t, http.StatusOK, listResp.Code)
	require.NotContains(t, listResp.Body.String(), key.APIKey)
	require.Contains(t, listResp.Body.String(), key.KeyPrefix)

	revokeResp := performJSON(router, http.MethodDelete, "/api/v1/org/keys/"+key.KeyID, nil, login.Token)
	require.Equal(t, http.StatusNoContent, revokeResp.Code)
}

func TestRequireAPIKeyUsesAPIKeysTable(t *testing.T) {
	env := newOnboardingTestEnv(t)
	registration := env.registerOrg(t)

	router := gin.New()
	router.POST("/api/v1/agent/scan", auth.RequireAPIKey(env.db), func(c *gin.Context) {
		orgID, exists := c.Get("org_id")
		require.True(t, exists)
		require.Equal(t, registration.OrgID, orgID.(uuid.UUID).String())
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	request := httptest.NewRequest(http.MethodPost, "/api/v1/agent/scan", bytes.NewBufferString(`{}`))
	request.Header.Set("Authorization", "Bearer "+registration.APIKey)
	response := httptest.NewRecorder()

	router.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code)

	var lastUsed *time.Time
	err := env.db.QueryRow(context.Background(), "SELECT last_used FROM api_keys WHERE org_id=$1", registration.OrgID).Scan(&lastUsed)
	require.NoError(t, err)
	require.NotNil(t, lastUsed)
}

type onboardingTestEnv struct {
	db     *pgxpool.Pool
	svc    *Service
	prefix string
}

func newOnboardingTestEnv(t *testing.T) *onboardingTestEnv {
	t.Helper()

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}

	t.Setenv("JWT_SECRET", "onboarding-test-secret")
	gin.SetMode(gin.TestMode)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	dbPool, err := pgxpool.New(ctx, databaseURL)
	require.NoError(t, err)

	env := &onboardingTestEnv{
		db:     dbPool,
		svc:    NewService(dbPool),
		prefix: "onboarding-test-" + strings.ReplaceAll(uuid.NewString(), "-", ""),
	}

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, cleanupErr := env.db.Exec(cleanupCtx, "DELETE FROM orgs WHERE name LIKE $1", env.prefix+"%")
		require.NoError(t, cleanupErr)
		env.db.Close()
	})

	return env
}

func (env *onboardingTestEnv) orgName() string {
	return env.prefix + "-org-" + uuid.NewString()
}

func (env *onboardingTestEnv) email() string {
	return "test+" + strings.ReplaceAll(uuid.NewString(), "-", "") + "@example.com"
}

func (env *onboardingTestEnv) registerOrg(t *testing.T) OrgRegistration {
	t.Helper()
	result, err := env.svc.RegisterOrg(context.Background(), env.orgName(), env.email(), "securepass123")
	require.NoError(t, err)
	return result
}

func performJSON(router *gin.Engine, method, path string, body interface{}, token string) *httptest.ResponseRecorder {
	var requestBody *bytes.Buffer
	if body == nil {
		requestBody = bytes.NewBuffer(nil)
	} else {
		encoded, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}
		requestBody = bytes.NewBuffer(encoded)
	}

	request := httptest.NewRequest(method, path, requestBody)
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func requireServiceError(t *testing.T, err error, expectedCode string) {
	t.Helper()

	var serviceErr ServiceError
	require.True(t, errors.As(err, &serviceErr), "expected ServiceError, got %v", err)
	require.Equal(t, expectedCode, serviceErr.Code)
}

func TestPasswordHashCost(t *testing.T) {
	env := newOnboardingTestEnv(t)
	registration := env.registerOrg(t)

	var passwordHash string
	err := env.db.QueryRow(context.Background(), "SELECT password_hash FROM users WHERE id=$1", registration.UserID).Scan(&passwordHash)
	require.NoError(t, err)
	cost, err := bcrypt.Cost([]byte(passwordHash))
	require.NoError(t, err)
	require.Equal(t, 12, cost)
}
