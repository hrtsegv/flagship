package postgres

import (
	"context"
	"testing"

	"github.com/hrtsegv/flagship/internal/domain"
	"github.com/hrtsegv/flagship/targeting"
)

func TestTargetingSurvivesRestartAndReplay(t *testing.T) {
	ctx := context.Background()
	repo := newFlagRepo(t)
	rules, err := targeting.NewRules(targeting.Rule{Attribute: "plan", Equals: "pro", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	_, err = repo.Create(ctx, domain.Flag{ID: "f1", EnvironmentID: "e1", Key: "a", Rules: rules})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Update(ctx, "f1", domain.FlagPatch{}); err != nil {
		t.Fatal(err)
	}
	repo = NewFlagRepository(repo.pool)
	version, flags, err := repo.Snapshot(ctx, "e1")
	attrs := map[string]string{"plan": "pro"}
	if err != nil || version != 2 || len(flags) != 1 || !flags[0].Rules.Evaluate(attrs, false) {
		t.Fatalf("targeted snapshot after restart = %d, %+v, %v", version, flags, err)
	}
	empty := targeting.Rules{}
	if _, err := repo.Update(ctx, "f1", domain.FlagPatch{Rules: &empty}); err != nil {
		t.Fatal(err)
	}
	events, ok := subscribeOnly(t, repo, "e1", 0)
	if !ok || len(events) != 3 || !events[0].Rules.Evaluate(attrs, false) ||
		!events[1].Rules.Evaluate(attrs, false) || events[2].Rules.Evaluate(attrs, false) {
		t.Fatalf("targeting replay lost historical rules: %+v", events)
	}
}

func TestRolloutSurvivesRestartAndReplay(t *testing.T) {
	ctx := context.Background()
	repo := newFlagRepo(t)
	half, err := targeting.NewRollout(50)
	if err != nil {
		t.Fatal(err)
	}
	zero, err := targeting.NewRollout(0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(ctx, domain.Flag{ID: "f1", EnvironmentID: "e1", Key: "target", Rollout: half}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Update(ctx, "f1", domain.FlagPatch{Rollout: &zero}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Update(ctx, "f1", domain.FlagPatch{}); err != nil {
		t.Fatal(err)
	}
	repo = NewFlagRepository(repo.pool)
	version, flags, err := repo.Snapshot(ctx, "e1")
	if err != nil || version != 3 || len(flags) != 1 || flags[0].Rollout != zero {
		t.Fatalf("snapshot after restart = %d, %+v, %v", version, flags, err)
	}
	unset := targeting.Rollout{}
	if _, err := repo.Update(ctx, "f1", domain.FlagPatch{Rollout: &unset}); err != nil {
		t.Fatal(err)
	}
	events, ok := subscribeOnly(t, repo, "e1", 0)
	want := []targeting.Rollout{half, zero, zero, unset}
	if !ok || len(events) != len(want) {
		t.Fatalf("rollout replay = %+v, replayable=%t", events, ok)
	}
	for i, event := range events {
		if event.Version != i+1 || event.Rollout != want[i] {
			t.Errorf("event %d = %+v, want rollout %+v", i+1, event, want[i])
		}
	}
}
