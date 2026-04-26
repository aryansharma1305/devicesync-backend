package models

import (
	"time"

	"github.com/google/uuid"
)

type Org struct {
	ID         uuid.UUID `db:"id" json:"id"`
	Name       string    `db:"name" json:"name"`
	Plan       string    `db:"plan" json:"plan"`
	APIKeyHash string    `db:"api_key_hash" json:"-"`
	CreatedAt  time.Time `db:"created_at" json:"created_at"`
}
