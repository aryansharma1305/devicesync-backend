package health

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubPinger struct {
	err error
}

func (s stubPinger) Ping(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return s.err
}

func TestHandlerCheck(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name           string
		postgresErr    error
		redisErr       error
		expectedCode   int
		expectedDB     string
		expectedRedis  string
		expectedStatus string
	}{
		{
			name:           "healthy",
			expectedCode:   http.StatusOK,
			expectedDB:     "ok",
			expectedRedis:  "ok",
			expectedStatus: "ok",
		},
		{
			name:           "postgres unavailable",
			postgresErr:    errors.New("postgres down"),
			expectedCode:   http.StatusServiceUnavailable,
			expectedDB:     "error",
			expectedRedis:  "ok",
			expectedStatus: "ok",
		},
		{
			name:           "redis unavailable",
			redisErr:       errors.New("redis down"),
			expectedCode:   http.StatusServiceUnavailable,
			expectedDB:     "ok",
			expectedRedis:  "error",
			expectedStatus: "ok",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := gin.New()
			handler := NewHandler(stubPinger{err: tt.postgresErr}, stubPinger{err: tt.redisErr})
			router.GET("/internal/health", handler.Check)

			request := httptest.NewRequest(http.MethodGet, "/internal/health", nil)
			response := httptest.NewRecorder()

			router.ServeHTTP(response, request)

			require.Equal(t, tt.expectedCode, response.Code)
			require.JSONEq(t, `{
				"status": "`+tt.expectedStatus+`",
				"db": "`+tt.expectedDB+`",
				"redis": "`+tt.expectedRedis+`"
			}`, response.Body.String())
		})
	}
}
