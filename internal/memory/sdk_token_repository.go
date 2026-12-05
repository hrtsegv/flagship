package memory

import (
	"context"
	"crypto/sha256"
	"sort"
	"sync"

	"github.com/hrtsegv/flagship/internal/domain"
)

// SDKTokenRepository stores credentials for tests without PostgreSQL.
type SDKTokenRepository struct {
	mu       sync.RWMutex
	byDigest map[[sha256.Size]byte]domain.SDKToken
	byID     map[string][sha256.Size]byte
}

func NewSDKTokenRepository() *SDKTokenRepository {
	return &SDKTokenRepository{
		byDigest: make(map[[sha256.Size]byte]domain.SDKToken),
		byID:     make(map[string][sha256.Size]byte),
	}
}

func (r *SDKTokenRepository) CreateSDKToken(_ context.Context, token domain.SDKToken, digest [sha256.Size]byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.byID[token.ID]; exists {
		return domain.ErrDuplicateKey
	}
	if _, exists := r.byDigest[digest]; exists {
		return domain.ErrDuplicateKey
	}
	r.byID[token.ID] = digest
	r.byDigest[digest] = token
	return nil
}

func (r *SDKTokenRepository) LookupSDKToken(_ context.Context, digest [sha256.Size]byte) (domain.SDKToken, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	token, exists := r.byDigest[digest]
	if !exists {
		return domain.SDKToken{}, domain.ErrNotFound
	}
	return token, nil
}

func (r *SDKTokenRepository) ListSDKTokens(_ context.Context, environmentID string) ([]domain.SDKToken, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tokens := make([]domain.SDKToken, 0)
	for _, token := range r.byDigest {
		if token.EnvironmentID == environmentID {
			tokens = append(tokens, token)
		}
	}
	sort.Slice(tokens, func(i, j int) bool {
		if tokens[i].CreatedAt.Equal(tokens[j].CreatedAt) {
			return tokens[i].ID < tokens[j].ID
		}
		return tokens[i].CreatedAt.Before(tokens[j].CreatedAt)
	})
	return tokens, nil
}

func (r *SDKTokenRepository) RevokeSDKToken(_ context.Context, environmentID, tokenID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	digest, exists := r.byID[tokenID]
	if exists && r.byDigest[digest].EnvironmentID == environmentID {
		delete(r.byID, tokenID)
		delete(r.byDigest, digest)
	}
	return nil
}
