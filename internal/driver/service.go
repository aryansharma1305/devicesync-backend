package driver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Service struct {
	db *pgxpool.Pool
}

type DriverInfo struct {
	VendorID          string  `json:"vendor_id"`
	DeviceID          string  `json:"device_id"`
	RecommendedDriver string  `json:"recommended_driver"`
	DownloadURL       string  `json:"download_url"`
	Checksum          string  `json:"checksum"`
	RiskLevel         string  `json:"risk_level"`
	AvgScore          float64 `json:"avg_score"`
}

type ServiceError struct {
	Code    string
	Message string
}

func (e *ServiceError) Error() string {
	return e.Message
}

func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db}
}

func (s *Service) GetDriver(ctx context.Context, vendorID, deviceID string) (DriverInfo, error) {
	var info DriverInfo
	var recommendedDriver sql.NullString

	err := s.db.QueryRow(ctx, `
		SELECT vendor_id, device_id, recommended_driver, avg_score, risk_level
		FROM compatibility
		WHERE vendor_id=$1 AND device_id=$2
		ORDER BY updated_at DESC
		LIMIT 1
	`, vendorID, deviceID).Scan(&info.VendorID, &info.DeviceID, &recommendedDriver, &info.AvgScore, &info.RiskLevel)
	if err == nil {
		if recommendedDriver.Valid {
			info.RecommendedDriver = recommendedDriver.String
		}
		info.DownloadURL = fmt.Sprintf("/drivers/%s/%s/%s", info.VendorID, info.DeviceID, info.RecommendedDriver)
		info.Checksum = ""
		return info, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return DriverInfo{}, &ServiceError{Code: "DEVICE_NOT_FOUND", Message: "No driver found for that vendor/device"}
	}

	return DriverInfo{}, fmt.Errorf("select driver: %w", err)
}
