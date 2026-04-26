package models

import (
	"time"

	"github.com/google/uuid"
)

type Outcome struct {
	ID            uuid.UUID `db:"id" json:"id"`
	MachineID     uuid.UUID `db:"machine_id" json:"machine_id"`
	VendorID      string    `db:"vendor_id" json:"vendor_id"`
	DeviceID      string    `db:"device_id" json:"device_id"`
	DriverVersion string    `db:"driver_version" json:"driver_version"`
	OSVersion     string    `db:"os_version" json:"os_version"`
	Result        string    `db:"result" json:"result"`
	ErrorCode     *string   `db:"error_code" json:"error_code,omitempty"`
	ReportedAt    time.Time `db:"reported_at" json:"reported_at"`
}
