package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/hrtsegv/flagship/internal/domain"
)

// History returns the flag's durable changes, including after deletion.
func (r *FlagRepository) History(ctx context.Context, id string, beforeVersion, limit int) ([]domain.FlagChange, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT config_version, actor, changed_at, rollback_of, before_state, after_state
		FROM flag_history
		WHERE flag_id = $1 AND ($2 = 0 OR config_version < $2)
		ORDER BY config_version DESC LIMIT $3`, id, beforeVersion, limit)
	if err != nil {
		return nil, fmt.Errorf("postgres: query flag history: %w", err)
	}
	defer rows.Close()
	changes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.FlagChange, error) {
		return scanFlagChange(row)
	})
	if err != nil {
		return nil, fmt.Errorf("postgres: read flag history: %w", err)
	}
	return changes, nil
}

// Rollback writes the before state of a historical change as a new mutation.
func (r *FlagRepository) Rollback(ctx context.Context, id string, configVersion int) (domain.FlagChange, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.FlagChange{}, fmt.Errorf("postgres: begin rollback flag: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	source, err := scanFlagChange(tx.QueryRow(ctx, `
		SELECT config_version, actor, changed_at, rollback_of, before_state, after_state
		FROM flag_history WHERE flag_id = $1 AND config_version = $2`, id, configVersion))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.FlagChange{}, fmt.Errorf("%w: flag change at version %d", domain.ErrNotFound, configVersion)
	}
	if err != nil {
		return domain.FlagChange{}, fmt.Errorf("postgres: load rollback source: %w", err)
	}

	current, err := lockFlag(ctx, tx, id)
	var before *domain.Flag
	lastVersion := current.Version
	switch {
	case err == nil:
		before = &current
	case !errors.Is(err, domain.ErrNotFound):
		return domain.FlagChange{}, err
	case source.Before == nil:
		return domain.FlagChange{}, domain.ErrFlagAbsent
	default:
		err := tx.QueryRow(ctx, `
			SELECT (COALESCE(after_state, before_state)->>'version')::int
			FROM flag_history WHERE flag_id = $1 ORDER BY config_version DESC LIMIT 1`, id).Scan(&lastVersion)
		if err != nil {
			return domain.FlagChange{}, fmt.Errorf("postgres: read last flag version: %w", err)
		}
	}

	now := time.Now().UTC()
	after := source.Restore(lastVersion, now)
	switch {
	case after == nil:
		err = deleteFlag(ctx, tx, id)
	case before == nil:
		err = insertFlag(ctx, tx, *after)
	default:
		err = updateFlag(ctx, tx, *after)
	}
	if err != nil {
		return domain.FlagChange{}, err
	}
	change := domain.NewFlagChange(ctx, before, after, &configVersion, now)
	return r.commitFlagChange(ctx, tx, change)
}

// commitFlagChange records audit history and SDK replay in the same transaction
// as the flag write. The caller holds r.mu through live publication.
func (r *FlagRepository) commitFlagChange(ctx context.Context, tx pgx.Tx, change domain.FlagChange) (domain.FlagChange, error) {
	event, err := recordMutation(ctx, tx, change.ConfigEvent(), change.ChangedAt)
	if err != nil {
		return domain.FlagChange{}, err
	}
	flag := change.After
	if flag == nil {
		flag = change.Before
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO flag_history
		    (environment_id, config_version, flag_id, actor, changed_at, rollback_of, before_state, after_state)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		event.EnvironmentID, event.Version, flag.ID, change.Actor, change.ChangedAt, change.RollbackOf, change.Before, change.After)
	if err != nil {
		return domain.FlagChange{}, fmt.Errorf("postgres: record flag history: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.FlagChange{}, fmt.Errorf("postgres: commit flag mutation: %w", err)
	}
	change.ConfigVersion = event.Version
	r.publishLocked(event)
	return change, nil
}

func scanFlagChange(row rowScanner) (domain.FlagChange, error) {
	var change domain.FlagChange
	err := row.Scan(&change.ConfigVersion, &change.Actor, &change.ChangedAt, &change.RollbackOf, &change.Before, &change.After)
	return change, err
}
