package domain

import (
	"context"
	"time"
)

type flagActorKey struct{}

// WithOperator identifies a flag mutation authorized by the operator credential.
func WithOperator(ctx context.Context) context.Context {
	return context.WithValue(ctx, flagActorKey{}, "operator")
}

// FlagChange records the complete states on either side of a mutation.
// A nil state represents an absent flag.
type FlagChange struct {
	ConfigVersion int
	Actor         string
	ChangedAt     time.Time
	RollbackOf    *int
	Before        *Flag
	After         *Flag
}

func NewFlagChange(ctx context.Context, before, after *Flag, rollbackOf *int, now time.Time) FlagChange {
	actor, _ := ctx.Value(flagActorKey{}).(string)
	if actor == "" {
		actor = "system"
	}
	return FlagChange{Actor: actor, ChangedAt: now, Before: before, After: after, RollbackOf: rollbackOf}
}

// ConfigEvent derives the SDK event from the states on either side of the change.
func (c FlagChange) ConfigEvent() ConfigEvent {
	switch {
	case c.After == nil:
		return c.Before.ConfigEvent(ConfigEventFlagDeleted)
	case c.Before == nil:
		return c.After.ConfigEvent(ConfigEventFlagCreated)
	default:
		return c.After.ConfigEvent(ConfigEventFlagUpdated)
	}
}

// Restore returns the state to write when rolling back this change.
func (c FlagChange) Restore(lastFlagVersion int, now time.Time) *Flag {
	if c.Before == nil {
		return nil
	}
	flag := *c.Before
	flag.Version = lastFlagVersion + 1
	flag.UpdatedAt = now
	return &flag
}
