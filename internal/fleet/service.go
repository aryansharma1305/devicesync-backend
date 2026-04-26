package fleet

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Service struct {
	db *pgxpool.Pool
}

type DeviceRow struct {
	ID                string    `json:"id"`
	VendorID          string    `json:"vendor_id"`
	DeviceID          string    `json:"device_id"`
	Class             string    `json:"class"`
	Name              string    `json:"name"`
	CurrentDriver     string    `json:"current_driver"`
	Status            string    `json:"status"`
	UpdatedAt         time.Time `json:"updated_at"`
	MachineID         string    `json:"machine_id"`
	MachineHash       string    `json:"machine_hash"`
	OS                string    `json:"os"`
	OSVersion         string    `json:"os_version"`
	RiskLevel         string    `json:"risk_level"`
	AvgScore          float64   `json:"avg_score"`
	RecommendedDriver string    `json:"recommended_driver"`
}

type SummaryRow struct {
	TotalDevices int `json:"total_devices"`
	LowRisk      int `json:"low_risk"`
	MediumRisk   int `json:"medium_risk"`
	HighRisk     int `json:"high_risk"`
	UnknownRisk  int `json:"unknown"`
}

type MachineRow struct {
	ID          string    `json:"id"`
	MachineHash string    `json:"machine_hash"`
	OS          string    `json:"os"`
	OSVersion   string    `json:"os_version"`
	LastSeen    time.Time `json:"last_seen"`
	CreatedAt   time.Time `json:"created_at"`
}

type MachineDetail struct {
	MachineRow
	Devices []DeviceRow `json:"devices"`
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

func (s *Service) ListDevices(ctx context.Context, orgID string, after string, limit int, riskFilter string) ([]DeviceRow, string, error) {
	limit = normalizeLimit(limit)

	args := []interface{}{}
	conditions := []string{}
	if parsedOrgID, ok := parseOrgID(orgID); ok {
		args = append(args, parsedOrgID)
		conditions = append(conditions, fmt.Sprintf("m.org_id=$%d", len(args)))
	}
	if riskFilter != "" {
		args = append(args, riskFilter)
		conditions = append(conditions, fmt.Sprintf("COALESCE(c.risk_level, 'unknown')=$%d", len(args)))
	}
	if after != "" {
		afterID, err := uuid.Parse(after)
		if err != nil {
			return nil, "", fmt.Errorf("parse after cursor: %w", err)
		}
		args = append(args, afterID)
		conditions = append(conditions, fmt.Sprintf("d.id>$%d", len(args)))
	}

	whereClause := ""
	if len(conditions) > 0 {
		whereClause = "WHERE " + strings.Join(conditions, " AND ")
	}

	args = append(args, limit+1)
	query := fmt.Sprintf(`
		SELECT
			d.id, d.vendor_id, d.device_id, d.class, d.name,
			d.current_driver, d.status, d.updated_at,
			m.id AS machine_id, m.machine_hash, m.os, m.os_version,
			COALESCE(c.risk_level, 'unknown') AS risk_level,
			COALESCE(c.avg_score, -1) AS avg_score,
			COALESCE(c.recommended_driver, '') AS recommended_driver
		FROM devices d
		JOIN machines m ON m.id = d.machine_id
		LEFT JOIN compatibility c
			ON c.vendor_id = d.vendor_id
			AND c.device_id = d.device_id
			AND c.os_version = m.os_version
		%s
		ORDER BY d.id ASC
		LIMIT $%d
	`, whereClause, len(args))

	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, "", fmt.Errorf("list devices: %w", err)
	}
	defer rows.Close()

	devices := []DeviceRow{}
	for rows.Next() {
		var row DeviceRow
		var id uuid.UUID
		var machineID uuid.UUID
		var name sql.NullString
		var currentDriver sql.NullString
		if err := rows.Scan(
			&id, &row.VendorID, &row.DeviceID, &row.Class, &name,
			&currentDriver, &row.Status, &row.UpdatedAt,
			&machineID, &row.MachineHash, &row.OS, &row.OSVersion,
			&row.RiskLevel, &row.AvgScore, &row.RecommendedDriver,
		); err != nil {
			return nil, "", fmt.Errorf("scan device row: %w", err)
		}
		row.ID = id.String()
		row.MachineID = machineID.String()
		row.Name = name.String
		row.CurrentDriver = currentDriver.String
		row.UpdatedAt = row.UpdatedAt.UTC()
		devices = append(devices, row)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("iterate device rows: %w", err)
	}

	return paginateDeviceRows(devices, limit), nextDeviceCursor(devices, limit), nil
}

func (s *Service) GetSummary(ctx context.Context, orgID string) (SummaryRow, error) {
	args := []interface{}{}
	whereClause := ""
	if parsedOrgID, ok := parseOrgID(orgID); ok {
		args = append(args, parsedOrgID)
		whereClause = "WHERE m.org_id=$1"
	}

	query := fmt.Sprintf(`
		SELECT
			COUNT(d.id) AS total_devices,
			COUNT(CASE WHEN COALESCE(c.risk_level,'unknown')='low' THEN 1 END) AS low_risk,
			COUNT(CASE WHEN COALESCE(c.risk_level,'unknown')='medium' THEN 1 END) AS medium_risk,
			COUNT(CASE WHEN COALESCE(c.risk_level,'unknown')='high' THEN 1 END) AS high_risk,
			COUNT(CASE WHEN COALESCE(c.risk_level,'unknown')='unknown' THEN 1 END) AS unknown_risk
		FROM devices d
		JOIN machines m ON m.id = d.machine_id
		LEFT JOIN compatibility c
			ON c.vendor_id = d.vendor_id
			AND c.device_id = d.device_id
			AND c.os_version = m.os_version
		%s
	`, whereClause)

	var row SummaryRow
	if err := s.db.QueryRow(ctx, query, args...).Scan(&row.TotalDevices, &row.LowRisk, &row.MediumRisk, &row.HighRisk, &row.UnknownRisk); err != nil {
		return SummaryRow{}, fmt.Errorf("get summary: %w", err)
	}
	return row, nil
}

func (s *Service) ListMachines(ctx context.Context, orgID string, after string, limit int) ([]MachineRow, string, error) {
	limit = normalizeLimit(limit)

	args := []interface{}{}
	conditions := []string{}
	if parsedOrgID, ok := parseOrgID(orgID); ok {
		args = append(args, parsedOrgID)
		conditions = append(conditions, fmt.Sprintf("org_id=$%d", len(args)))
	}
	if after != "" {
		afterID, err := uuid.Parse(after)
		if err != nil {
			return nil, "", fmt.Errorf("parse after cursor: %w", err)
		}
		args = append(args, afterID)
		conditions = append(conditions, fmt.Sprintf("id>$%d", len(args)))
	}

	whereClause := ""
	if len(conditions) > 0 {
		whereClause = "WHERE " + strings.Join(conditions, " AND ")
	}

	args = append(args, limit+1)
	query := fmt.Sprintf(`
		SELECT id, machine_hash, os, os_version, last_seen, created_at
		FROM machines
		%s
		ORDER BY id ASC
		LIMIT $%d
	`, whereClause, len(args))

	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, "", fmt.Errorf("list machines: %w", err)
	}
	defer rows.Close()

	machines := []MachineRow{}
	for rows.Next() {
		row, err := scanMachineRow(rows)
		if err != nil {
			return nil, "", err
		}
		machines = append(machines, row)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("iterate machine rows: %w", err)
	}

	return paginateMachineRows(machines, limit), nextMachineCursor(machines, limit), nil
}

func (s *Service) GetMachine(ctx context.Context, orgID string, machineID string) (MachineDetail, error) {
	parsedMachineID, err := uuid.Parse(machineID)
	if err != nil {
		return MachineDetail{}, &ServiceError{Code: "MACHINE_NOT_FOUND", Message: "Machine not found"}
	}

	args := []interface{}{parsedMachineID}
	whereClause := "WHERE id=$1"
	if parsedOrgID, ok := parseOrgID(orgID); ok {
		args = append(args, parsedOrgID)
		whereClause = "WHERE id=$1 AND org_id=$2"
	}

	var machine MachineRow
	var dbMachineID uuid.UUID
	err = s.db.QueryRow(ctx, `
		SELECT id, machine_hash, os, os_version, last_seen, created_at
		FROM machines
		`+whereClause+`
	`, args...).Scan(&dbMachineID, &machine.MachineHash, &machine.OS, &machine.OSVersion, &machine.LastSeen, &machine.CreatedAt)
	if err == nil {
		machine.ID = dbMachineID.String()
		machine.LastSeen = machine.LastSeen.UTC()
		machine.CreatedAt = machine.CreatedAt.UTC()
	} else if errors.Is(err, pgx.ErrNoRows) {
		return MachineDetail{}, &ServiceError{Code: "MACHINE_NOT_FOUND", Message: "Machine not found"}
	} else {
		return MachineDetail{}, fmt.Errorf("get machine: %w", err)
	}

	rows, err := s.db.Query(ctx, `
		SELECT
			d.id, d.vendor_id, d.device_id, d.class, d.name,
			d.current_driver, d.status, d.updated_at,
			COALESCE(c.risk_level, 'unknown') AS risk_level,
			COALESCE(c.avg_score, -1) AS avg_score,
			COALESCE(c.recommended_driver, '') AS recommended_driver
		FROM devices d
		LEFT JOIN compatibility c
			ON c.vendor_id = d.vendor_id
			AND c.device_id = d.device_id
			AND c.os_version = $2
		WHERE d.machine_id = $1
		ORDER BY d.id ASC
	`, parsedMachineID, machine.OSVersion)
	if err != nil {
		return MachineDetail{}, fmt.Errorf("list machine devices: %w", err)
	}
	defer rows.Close()

	devices := []DeviceRow{}
	for rows.Next() {
		var row DeviceRow
		var id uuid.UUID
		var name sql.NullString
		var currentDriver sql.NullString
		if err := rows.Scan(
			&id, &row.VendorID, &row.DeviceID, &row.Class, &name,
			&currentDriver, &row.Status, &row.UpdatedAt,
			&row.RiskLevel, &row.AvgScore, &row.RecommendedDriver,
		); err != nil {
			return MachineDetail{}, fmt.Errorf("scan machine device row: %w", err)
		}
		row.ID = id.String()
		row.MachineID = machine.ID
		row.MachineHash = machine.MachineHash
		row.OS = machine.OS
		row.OSVersion = machine.OSVersion
		row.Name = name.String
		row.CurrentDriver = currentDriver.String
		row.UpdatedAt = row.UpdatedAt.UTC()
		devices = append(devices, row)
	}
	if err := rows.Err(); err != nil {
		return MachineDetail{}, fmt.Errorf("iterate machine device rows: %w", err)
	}

	return MachineDetail{MachineRow: machine, Devices: devices}, nil
}

type machineScanner interface {
	Scan(dest ...interface{}) error
}

func scanMachineRow(scanner machineScanner) (MachineRow, error) {
	var row MachineRow
	var id uuid.UUID
	if err := scanner.Scan(&id, &row.MachineHash, &row.OS, &row.OSVersion, &row.LastSeen, &row.CreatedAt); err != nil {
		return MachineRow{}, fmt.Errorf("scan machine row: %w", err)
	}
	row.ID = id.String()
	row.LastSeen = row.LastSeen.UTC()
	row.CreatedAt = row.CreatedAt.UTC()
	return row, nil
}

func parseOrgID(orgID string) (uuid.UUID, bool) {
	parsed, err := uuid.Parse(orgID)
	if err != nil {
		return uuid.Nil, false
	}
	return parsed, true
}

func normalizeLimit(limit int) int {
	if limit <= 0 {
		return 20
	}
	if limit > 100 {
		return 100
	}
	return limit
}

func paginateDeviceRows(rows []DeviceRow, limit int) []DeviceRow {
	if len(rows) > limit {
		return rows[:limit]
	}
	return rows
}

func nextDeviceCursor(rows []DeviceRow, limit int) string {
	if len(rows) > limit {
		return rows[limit-1].ID
	}
	return ""
}

func paginateMachineRows(rows []MachineRow, limit int) []MachineRow {
	if len(rows) > limit {
		return rows[:limit]
	}
	return rows
}

func nextMachineCursor(rows []MachineRow, limit int) string {
	if len(rows) > limit {
		return rows[limit-1].ID
	}
	return ""
}
