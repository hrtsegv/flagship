package postgres

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hrtsegv/flagship/internal/domain"
)

// SDKTokenRepository persists scoped SDK credentials in PostgreSQL.
type SDKTokenRepository struct{ pool *pgxpool.Pool }

func NewSDKTokenRepository(pool *pgxpool.Pool) *SDKTokenRepository {
	return &SDKTokenRepository{pool: pool}
}

func (r *SDKTokenRepository) CreateSDKToken(ctx context.Context, token domain.SDKToken, digest [sha256.Size]byte) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO sdk_tokens (id, environment_id, name, digest, created_at)
		VALUES ($1, $2, $3, $4, $5)`, token.ID, token.EnvironmentID, token.Name, digest[:], token.CreatedAt)
	if isUniqueViolation(err) {
		return domain.ErrDuplicateKey
	}
	if err != nil {
		return fmt.Errorf("postgres: create SDK token: %w", err)
	}
	return nil
}

func (r *SDKTokenRepository) LookupSDKToken(ctx context.Context, digest [sha256.Size]byte) (domain.SDKToken, error) {
	var token domain.SDKToken
	err := r.pool.QueryRow(ctx, `
		SELECT id, environment_id, name, created_at
		FROM sdk_tokens WHERE digest = $1`, digest[:]).
		Scan(&token.ID, &token.EnvironmentID, &token.Name, &token.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SDKToken{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.SDKToken{}, fmt.Errorf("postgres: lookup SDK token: %w", err)
	}
	return token, nil
}

func (r *SDKTokenRepository) ListSDKTokens(ctx context.Context, environmentID string) ([]domain.SDKToken, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, environment_id, name, created_at
		FROM sdk_tokens WHERE environment_id = $1 ORDER BY created_at, id`, environmentID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list SDK tokens: %w", err)
	}
	tokens, err := pgx.CollectRows(rows, pgx.RowToStructByPos[domain.SDKToken])
	if err != nil {
		return nil, fmt.Errorf("postgres: read SDK tokens: %w", err)
	}
	return tokens, nil
}

func (r *SDKTokenRepository) RevokeSDKToken(ctx context.Context, environmentID, tokenID string) error {
	if _, err := r.pool.Exec(ctx, `DELETE FROM sdk_tokens WHERE environment_id = $1 AND id = $2`, environmentID, tokenID); err != nil {
		return fmt.Errorf("postgres: revoke SDK token: %w", err)
	}
	return nil
}
