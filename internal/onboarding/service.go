package onboarding

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"devicesync/internal/auth"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

const (
	CodeInvalidPayload     = "INVALID_PAYLOAD"
	CodeEmailTaken         = "EMAIL_TAKEN"
	CodeInvalidCredentials = "INVALID_CREDENTIALS"
	CodeKeyNotFound        = "KEY_NOT_FOUND"
)

type Service struct {
	db *pgxpool.Pool
}

type ServiceError struct {
	Code    string
	Message string
}

func (e ServiceError) Error() string {
	return e.Message
}

type OrgRegistration struct {
	OrgID     string `json:"org_id"`
	OrgName   string `json:"org_name"`
	UserID    string `json:"user_id"`
	Email     string `json:"email"`
	APIKey    string `json:"api_key"`
	KeyPrefix string `json:"key_prefix"`
}

type LoginResult struct {
	Token     string `json:"token"`
	ExpiresAt string `json:"expires_at"`
	UserID    string `json:"user_id"`
	OrgID     string `json:"org_id"`
}

type APIKeyResult struct {
	KeyID     string `json:"key_id"`
	Name      string `json:"name"`
	APIKey    string `json:"api_key"`
	KeyPrefix string `json:"key_prefix"`
	CreatedAt string `json:"created_at"`
}

type APIKeySummary struct {
	KeyID     string  `json:"key_id"`
	Name      string  `json:"name"`
	KeyPrefix string  `json:"key_prefix"`
	CreatedAt string  `json:"created_at"`
	LastUsed  *string `json:"last_used"`
}

func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db}
}

func (s *Service) RegisterOrg(ctx context.Context, orgName, ownerEmail, ownerPassword string) (OrgRegistration, error) {
	orgName = strings.TrimSpace(orgName)
	ownerEmail = strings.TrimSpace(ownerEmail)
	if orgName == "" {
		return OrgRegistration{}, ServiceError{Code: CodeInvalidPayload, Message: "Organization name is required"}
	}
	if !validEmail(ownerEmail) {
		return OrgRegistration{}, ServiceError{Code: CodeInvalidPayload, Message: "Valid email is required"}
	}
	if len(ownerPassword) < 8 {
		return OrgRegistration{}, ServiceError{Code: CodeInvalidPayload, Message: "Password must be at least 8 characters"}
	}

	var existingID uuid.UUID
	err := s.db.QueryRow(ctx, "SELECT id FROM users WHERE email=$1", ownerEmail).Scan(&existingID)
	if err == nil {
		return OrgRegistration{}, ServiceError{Code: CodeEmailTaken, Message: "Email is already registered"}
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return OrgRegistration{}, fmt.Errorf("check user email: %w", err)
	}

	rawKey, err := generateRawAPIKey()
	if err != nil {
		return OrgRegistration{}, err
	}
	apiKeyHash, err := bcrypt.GenerateFromPassword([]byte(rawKey), 10)
	if err != nil {
		return OrgRegistration{}, fmt.Errorf("hash api key: %w", err)
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(ownerPassword), 12)
	if err != nil {
		return OrgRegistration{}, fmt.Errorf("hash password: %w", err)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return OrgRegistration{}, fmt.Errorf("begin registration transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			rollbackCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if rollbackErr := tx.Rollback(rollbackCtx); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
				log.Printf("rollback registration transaction: %v", rollbackErr)
			}
		}
	}()

	var orgID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO orgs (name, plan, api_key_hash)
		VALUES ($1, 'free', $2)
		RETURNING id
	`, orgName, string(apiKeyHash)).Scan(&orgID)
	if err != nil {
		return OrgRegistration{}, fmt.Errorf("insert org: %w", err)
	}

	var userID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO users (org_id, email, password_hash, role)
		VALUES ($1, $2, $3, 'owner')
		RETURNING id
	`, orgID, ownerEmail, string(passwordHash)).Scan(&userID)
	if err != nil {
		return OrgRegistration{}, fmt.Errorf("insert user: %w", err)
	}

	keyPrefix := rawKey[:8]
	_, err = tx.Exec(ctx, `
		INSERT INTO api_keys (org_id, name, key_hash, key_prefix)
		VALUES ($1, 'Default agent key', $2, $3)
	`, orgID, string(apiKeyHash), keyPrefix)
	if err != nil {
		return OrgRegistration{}, fmt.Errorf("insert api key: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return OrgRegistration{}, fmt.Errorf("commit registration transaction: %w", err)
	}
	committed = true

	return OrgRegistration{
		OrgID:     orgID.String(),
		OrgName:   orgName,
		UserID:    userID.String(),
		Email:     ownerEmail,
		APIKey:    rawKey,
		KeyPrefix: keyPrefix,
	}, nil
}

func (s *Service) Login(ctx context.Context, email, password string) (LoginResult, error) {
	email = strings.TrimSpace(email)
	var userID uuid.UUID
	var orgID uuid.UUID
	var passwordHash string
	err := s.db.QueryRow(ctx, `
		SELECT id, org_id, password_hash
		FROM users
		WHERE email=$1
	`, email).Scan(&userID, &orgID, &passwordHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return LoginResult{}, ServiceError{Code: CodeInvalidCredentials, Message: "Invalid credentials"}
	}
	if err != nil {
		return LoginResult{}, fmt.Errorf("query user: %w", err)
	}

	if err := bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(password)); err != nil {
		return LoginResult{}, ServiceError{Code: CodeInvalidCredentials, Message: "Invalid credentials"}
	}

	_, err = s.db.Exec(ctx, "UPDATE users SET last_login=NOW() WHERE id=$1", userID)
	if err != nil {
		return LoginResult{}, fmt.Errorf("update last login: %w", err)
	}

	token, err := auth.IssueToken(userID.String(), orgID.String())
	if err != nil {
		return LoginResult{}, fmt.Errorf("issue token: %w", err)
	}

	return LoginResult{
		Token:     token,
		ExpiresAt: time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339),
		UserID:    userID.String(),
		OrgID:     orgID.String(),
	}, nil
}

func (s *Service) GenerateAPIKey(ctx context.Context, orgID, keyName string) (APIKeyResult, error) {
	keyName = strings.TrimSpace(keyName)
	if keyName == "" {
		return APIKeyResult{}, ServiceError{Code: CodeInvalidPayload, Message: "API key name is required"}
	}
	parsedOrgID, err := uuid.Parse(orgID)
	if err != nil {
		return APIKeyResult{}, ServiceError{Code: CodeInvalidPayload, Message: "Invalid organization id"}
	}

	rawKey, err := generateRawAPIKey()
	if err != nil {
		return APIKeyResult{}, err
	}
	keyHash, err := bcrypt.GenerateFromPassword([]byte(rawKey), 10)
	if err != nil {
		return APIKeyResult{}, fmt.Errorf("hash api key: %w", err)
	}
	keyPrefix := rawKey[:8]

	var keyID uuid.UUID
	var createdAt time.Time
	err = s.db.QueryRow(ctx, `
		INSERT INTO api_keys (org_id, name, key_hash, key_prefix)
		VALUES ($1, $2, $3, $4)
		RETURNING id, created_at
	`, parsedOrgID, keyName, string(keyHash), keyPrefix).Scan(&keyID, &createdAt)
	if err != nil {
		return APIKeyResult{}, fmt.Errorf("insert api key: %w", err)
	}

	return APIKeyResult{
		KeyID:     keyID.String(),
		Name:      keyName,
		APIKey:    rawKey,
		KeyPrefix: keyPrefix,
		CreatedAt: createdAt.UTC().Format(time.RFC3339),
	}, nil
}

func (s *Service) ListAPIKeys(ctx context.Context, orgID string) ([]APIKeySummary, error) {
	parsedOrgID, err := uuid.Parse(orgID)
	if err != nil {
		return nil, ServiceError{Code: CodeInvalidPayload, Message: "Invalid organization id"}
	}

	rows, err := s.db.Query(ctx, `
		SELECT id, name, key_prefix, created_at, last_used
		FROM api_keys
		WHERE org_id=$1
		ORDER BY created_at DESC
	`, parsedOrgID)
	if err != nil {
		return nil, fmt.Errorf("list api keys: %w", err)
	}
	defer rows.Close()

	keys := []APIKeySummary{}
	for rows.Next() {
		var keyID uuid.UUID
		var name string
		var keyPrefix string
		var createdAt time.Time
		var lastUsed *time.Time
		if err := rows.Scan(&keyID, &name, &keyPrefix, &createdAt, &lastUsed); err != nil {
			return nil, fmt.Errorf("scan api key: %w", err)
		}
		var lastUsedText *string
		if lastUsed != nil {
			formatted := lastUsed.UTC().Format(time.RFC3339)
			lastUsedText = &formatted
		}
		keys = append(keys, APIKeySummary{
			KeyID:     keyID.String(),
			Name:      name,
			KeyPrefix: keyPrefix,
			CreatedAt: createdAt.UTC().Format(time.RFC3339),
			LastUsed:  lastUsedText,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate api keys: %w", err)
	}

	return keys, nil
}

func (s *Service) RevokeAPIKey(ctx context.Context, orgID, keyID string) error {
	parsedOrgID, err := uuid.Parse(orgID)
	if err != nil {
		return ServiceError{Code: CodeInvalidPayload, Message: "Invalid organization id"}
	}
	parsedKeyID, err := uuid.Parse(keyID)
	if err != nil {
		return ServiceError{Code: CodeKeyNotFound, Message: "API key not found"}
	}

	tag, err := s.db.Exec(ctx, "DELETE FROM api_keys WHERE id=$1 AND org_id=$2", parsedKeyID, parsedOrgID)
	if err != nil {
		return fmt.Errorf("delete api key: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ServiceError{Code: CodeKeyNotFound, Message: "API key not found"}
	}

	return nil
}

func ErrorCode(err error) string {
	var serviceErr ServiceError
	if errors.As(err, &serviceErr) {
		return serviceErr.Code
	}
	return ""
}

func generateRawAPIKey() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("generate api key: %w", err)
	}
	return "ds_" + hex.EncodeToString(bytes), nil
}

func validEmail(email string) bool {
	at := strings.Index(email, "@")
	if at <= 0 || at == len(email)-1 {
		return false
	}
	return strings.Contains(email[at+1:], ".")
}
