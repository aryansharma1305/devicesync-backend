package models

import (
	"time"

	"github.com/google/uuid"
)

type Device struct {
	ID            uuid.UUID `db:"id" json:"id"`
	MachineID     uuid.UUID `db:"machine_id" json:"machine_id"`
	VendorID      string    `db:"vendor_id" json:"vendor_id"`
	DeviceID      string    `db:"device_id" json:"device_id"`
	Class         string    `db:"class" json:"class"`
	Name          *string   `db:"name" json:"name,omitempty"`
	CurrentDriver *string   `db:"current_driver" json:"current_driver,omitempty"`
	Status        string    `db:"status" json:"status"`
	UpdatedAt     time.Time `db:"updated_at" json:"updated_at"`
}
