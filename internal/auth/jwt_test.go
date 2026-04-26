package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

func TestRequireJWT(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("JWT_SECRET", "phase-2-jwt-secret")

	validToken, err := IssueToken("user-001", "org-001")
	require.NoError(t, err)

	wrongSecretToken, err := signedTestToken("user-001", "org-001", time.Now().UTC(), "wrong-secret")
	require.NoError(t, err)

	expiredToken, err := signedTestToken("user-001", "org-001", time.Now().UTC().Add(-25*time.Hour), "phase-2-jwt-secret")
	require.NoError(t, err)

	tests := []struct {
		name           string
		authorization  string
		expectedStatus int
		expectClaims   bool
	}{
		{
			name:           "no authorization header",
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "malformed token string",
			authorization:  "Bearer not-a-token",
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "token signed with wrong secret",
			authorization:  "Bearer " + wrongSecretToken,
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "expired token",
			authorization:  "Bearer " + expiredToken,
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "valid token",
			authorization:  "Bearer " + validToken,
			expectedStatus: http.StatusOK,
			expectClaims:   true,
		},
	}

	for index := range tests {
		tt := tests[index]
		t.Run(tt.name, func(t *testing.T) {
			router := gin.New()
			router.GET("/protected", RequireJWT(), func(c *gin.Context) {
				userID, userExists := c.Get("user_id")
				orgID, orgExists := c.Get("org_id")
				require.Equal(t, tt.expectClaims, userExists)
				require.Equal(t, tt.expectClaims, orgExists)
				if tt.expectClaims {
					require.Equal(t, "user-001", userID)
					require.Equal(t, "org-001", orgID)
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
			if tt.expectedStatus == http.StatusUnauthorized {
				require.Contains(t, response.Body.String(), `"code":"UNAUTHORIZED"`)
			}
		})
	}
}

func TestIssueTokenRoundTrip(t *testing.T) {
	t.Setenv("JWT_SECRET", "phase-2-round-trip-secret")

	tokenString, err := IssueToken("round-trip-user", "round-trip-org")
	require.NoError(t, err)

	claims := &Claims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
		return []byte("phase-2-round-trip-secret"), nil
	})
	require.NoError(t, err)
	require.True(t, token.Valid)
	require.Equal(t, "round-trip-user", claims.Subject)
	require.Equal(t, "round-trip-org", claims.OrgID)
}

func signedTestToken(userID string, orgID string, issuedAt time.Time, secret string) (string, error) {
	claims := Claims{
		OrgID: orgID,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			ExpiresAt: jwt.NewNumericDate(issuedAt.Add(24 * time.Hour)),
			IssuedAt:  jwt.NewNumericDate(issuedAt),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}
