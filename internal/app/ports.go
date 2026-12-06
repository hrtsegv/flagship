// Package app contains the application/use-case layer: it validates input,
// enforces cross-aggregate rules (e.g. an environment's project must
// exist), and orchestrates calls to the repository layer. It has no
// knowledge of HTTP or any other transport.
package app

import (
	"context"
	"crypto/sha256"

	"github.com/hrtsegv/flagship/internal/domain"
)

// SDKTokenRepository persists credential metadata and one-way token digests.
type SDKTokenRepository interface {
	CreateSDKToken(ctx context.Context, token domain.SDKToken, digest [sha256.Size]byte) error
	ListSDKTokens(ctx context.Context, environmentID string) ([]domain.SDKToken, error)
	LookupSDKToken(ctx context.Context, digest [sha256.Size]byte) (domain.SDKToken, error)
	RevokeSDKToken(ctx context.Context, environmentID, tokenID string) error
}

// ProjectRepository persists and retrieves projects.
type ProjectRepository interface {
	Create(ctx context.Context, project domain.Project) (domain.Project, error)
	List(ctx context.Context) ([]domain.Project, error)
	GetByID(ctx context.Context, id string) (domain.Project, error)
}

// EnvironmentRepository persists and retrieves environments.
type EnvironmentRepository interface {
	Create(ctx context.Context, env domain.Environment) (domain.Environment, error)
	ListByProject(ctx context.Context, projectID string) ([]domain.Environment, error)
	GetByID(ctx context.Context, id string) (domain.Environment, error)
}

// FlagRepository persists and retrieves flags.
type FlagRepository interface {
	Create(ctx context.Context, flag domain.Flag) (domain.Flag, error)
	ListByEnvironment(ctx context.Context, environmentID string) ([]domain.Flag, error)
	GetByID(ctx context.Context, id string) (domain.Flag, error)
	Update(ctx context.Context, id string, patch domain.FlagPatch) (domain.Flag, error)
	Delete(ctx context.Context, id string) error
	History(ctx context.Context, id string, beforeVersion, limit int) ([]domain.FlagChange, error)
	Rollback(ctx context.Context, id string, configVersion int) (domain.FlagChange, error)
	Snapshot(ctx context.Context, environmentID string) (version int, flags []domain.Flag, err error)
	// On error no subscription is registered. An unavailable replay with a
	// nil error still provides a live subscription for snapshot recovery.
	SubscribeFrom(ctx context.Context, environmentID string, sinceVersion int) (events []domain.ConfigEvent, replayable bool, live <-chan domain.ConfigEvent, unsubscribe func(), err error)
}
