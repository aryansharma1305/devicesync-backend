package health

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

type Pinger interface {
	Ping(ctx context.Context) error
}

type Handler struct {
	postgres Pinger
	redis    Pinger
}

type RedisClientPinger struct {
	Client *redis.Client
}

func (p RedisClientPinger) Ping(ctx context.Context) error {
	return p.Client.Ping(ctx).Err()
}

func NewHandler(postgres Pinger, redis Pinger) *Handler {
	return &Handler{
		postgres: postgres,
		redis:    redis,
	}
}

func (h *Handler) Check(c *gin.Context) {
	healthCtx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()

	dbStatus := "ok"
	if err := h.postgres.Ping(healthCtx); err != nil {
		dbStatus = "error"
	}

	redisStatus := "ok"
	if err := h.redis.Ping(healthCtx); err != nil {
		redisStatus = "error"
	}

	statusCode := http.StatusOK
	if dbStatus != "ok" || redisStatus != "ok" {
		statusCode = http.StatusServiceUnavailable
	}

	c.JSON(statusCode, gin.H{
		"status": "ok",
		"db":     dbStatus,
		"redis":  redisStatus,
	})
}
