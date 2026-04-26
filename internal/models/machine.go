package models

import (
	"time"

	"github.com/google/uuid"
)

type Machine struct {
	ID          uuid.UUID `db:"id" json:"id"`
	MachineHash string    `db:"machine_hash" json:"machine_hash"`
	OS          string    `db:"os" json:"os"`
	OSVersion   string    `db:"os_version" json:"os_version"`
	OrgID       uuid.UUID `db:"org_id" json:"org_id"`
	LastSeen    time.Time `db:"last_seen" json:"last_seen"`
	CreatedAt   time.Time `db:"created_at" json:"created_at"`
}
