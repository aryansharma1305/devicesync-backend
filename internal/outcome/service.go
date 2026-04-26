package outcome

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

const retrainCounterKey = "outcomes:since_retrain"

type Service struct {
	db    *pgxpool.Pool
	rdb   *redis.Client
	mlURL string
}

type ServiceError struct {
	Code    string
	Message string
}

func (e *ServiceError) Error() string {
	return e.Message
}

func NewService(db *pgxpool.Pool, rdb *redis.Client, mlURL string) *Service {
	return &Service{
		db:    db,
		rdb:   rdb,
		mlURL: mlURL,
	}
}

func (s *Service) Validate(ctx context.Context, payload OutcomePayload) error {
	if payload.MachineID == "" || payload.VendorID == "" || payload.DeviceID == "" || payload.DriverVersion == "" || payload.OSVersion == "" {
		return &ServiceError{Code: "INVALID_PAYLOAD", Message: "Missing required outcome fields"}
	}
	if !validResult(payload.Result) {
		return &ServiceError{Code: "INVALID_PAYLOAD", Message: "result must be one of success, failure, partial"}
	}

	machineID, err := uuid.Parse(payload.MachineID)
	if err != nil {
		return &ServiceError{Code: "INVALID_PAYLOAD", Message: "machine_id must be a valid UUID"}
	}

	var existingID uuid.UUID
	err = s.db.QueryRow(ctx, "SELECT id FROM machines WHERE id=$1", machineID).Scan(&existingID)
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return &ServiceError{Code: "MACHINE_NOT_FOUND", Message: "Machine not found"}
	}

	return fmt.Errorf("select machine: %w", err)
}

func (s *Service) Persist(ctx context.Context, payload OutcomePayload) error {
	machineID, err := uuid.Parse(payload.MachineID)
	if err != nil {
		return fmt.Errorf("parse machine id: %w", err)
	}

	if _, err := s.db.Exec(ctx, `
		INSERT INTO outcomes
			(machine_id, vendor_id, device_id, driver_version, os_version, result, error_code, reported_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
	`, machineID, payload.VendorID, payload.DeviceID, payload.DriverVersion, payload.OSVersion, payload.Result, nullableString(payload.ErrorCode)); err != nil {
		return fmt.Errorf("insert outcome: %w", err)
	}

	return nil
}

func (s *Service) RecalcCompatScore(ctx context.Context, vendorID, deviceID, osVersion string) error {
	rows, err := s.db.Query(ctx, `
		SELECT result FROM outcomes
		WHERE vendor_id=$1 AND device_id=$2 AND os_version=$3
		ORDER BY reported_at DESC LIMIT 1000
	`, vendorID, deviceID, osVersion)
	if err != nil {
		return fmt.Errorf("select outcomes: %w", err)
	}
	defer rows.Close()

	var total float64
	var count int
	for rows.Next() {
		var result string
		if err := rows.Scan(&result); err != nil {
			return fmt.Errorf("scan outcome result: %w", err)
		}
		total += scoreForResult(result)
		count++
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate outcomes: %w", err)
	}
	if count == 0 {
		return nil
	}

	avgScore := total / float64(count)
	riskLevel := riskLevelForScore(avgScore)

	if _, err := s.db.Exec(ctx, `
		INSERT INTO compatibility
			(vendor_id, device_id, os_version, avg_score, risk_level, sample_count, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, NOW())
		ON CONFLICT (vendor_id, device_id, os_version)
		DO UPDATE SET
			avg_score = EXCLUDED.avg_score,
			risk_level = EXCLUDED.risk_level,
			sample_count = EXCLUDED.sample_count,
			updated_at = NOW()
	`, vendorID, deviceID, osVersion, avgScore, riskLevel, count); err != nil {
		return fmt.Errorf("upsert compatibility: %w", err)
	}

	return nil
}

func (s *Service) InvalidateCache(ctx context.Context, vendorID, deviceID, osVersion string) error {
	if err := s.rdb.Del(ctx, compatKey(vendorID, deviceID, osVersion)).Err(); err != nil {
		return fmt.Errorf("delete compat cache: %w", err)
	}
	return nil
}

func (s *Service) MaybeEnqueueRetrain(ctx context.Context) error {
	count, err := s.rdb.Incr(ctx, retrainCounterKey).Result()
	if err != nil {
		log.Printf("increment retrain counter: %v", err)
		return nil
	}

	if count < 500 {
		return nil
	}

	if err := s.rdb.Set(ctx, retrainCounterKey, 0, 0).Err(); err != nil {
		log.Printf("reset retrain counter: %v", err)
		return nil
	}

	if strings.TrimSpace(s.mlURL) == "" {
		log.Printf("skip retrain request: ML service URL is empty")
		return nil
	}

	requestURL := strings.TrimRight(s.mlURL, "/") + "/retrain"
	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Post(requestURL, "application/json", bytes.NewBufferString("{}"))
	if err != nil {
		log.Printf("post retrain request: %v", err)
		return nil
	}
	defer func() {
		if err := response.Body.Close(); err != nil {
			log.Printf("close retrain response body: %v", err)
		}
	}()

	if response.StatusCode >= http.StatusBadRequest {
		log.Printf("retrain request returned status %d", response.StatusCode)
		return nil
	}

	log.Printf("retrain request enqueued")
	return nil
}

func compatKey(vendorID, deviceID, osVersion string) string {
	return fmt.Sprintf("compat:%s:%s:%s", vendorID, deviceID, osVersion)
}

func validResult(result string) bool {
	return result == "success" || result == "failure" || result == "partial"
}

func scoreForResult(result string) float64 {
	switch result {
	case "success":
		return 1.0
	case "partial":
		return 0.5
	default:
		return 0.0
	}
}

func riskLevelForScore(score float64) string {
	if score >= 0.85 {
		return "low"
	}
	if score >= 0.50 {
		return "medium"
	}
	return "high"
}

func nullableString(value string) sql.NullString {
	if value == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: value, Valid: true}
}
