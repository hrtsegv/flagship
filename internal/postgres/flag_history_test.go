package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hrtsegv/flagship/internal/domain"
	"github.com/hrtsegv/flagship/targeting"
)

func TestFlagHistoryRestoresDeletedFlag(t *testing.T) {
	ctx := domain.WithOperator(t.Context())
	repo := newFlagRepo(t)
	rollout, err := targeting.NewRollout(0)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := targeting.NewRules(targeting.Rule{Attribute: "plan", Equals: "pro", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	flag := domain.Flag{
		ID: "original", EnvironmentID: "e1", Key: "checkout", Version: 1, CreatedAt: time.Now().UTC().Truncate(time.Microsecond),
		Name: "Checkout", Description: "Original description", Enabled: true, Rules: rules, Rollout: rollout,
	}
	flag.UpdatedAt = flag.CreatedAt
	// Simulate a flag that predates audit recording.
	tx, err := repo.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := insertFlag(ctx, tx, flag); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := repo.Delete(ctx, flag.ID); err != nil {
		t.Fatal(err)
	}
	repo = NewFlagRepository(repo.pool)
	changes, err := repo.History(ctx, flag.ID, 0, 50)
	if err != nil || len(changes) != 1 || changes[0].Actor != "operator" || changes[0].Before == nil || changes[0].After != nil {
		t.Fatalf("deletion history = %+v, %v", changes, err)
	}
	replacement := domain.Flag{ID: "replacement", EnvironmentID: flag.EnvironmentID, Key: flag.Key, Version: 1}
	if _, err := repo.Create(ctx, replacement); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Rollback(ctx, flag.ID, 1); !errors.Is(err, domain.ErrDuplicateKey) {
		t.Fatalf("rollback with reused key = %v", err)
	}
	if err := repo.Delete(ctx, replacement.ID); err != nil {
		t.Fatal(err)
	}
	rolledBack, err := repo.Rollback(ctx, flag.ID, 1)
	if err != nil || rolledBack.ConfigVersion != 4 || rolledBack.Before != nil || rolledBack.After == nil {
		t.Fatalf("restore deleted flag = %+v, %v", rolledBack, err)
	}
	got, err := repo.GetByID(ctx, flag.ID)
	if err != nil || got.Version != 2 || got.Name != flag.Name || got.Description != flag.Description ||
		!got.CreatedAt.Equal(flag.CreatedAt) || !got.Enabled || got.Rollout != rollout ||
		!got.Rules.Evaluate(map[string]string{"plan": "pro"}, false) {
		t.Fatalf("restored flag = %+v, %v", got, err)
	}
	events, replayable := subscribeOnly(t, repo, "e1", 3)
	if !replayable || len(events) != 1 || events[0].Type != domain.ConfigEventFlagCreated || events[0].Version != 4 || events[0].Rollout != rollout {
		t.Fatalf("rollback replay = %+v, replayable = %t", events, replayable)
	}
	changes, err = repo.History(ctx, flag.ID, 0, 50)
	if err != nil || len(changes) != 2 || changes[0].RollbackOf == nil || *changes[0].RollbackOf != 1 {
		t.Fatalf("history after rollback = %+v, %v", changes, err)
	}
}

func TestFlagHistoryInsertFailureAbortsMutation(t *testing.T) {
	ctx := context.Background()
	repo := newFlagRepo(t)
	flag := domain.Flag{ID: "flag", EnvironmentID: "e1", Key: "checkout", Version: 1}
	if _, err := repo.Create(ctx, flag); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.pool.Exec(ctx, `ALTER TABLE flag_history ADD CONSTRAINT reject_operator CHECK (actor <> 'operator')`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := repo.pool.Exec(ctx, `ALTER TABLE flag_history DROP CONSTRAINT reject_operator`); err != nil {
			t.Error(err)
		}
	})
	_, _, live, unsubscribe, err := repo.SubscribeFrom(ctx, "e1", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	if _, err := repo.Rollback(domain.WithOperator(ctx), flag.ID, 1); err == nil {
		t.Fatal("rollback succeeded despite audit insert failure")
	}
	version, flags, err := repo.Snapshot(ctx, "e1")
	if err != nil || version != 1 || len(flags) != 1 || flags[0].Version != 1 {
		t.Fatalf("failed rollback changed snapshot: %d, %+v, %v", version, flags, err)
	}
	if history, err := repo.History(ctx, flag.ID, 0, 50); err != nil || len(history) != 1 {
		t.Fatalf("history after failed rollback: %+v, %v", history, err)
	}
	if replay, ok := subscribeOnly(t, repo, "e1", 1); !ok || len(replay) != 0 {
		t.Fatalf("failed rollback changed replay: %+v, replayable = %t", replay, ok)
	}
	select {
	case event := <-live:
		t.Fatalf("failed rollback published %+v", event)
	default:
	}
}
