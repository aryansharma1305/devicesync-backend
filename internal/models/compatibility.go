package models

import (
	"time"

	"github.com/google/uuid"
)

type Compatibility struct {
	ID                uuid.UUID `db:"id" json:"id"`
	VendorID          string    `db:"vendor_id" json:"vendor_id"`
	DeviceID          string    `db:"device_id" json:"device_id"`
	OSVersion         string    `db:"os_version" json:"os_version"`
	RecommendedDriver *string   `db:"recommended_driver" json:"recommended_driver,omitempty"`
	AvgScore          float64   `db:"avg_score" json:"avg_score"`
	RiskLevel         string    `db:"risk_level" json:"risk_level"`
	SampleCount       int       `db:"sample_count" json:"sample_count"`
	UpdatedAt         time.Time `db:"updated_at" json:"updated_at"`
}
