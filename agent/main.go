package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/joho/godotenv"
)

func main() {
	if err := godotenv.Load(".env"); err != nil {
		log.Printf("[DeviceSync Agent] warning: load agent/.env: %v", err)
	}

	backendURL := envWithDefault("BACKEND_URL", "http://127.0.0.1:8080")
	apiKey := os.Getenv("API_KEY")
	if apiKey == "" {
		log.Fatal("API_KEY not set in agent/.env")
	}

	pollIntervalSeconds, err := strconv.Atoi(envWithDefault("POLL_INTERVAL_SECONDS", "30"))
	if err != nil {
		log.Fatalf("invalid POLL_INTERVAL_SECONDS: %v", err)
	}

	_ = uuid.Nil
	client := NewClient(backendURL, apiKey)
	agent := New(client, time.Duration(pollIntervalSeconds)*time.Second)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	fmt.Println("[DeviceSync Agent] Starting...")
	if err := agent.Run(ctx); err != nil {
		log.Fatal(err)
	}
	fmt.Println("[DeviceSync Agent] Stopped.")
}

func envWithDefault(key string, fallback string) string {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	return value
}
