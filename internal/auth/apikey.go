package auth

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

type orgAPIKey struct {
	ID         uuid.UUID
	APIKeyHash string
}

type storedAPIKey struct {
	ID      uuid.UUID
	OrgID   uuid.UUID
	KeyHash string
}

func RequireAPIKey(pool *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		rawKey, ok := bearerToken(c.GetHeader("Authorization"))
		if !ok {
			writeUnauthorized(c, "Missing or invalid API key")
			return
		}

		queryCtx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()

		apiKeyRows, err := pool.Query(queryCtx, "SELECT id, org_id, key_hash FROM api_keys")
		if err == nil {
			defer apiKeyRows.Close()
			for apiKeyRows.Next() {
				var key storedAPIKey
				if err := apiKeyRows.Scan(&key.ID, &key.OrgID, &key.KeyHash); err != nil {
					writeUnauthorized(c, "Missing or invalid API key")
					return
				}

				if err := bcrypt.CompareHashAndPassword([]byte(key.KeyHash), []byte(rawKey)); err == nil {
					if _, err := pool.Exec(queryCtx, "UPDATE api_keys SET last_used=NOW() WHERE id=$1", key.ID); err != nil {
						writeUnauthorized(c, "Missing or invalid API key")
						return
					}
					c.Set("org_id", key.OrgID)
					c.Next()
					return
				}
			}
			if err := apiKeyRows.Err(); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				writeUnauthorized(c, "Missing or invalid API key")
				return
			}
		}

		rows, err := pool.Query(queryCtx, "SELECT id, api_key_hash FROM orgs")
		if err != nil {
			writeUnauthorized(c, "Missing or invalid API key")
			return
		}
		defer rows.Close()

		for rows.Next() {
			var org orgAPIKey
			if err := rows.Scan(&org.ID, &org.APIKeyHash); err != nil {
				writeUnauthorized(c, "Missing or invalid API key")
				return
			}

			if err := bcrypt.CompareHashAndPassword([]byte(org.APIKeyHash), []byte(rawKey)); err == nil {
				c.Set("org_id", org.ID)
				c.Next()
				return
			}
		}

		if err := rows.Err(); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			writeUnauthorized(c, "Missing or invalid API key")
			return
		}

		writeUnauthorized(c, "Missing or invalid API key")
	}
}

func bearerToken(header string) (string, bool) {
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return "", false
	}

	token := strings.TrimSpace(strings.TrimPrefix(header, prefix))
	if token == "" {
		return "", false
	}

	return token, true
}
