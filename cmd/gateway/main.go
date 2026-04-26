package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"time"

	"devicesync/internal/auth"
	"devicesync/internal/db"
	"devicesync/internal/driver"
	"devicesync/internal/fleet"
	"devicesync/internal/health"
	"devicesync/internal/onboarding"
	"devicesync/internal/outcome"
	"devicesync/internal/scan"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
)

func main() {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Fatalf("load .env: %v", err)
	}

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		log.Fatal("DATABASE_URL is required")
	}

	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		log.Fatal("REDIS_URL is required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	postgresPool, err := db.NewPostgresPool(ctx, databaseURL)
	if err != nil {
		log.Fatalf("connect postgres: %v", err)
	}
	defer postgresPool.Close()

	redisClient, err := db.NewRedisClient(ctx, redisURL)
	if err != nil {
		log.Fatalf("connect redis: %v", err)
	}
	defer func() {
		if closeErr := redisClient.Close(); closeErr != nil {
			log.Printf("close redis: %v", closeErr)
		}
	}()

	router := gin.New()
	router.Use(gin.Logger(), gin.Recovery())

	healthHandler := health.NewHandler(postgresPool, health.RedisClientPinger{Client: redisClient})
	scanSvc := scan.NewService(postgresPool, redisClient, os.Getenv("ML_SERVICE_URL"))
	outcomeSvc := outcome.NewService(postgresPool, redisClient, os.Getenv("ML_SERVICE_URL"))
	driverSvc := driver.NewService(postgresPool)
	fleetSvc := fleet.NewService(postgresPool)
	onboardingSvc := onboarding.NewService(postgresPool)

	internal := router.Group("/internal")
	internal.GET("/health", healthHandler.Check)
	internal.POST("/retrain", stubOK)

	agent := router.Group("/api/v1/agent")
	agent.Use(auth.RequireAPIKey(postgresPool))
	agent.POST("/scan", scan.Handler(scanSvc))
	agent.POST("/outcome", outcome.Handler(outcomeSvc))
	agent.GET("/drivers/:vendor_id/:device_id", driver.Handler(driverSvc))

	dashboard := router.Group("/api/v1")
	dashboard.Use(auth.RequireJWT())
	dashboard.GET("/fleet/devices", fleet.ListDevicesHandler(fleetSvc))
	dashboard.GET("/fleet/summary", fleet.GetSummaryHandler(fleetSvc))
	dashboard.GET("/fleet/machines", fleet.ListMachinesHandler(fleetSvc))
	dashboard.GET("/fleet/machines/:id", fleet.GetMachineHandler(fleetSvc))

	router.POST("/api/v1/auth/register", onboarding.RegisterHandler(onboardingSvc))
	router.POST("/api/v1/auth/login", onboarding.LoginHandler(onboardingSvc))
	router.POST("/api/v1/auth/refresh", stubOK)

	org := router.Group("/api/v1/org")
	org.Use(auth.RequireJWT())
	org.POST("/keys", onboarding.CreateAPIKeyHandler(onboardingSvc))
	org.GET("/keys", onboarding.ListAPIKeysHandler(onboardingSvc))
	org.DELETE("/keys/:key_id", onboarding.RevokeAPIKeyHandler(onboardingSvc))

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	server := &http.Server{
		Addr:              "127.0.0.1:" + port,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Printf("gateway listening on 127.0.0.1:%s", port)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("gateway server: %v", err)
	}
}

func stubOK(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}
