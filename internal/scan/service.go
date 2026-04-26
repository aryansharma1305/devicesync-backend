package scan

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"devicesync/internal/models"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

type Service struct {
	db    *pgxpool.Pool
	rdb   *redis.Client
	mlURL string
}

func NewService(db *pgxpool.Pool, rdb *redis.Client, mlURL ...string) *Service {
	configuredMLURL := ""
	if len(mlURL) > 0 {
		configuredMLURL = mlURL[0]
	}

	return &Service{
		db:    db,
		rdb:   rdb,
		mlURL: configuredMLURL,
	}
}

func (s *Service) UpsertMachine(ctx context.Context, orgID, machineHash, osName, osVersion string) (string, error) {
	var machineID uuid.UUID
	err := s.db.QueryRow(ctx, "SELECT id FROM machines WHERE machine_hash=$1", machineHash).Scan(&machineID)
	if err == nil {
		if _, err := s.db.Exec(ctx, "UPDATE machines SET last_seen=NOW() WHERE id=$1", machineID); err != nil {
			return "", fmt.Errorf("update machine last_seen: %w", err)
		}
		return machineID.String(), nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("select machine: %w", err)
	}

	parsedOrgID, err := uuid.Parse(orgID)
	if err != nil {
		return "", fmt.Errorf("parse org id: %w", err)
	}

	err = s.db.QueryRow(ctx, `
		INSERT INTO machines (org_id, machine_hash, os, os_version)
		VALUES ($1, $2, $3, $4)
		RETURNING id
	`, parsedOrgID, machineHash, osName, osVersion).Scan(&machineID)
	if err != nil {
		return "", fmt.Errorf("insert machine: %w", err)
	}

	return machineID.String(), nil
}

func (s *Service) UpsertDevices(ctx context.Context, machineID string, devices []models.DeviceInput) error {
	parsedMachineID, err := uuid.Parse(machineID)
	if err != nil {
		return fmt.Errorf("parse machine id: %w", err)
	}

	for index := range devices {
		device := devices[index]
		var existingID uuid.UUID
		err := s.db.QueryRow(ctx, `
			SELECT id FROM devices
			WHERE machine_id=$1 AND vendor_id=$2 AND device_id=$3
		`, parsedMachineID, device.VendorID, device.DeviceID).Scan(&existingID)
		if err == nil {
			if _, err := s.db.Exec(ctx, `
				UPDATE devices
				SET current_driver=$1, status='unknown', updated_at=NOW()
				WHERE id=$2
			`, nullableString(device.CurrentDriver), existingID); err != nil {
				return fmt.Errorf("update device: %w", err)
			}
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("select device: %w", err)
		}

		if _, err := s.db.Exec(ctx, `
			INSERT INTO devices (machine_id, vendor_id, device_id, class, name, current_driver, status)
			VALUES ($1, $2, $3, $4, $5, $6, 'unknown')
		`, parsedMachineID, device.VendorID, device.DeviceID, device.Class, nullableString(device.Name), nullableString(device.CurrentDriver)); err != nil {
			return fmt.Errorf("insert device: %w", err)
		}
	}

	return nil
}

func (s *Service) LookupCompat(ctx context.Context, vendorID, deviceID, osVersion string) (models.CompatResult, error) {
	key := compatKey(vendorID, deviceID, osVersion)

	cached, err := s.rdb.Get(ctx, key).Result()
	if err == nil {
		var result models.CompatResult
		if err := json.Unmarshal([]byte(cached), &result); err != nil {
			return models.CompatResult{}, fmt.Errorf("unmarshal compat cache: %w", err)
		}
		return result, nil
	}
	if !errors.Is(err, redis.Nil) {
		return models.CompatResult{}, fmt.Errorf("get compat cache: %w", err)
	}

	var recommendedDriver sql.NullString
	var avgScore float64
	var riskLevel string
	err = s.db.QueryRow(ctx, `
		SELECT recommended_driver, avg_score, risk_level
		FROM compatibility
		WHERE vendor_id=$1 AND device_id=$2 AND os_version=$3
	`, vendorID, deviceID, osVersion).Scan(&recommendedDriver, &avgScore, &riskLevel)
	if err == nil {
		result := models.CompatResult{
			VendorID:          vendorID,
			DeviceID:          deviceID,
			RiskLevel:         riskLevel,
			AvgScore:          avgScore,
			RecommendedDriver: recommendedDriver.String,
		}
		if !recommendedDriver.Valid {
			result.RecommendedDriver = ""
		}

		payload, err := json.Marshal(result)
		if err != nil {
			return models.CompatResult{}, fmt.Errorf("marshal compat result: %w", err)
		}
		if err := s.rdb.Set(ctx, key, payload, 24*time.Hour).Err(); err != nil {
			return models.CompatResult{}, fmt.Errorf("set compat cache: %w", err)
		}

		return result, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return models.CompatResult{}, fmt.Errorf("select compatibility: %w", err)
	}

	mlResult, err := s.callMLPredict(ctx, vendorID, deviceID, osVersion)
	if err == nil {
		return mlResult, nil
	}
	log.Printf("ml predict unavailable for %s/%s/%s: %v", vendorID, deviceID, osVersion, err)

	return models.CompatResult{
		VendorID:          vendorID,
		DeviceID:          deviceID,
		RiskLevel:         "unknown",
		AvgScore:          -1,
		RecommendedDriver: "",
	}, nil
}

func (s *Service) callMLPredict(ctx context.Context, vendorID, deviceID, osVersion string) (models.CompatResult, error) {
	if strings.TrimSpace(s.mlURL) == "" {
		return models.CompatResult{}, errors.New("ML service URL is empty")
	}

	payload, err := json.Marshal(map[string]string{
		"vendor_id":  vendorID,
		"device_id":  deviceID,
		"os_version": osVersion,
	})
	if err != nil {
		return models.CompatResult{}, fmt.Errorf("marshal ml predict request: %w", err)
	}

	requestCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	requestURL := strings.TrimRight(s.mlURL, "/") + "/predict"
	request, err := http.NewRequestWithContext(requestCtx, http.MethodPost, requestURL, bytes.NewReader(payload))
	if err != nil {
		return models.CompatResult{}, fmt.Errorf("create ml predict request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")

	client := &http.Client{}
	response, err := client.Do(request)
	if err != nil {
		return models.CompatResult{}, fmt.Errorf("post ml predict request: %w", err)
	}
	defer func() {
		if err := response.Body.Close(); err != nil {
			log.Printf("close ml predict response body: %v", err)
		}
	}()

	if response.StatusCode != http.StatusOK {
		return models.CompatResult{}, fmt.Errorf("ml predict returned status %d", response.StatusCode)
	}

	var mlResponse struct {
		VendorID   string  `json:"vendor_id"`
		DeviceID   string  `json:"device_id"`
		AvgScore   float64 `json:"avg_score"`
		RiskLevel  string  `json:"risk_level"`
		Predicted  bool    `json:"predicted"`
		OSVersion  string  `json:"os_version"`
		DriverText string  `json:"recommended_driver"`
	}
	if err := json.NewDecoder(response.Body).Decode(&mlResponse); err != nil {
		return models.CompatResult{}, fmt.Errorf("decode ml predict response: %w", err)
	}
	if !mlResponse.Predicted {
		return models.CompatResult{}, errors.New("ml predict returned predicted=false")
	}

	result := models.CompatResult{
		VendorID:          vendorID,
		DeviceID:          deviceID,
		RiskLevel:         mlResponse.RiskLevel,
		AvgScore:          mlResponse.AvgScore,
		RecommendedDriver: "",
	}

	cachePayload, err := json.Marshal(result)
	if err != nil {
		return models.CompatResult{}, fmt.Errorf("marshal ml compat result: %w", err)
	}
	if err := s.rdb.Set(ctx, compatKey(vendorID, deviceID, osVersion), cachePayload, 24*time.Hour).Err(); err != nil {
		return models.CompatResult{}, fmt.Errorf("set ml compat cache: %w", err)
	}

	return result, nil
}

func compatKey(vendorID, deviceID, osVersion string) string {
	return fmt.Sprintf("compat:%s:%s:%s", vendorID, deviceID, osVersion)
}

func nullableString(value string) interface{} {
	if value == "" {
		return nil
	}
	return value
}
