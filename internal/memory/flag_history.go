package memory

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/hrtsegv/flagship/internal/domain"
)

// History returns the flag's changes in descending configuration version order.
func (r *FlagRepository) History(ctx context.Context, id string, beforeVersion, limit int) ([]domain.FlagChange, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	changes := r.history[id]
	end := len(changes)
	if beforeVersion != 0 {
		end = sort.Search(end, func(i int) bool { return changes[i].ConfigVersion >= beforeVersion })
	}
	out := make([]domain.FlagChange, 0, min(end, limit))
	for i := end - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, copyFlagChange(changes[i]))
	}
	return out, nil
}

// Rollback writes the before state of a historical change as a new mutation.
func (r *FlagRepository) Rollback(ctx context.Context, id string, configVersion int) (domain.FlagChange, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	changes := r.history[id]
	i := sort.Search(len(changes), func(i int) bool { return changes[i].ConfigVersion >= configVersion })
	if i == len(changes) || changes[i].ConfigVersion != configVersion {
		return domain.FlagChange{}, fmt.Errorf("%w: flag change at version %d", domain.ErrNotFound, configVersion)
	}
	source := changes[i]
	current, exists := r.byID[id]
	var before *domain.Flag
	lastVersion := current.Version
	if exists {
		before = &current
	} else {
		if source.Before == nil {
			return domain.FlagChange{}, domain.ErrFlagAbsent
		}
		lastVersion = changes[len(changes)-1].Before.Version
		index := flagKeyIndex(source.Before.EnvironmentID, source.Before.Key)
		if _, taken := r.keys[index]; taken {
			return domain.FlagChange{}, fmt.Errorf("%w: flag key %q", domain.ErrDuplicateKey, source.Before.Key)
		}
	}

	now := time.Now().UTC()
	after := source.Restore(lastVersion, now)
	if after == nil {
		delete(r.byID, id)
		delete(r.keys, flagKeyIndex(current.EnvironmentID, current.Key))
	} else {
		r.byID[id] = *after
		r.keys[flagKeyIndex(after.EnvironmentID, after.Key)] = struct{}{}
	}
	change := r.recordChange(domain.NewFlagChange(ctx, before, after, &configVersion, now))
	return copyFlagChange(change), nil
}

func copyFlagChange(change domain.FlagChange) domain.FlagChange {
	if change.Before != nil {
		before := *change.Before
		change.Before = &before
	}
	if change.After != nil {
		after := *change.After
		change.After = &after
	}
	if change.RollbackOf != nil {
		version := *change.RollbackOf
		change.RollbackOf = &version
	}
	return change
}
