package domain

import "github.com/hrtsegv/flagship/targeting"

// ConfigEventType identifies what kind of change a ConfigEvent represents.
type ConfigEventType string

const (
	ConfigEventFlagCreated ConfigEventType = "flag_created"
	ConfigEventFlagUpdated ConfigEventType = "flag_updated"
	ConfigEventFlagDeleted ConfigEventType = "flag_deleted"
)

// ConfigEvent is one versioned change to an environment's configuration.
//
// Version is the environment's configuration version produced by applying
// this event, and doubles as the event's identity: the events for an
// environment form a single gap-free sequence, so replaying them in
// version order from an empty configuration always reconstructs the same
// state. Recording an event and incrementing the environment's version are
// the same operation, so a version can never mean two different things.
type ConfigEvent struct {
	EnvironmentID string
	Version       int
	Type          ConfigEventType
	FlagKey       string
	Rules         targeting.Rules
	Rollout       targeting.Rollout
	Enabled       bool // meaningful for created/updated events only
}

// ConfigEvent captures the flag's evaluation settings for a mutation.
// Its repository assigns the environment configuration version.
func (f Flag) ConfigEvent(kind ConfigEventType) ConfigEvent {
	event := ConfigEvent{EnvironmentID: f.EnvironmentID, FlagKey: f.Key, Type: kind}
	if kind != ConfigEventFlagDeleted {
		event.Enabled = f.Enabled
		event.Rules = f.Rules
		event.Rollout = f.Rollout
	}
	return event
}
