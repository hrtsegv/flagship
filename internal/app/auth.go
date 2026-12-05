package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/hrtsegv/flagship/internal/domain"
	"github.com/hrtsegv/flagship/internal/idgen"
)

var (
	ErrUnauthenticated = errors.New("authentication required")
	ErrForbidden       = errors.New("credential does not grant access")
)

const (
	sdkTokenPrefix = "fs_"
	authTimeout    = 2 * time.Second
)

type tokenRef struct {
	environmentID string
	id            string
}

type streamLease struct {
	cancel context.CancelFunc
}

// AuthService checks the operator credential and manages scoped SDK tokens.
type AuthService struct {
	adminDigest  [sha256.Size]byte
	tokens       SDKTokenRepository
	environments EnvironmentRepository

	// Serialize SDK stream authorization and registration with revocation.
	mu      sync.Mutex
	streams map[tokenRef]map[*streamLease]struct{}
}

func NewAuthService(adminToken string, tokens SDKTokenRepository, environments EnvironmentRepository) (*AuthService, error) {
	if err := ValidateAdminToken(adminToken); err != nil {
		return nil, err
	}
	return &AuthService{
		adminDigest:  sha256.Sum256([]byte(adminToken)),
		tokens:       tokens,
		environments: environments,
		streams:      make(map[tokenRef]map[*streamLease]struct{}),
	}, nil
}

func ValidateAdminToken(token string) error {
	if !isHexSecret(token) {
		return errors.New("FLAGSHIP_ADMIN_TOKEN must be 64 hexadecimal characters from a random 32-byte secret")
	}
	return nil
}

func isHexSecret(secret string) bool {
	if len(secret) != 64 {
		return false
	}
	_, err := hex.DecodeString(secret)
	return err == nil
}

func (s *AuthService) isAdmin(token string) bool {
	if len(token) != 64 {
		return false
	}
	digest := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(digest[:], s.adminDigest[:]) == 1
}

// Authorize grants admin access to any API operation. An empty environmentID
// requires admin access. Otherwise an SDK token must match that environment.
func (s *AuthService) Authorize(ctx context.Context, token, environmentID string) error {
	if s.isAdmin(token) {
		return nil
	}
	_, err := s.authorizeSDK(ctx, token, environmentID)
	return err
}

func (s *AuthService) authorizeSDK(ctx context.Context, token, environmentID string) (domain.SDKToken, error) {
	secret, ok := strings.CutPrefix(token, sdkTokenPrefix)
	if !ok || !isHexSecret(secret) {
		return domain.SDKToken{}, ErrUnauthenticated
	}
	ctx, cancel := context.WithTimeout(ctx, authTimeout)
	defer cancel()
	credential, err := s.tokens.LookupSDKToken(ctx, sha256.Sum256([]byte(token)))
	if errors.Is(err, domain.ErrNotFound) {
		return domain.SDKToken{}, ErrUnauthenticated
	}
	if err != nil {
		return domain.SDKToken{}, err
	}
	if environmentID == "" || credential.EnvironmentID != environmentID {
		return domain.SDKToken{}, ErrForbidden
	}
	return credential, nil
}

// AuthorizeStream returns a stream context that is canceled on revocation.
// The caller releases the registration when the stream handler returns.
func (s *AuthService) AuthorizeStream(ctx context.Context, token, environmentID string) (context.Context, func(), error) {
	if s.isAdmin(token) {
		return ctx, func() {}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	credential, err := s.authorizeSDK(ctx, token, environmentID)
	if err != nil {
		return nil, nil, err
	}
	ref := tokenRef{environmentID: credential.EnvironmentID, id: credential.ID}
	streamCtx, cancel := context.WithCancel(ctx)
	lease := &streamLease{cancel: cancel}
	if s.streams[ref] == nil {
		s.streams[ref] = make(map[*streamLease]struct{})
	}
	s.streams[ref][lease] = struct{}{}
	return streamCtx, func() {
		cancel()
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.streams[ref], lease)
		if len(s.streams[ref]) == 0 {
			delete(s.streams, ref)
		}
	}, nil
}

func (s *AuthService) CreateSDKToken(ctx context.Context, environmentID, name string) (domain.SDKToken, string, error) {
	name = strings.TrimSpace(name)
	if len(name) == 0 || len(name) > 100 {
		return domain.SDKToken{}, "", fmt.Errorf("%w: token name must be 1 to 100 bytes", domain.ErrValidation)
	}
	if _, err := s.environments.GetByID(ctx, environmentID); err != nil {
		return domain.SDKToken{}, "", err
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return domain.SDKToken{}, "", err
	}
	raw := sdkTokenPrefix + hex.EncodeToString(secret[:])
	token := domain.SDKToken{ID: idgen.New(), EnvironmentID: environmentID, Name: name, CreatedAt: time.Now().UTC()}
	if err := s.tokens.CreateSDKToken(ctx, token, sha256.Sum256([]byte(raw))); err != nil {
		return domain.SDKToken{}, "", err
	}
	return token, raw, nil
}

func (s *AuthService) ListSDKTokens(ctx context.Context, environmentID string) ([]domain.SDKToken, error) {
	if _, err := s.environments.GetByID(ctx, environmentID); err != nil {
		return nil, err
	}
	return s.tokens.ListSDKTokens(ctx, environmentID)
}

func (s *AuthService) RevokeSDKToken(ctx context.Context, environmentID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, authTimeout)
	defer cancel()
	err := s.tokens.RevokeSDKToken(ctx, environmentID, id)
	ref := tokenRef{environmentID: environmentID, id: id}
	// A failed database call can have an ambiguous commit result. Close
	// affected streams so they must authenticate again before reading more.
	for lease := range s.streams[ref] {
		lease.cancel()
	}
	delete(s.streams, ref)
	return err
}
