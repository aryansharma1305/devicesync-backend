package auth

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

type Claims struct {
	OrgID string `json:"org_id"`
	jwt.RegisteredClaims
}

func IssueToken(userID string, orgID string) (string, error) {
	token, _, err := issueToken(userID, orgID, time.Now().UTC())
	return token, err
}

func issueToken(userID string, orgID string, now time.Time) (string, time.Time, error) {
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		return "", time.Time{}, errors.New("JWT_SECRET is required")
	}

	expiresAt := now.Add(24 * time.Hour)
	claims := Claims{
		OrgID: orgID,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			ExpiresAt: jwt.NewNumericDate(expiresAt),
			IssuedAt:  jwt.NewNumericDate(now),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signedToken, err := token.SignedString([]byte(secret))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("sign jwt: %w", err)
	}

	return signedToken, expiresAt, nil
}

func RequireJWT() gin.HandlerFunc {
	return func(c *gin.Context) {
		rawToken, ok := bearerToken(c.GetHeader("Authorization"))
		if !ok {
			writeUnauthorized(c, "Missing or invalid token")
			return
		}

		secret := os.Getenv("JWT_SECRET")
		if secret == "" {
			writeUnauthorized(c, "Missing or invalid token")
			return
		}

		claims := &Claims{}
		token, err := jwt.ParseWithClaims(rawToken, claims, func(token *jwt.Token) (interface{}, error) {
			if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("unexpected signing method: %s", token.Method.Alg())
			}
			return []byte(secret), nil
		})
		if err != nil || !token.Valid {
			writeUnauthorized(c, "Missing or invalid token")
			return
		}

		c.Set("user_id", claims.Subject)
		c.Set("org_id", claims.OrgID)
		c.Next()
	}
}
