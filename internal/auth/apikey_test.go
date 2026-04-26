package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestRequireAPIKey(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}

	gin.SetMode(gin.TestMode)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, databaseURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	rawKey := "phase-2-test-api-key"
	hash, err := bcrypt.GenerateFromPassword([]byte(rawKey), bcrypt.MinCost)
	require.NoError(t, err)

	orgName := "Phase 2 Test Org " + uuid.NewString()
	var orgID uuid.UUID
	err = pool.QueryRow(ctx, `
		INSERT INTO orgs (name, api_key_hash)
		VALUES ($1, $2)
		RETURNING id
	`, orgName, string(hash)).Scan(&orgID)
	require.NoError(t, err)

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, cleanupErr := pool.Exec(cleanupCtx, "DELETE FROM orgs WHERE id=$1", orgID)
		require.NoError(t, cleanupErr)
	})

	tests := []struct {
		name           string
		authorization  string
		expectedStatus int
		expectedCode   string
		expectOrgID    bool
	}{
		{
			name:           "no authorization header",
			expectedStatus: http.StatusUnauthorized,
			expectedCode:   "UNAUTHORIZED",
		},
		{
			name:           "header without bearer prefix",
			authorization:  rawKey,
			expectedStatus: http.StatusUnauthorized,
			expectedCode:   "UNAUTHORIZED",
		},
		{
			name:           "bearer key does not match any org",
			authorization:  "Bearer wrong-key",
			expectedStatus: http.StatusUnauthorized,
			expectedCode:   "UNAUTHORIZED",
		},
		{
			name:           "valid bcrypt matched key",
			authorization:  "Bearer " + rawKey,
			expectedStatus: http.StatusOK,
			expectOrgID:    true,
		},
	}

	for index := range tests {
		tt := tests[index]
		t.Run(tt.name, func(t *testing.T) {
			router := gin.New()
			router.GET("/protected", RequireAPIKey(pool), func(c *gin.Context) {
				value, exists := c.Get("org_id")
				require.Equal(t, tt.expectOrgID, exists)
				if exists {
					id, ok := value.(uuid.UUID)
					require.True(t, ok)
					require.Equal(t, orgID, id)
				}
				c.JSON(http.StatusOK, gin.H{"status": "ok"})
			})

			request := httptest.NewRequest(http.MethodGet, "/protected", nil)
			if tt.authorization != "" {
				request.Header.Set("Authorization", tt.authorization)
			}
			response := httptest.NewRecorder()

			router.ServeHTTP(response, request)

			require.Equal(t, tt.expectedStatus, response.Code)
			if tt.expectedCode != "" {
				require.JSONEq(t, `{
					"error": {
						"code": "`+tt.expectedCode+`",
						"message": "Missing or invalid API key"
					}
				}`, response.Body.String())
			}
		})
	}
}
