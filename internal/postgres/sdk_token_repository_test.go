package postgres

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"

	"github.com/hrtsegv/flagship/internal/app"
)

func TestSDKCredentialsSurviveServiceRestartAndRevocation(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	seedEnvironment(t, pool, "e1")
	envs := NewEnvironmentRepository(pool)
	newAuth := func(admin string) *app.AuthService {
		t.Helper()
		auth, err := app.NewAuthService(admin, NewSDKTokenRepository(pool), envs)
		if err != nil {
			t.Fatal(err)
		}
		return auth
	}
	oldAdmin, newAdmin := strings.Repeat("a", 64), strings.Repeat("b", 64)
	token, secret, err := newAuth(oldAdmin).CreateSDKToken(ctx, "e1", "checkout")
	if err != nil {
		t.Fatal(err)
	}
	var digest []byte
	if err := pool.QueryRow(ctx, "SELECT digest FROM sdk_tokens WHERE id = $1", token.ID).Scan(&digest); err != nil {
		t.Fatal(err)
	}
	wantDigest := sha256.Sum256([]byte(secret))
	if string(digest) != string(wantDigest[:]) {
		t.Fatal("database credential must contain only a digest of the supplied secret")
	}

	restarted := newAuth(newAdmin)
	if err := restarted.Authorize(ctx, oldAdmin, ""); !errors.Is(err, app.ErrUnauthenticated) {
		t.Fatalf("old admin authorization = %v, want unauthenticated", err)
	}
	if err := restarted.Authorize(ctx, newAdmin, ""); err != nil {
		t.Fatal(err)
	}
	if err := restarted.Authorize(ctx, secret, "e1"); err != nil {
		t.Fatal(err)
	}
	tokens, err := restarted.ListSDKTokens(ctx, "e1")
	if err != nil || len(tokens) != 1 || tokens[0].ID != token.ID {
		t.Fatalf("stored SDK metadata not restored: %v", err)
	}
	if err := restarted.RevokeSDKToken(ctx, "e1", token.ID); err != nil {
		t.Fatal(err)
	}
	if err := newAuth(newAdmin).Authorize(ctx, secret, "e1"); !errors.Is(err, app.ErrUnauthenticated) {
		t.Fatalf("revoked token authorization across restart = %v, want unauthenticated", err)
	}
}
