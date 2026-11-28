package auth_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zoranstankovic/gohunt/internal/auth"
)

type memoryStore struct {
	usersByEmail map[string]auth.StoredUser
	usersByID    map[string]auth.StoredUser
	sessions     map[string]auth.SessionRecord
	nextID       int
}

func newMemoryStore() *memoryStore {
	return &memoryStore{
		usersByEmail: make(map[string]auth.StoredUser),
		usersByID:    make(map[string]auth.StoredUser),
		sessions:     make(map[string]auth.SessionRecord),
	}
}

func (m *memoryStore) CreateUser(_ context.Context, email, passwordHash string) (auth.StoredUser, error) {
	if _, exists := m.usersByEmail[email]; exists {
		return auth.StoredUser{}, auth.ErrEmailTaken
	}
	m.nextID++
	u := auth.StoredUser{
		User: auth.User{
			ID:        fmt.Sprintf("user-%d", m.nextID),
			Email:     email,
			CreatedAt: time.Now().UTC(),
		},
		PasswordHash: passwordHash,
	}
	m.usersByEmail[email] = u
	m.usersByID[u.ID] = u
	return u, nil
}

func (m *memoryStore) GetUserByEmail(_ context.Context, email string) (auth.StoredUser, error) {
	u, ok := m.usersByEmail[email]
	if !ok {
		return auth.StoredUser{}, auth.ErrUserNotFound
	}
	return u, nil
}

func (m *memoryStore) CreateSession(_ context.Context, userID, tokenHash string, expiresAt time.Time) error {
	u, ok := m.usersByID[userID]
	if !ok {
		return auth.ErrUserNotFound
	}
	m.sessions[tokenHash] = auth.SessionRecord{
		User:      u.User,
		TokenHash: tokenHash,
		ExpiresAt: expiresAt,
	}
	return nil
}

func (m *memoryStore) GetSessionWithUserByTokenHash(_ context.Context, tokenHash string) (auth.SessionRecord, error) {
	rec, ok := m.sessions[tokenHash]
	if !ok || !rec.ExpiresAt.After(time.Now().UTC()) {
		return auth.SessionRecord{}, auth.ErrSessionNotFound
	}
	return rec, nil
}

func (m *memoryStore) DeleteSessionByTokenHash(_ context.Context, tokenHash string) error {
	delete(m.sessions, tokenHash)
	return nil
}

func (m *memoryStore) DeleteExpiredSessions(_ context.Context) (int64, error) {
	var deleted int64
	now := time.Now().UTC()
	for k, rec := range m.sessions {
		if !rec.ExpiresAt.After(now) {
			delete(m.sessions, k)
			deleted++
		}
	}
	return deleted, nil
}

func TestService_RegisterStoresHashedPasswordAndHashedSessionToken(t *testing.T) {
	store := newMemoryStore()
	svc := auth.NewService(store, 24*time.Hour)

	user, sess, err := svc.Register(context.Background(), "  Alice@Example.COM ", "super-secret-pass")
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if user.Email != "alice@example.com" {
		t.Errorf("expected normalized email alice@example.com, got %q", user.Email)
	}
	if sess.Token == "" {
		t.Fatalf("expected non-empty session token")
	}

	storedUser := store.usersByEmail["alice@example.com"]
	if !strings.HasPrefix(storedUser.PasswordHash, "$argon2id$") {
		t.Errorf("expected argon2id password hash in store, got %q", storedUser.PasswordHash)
	}
	if _, rawStored := store.sessions[sess.Token]; rawStored {
		t.Fatalf("raw session token must NOT be stored directly")
	}
	if _, hashedStored := store.sessions[auth.HashToken(sess.Token)]; !hashedStored {
		t.Fatalf("expected SHA-256 hash of session token to be stored")
	}
}

func TestService_RegisterValidationAndDuplicates(t *testing.T) {
	store := newMemoryStore()
	svc := auth.NewService(store, time.Hour)
	ctx := context.Background()

	if _, _, err := svc.Register(ctx, "not-an-email", "valid-password-123"); !errors.Is(err, auth.ErrInvalidEmail) {
		t.Errorf("expected ErrInvalidEmail, got %v", err)
	}
	if _, _, err := svc.Register(ctx, "alice@example.com", "short"); !errors.Is(err, auth.ErrWeakPassword) {
		t.Errorf("expected ErrWeakPassword, got %v", err)
	}
	if _, _, err := svc.Register(ctx, "alice@example.com", "valid-password-123"); err != nil {
		t.Fatalf("initial Register failed: %v", err)
	}
	if _, _, err := svc.Register(ctx, "ALICE@example.com", "another-password-123"); !errors.Is(err, auth.ErrEmailTaken) {
		t.Errorf("expected ErrEmailTaken on duplicate email, got %v", err)
	}
}

func TestService_LoginValidateAndLogoutLifecycle(t *testing.T) {
	store := newMemoryStore()
	svc := auth.NewService(store, time.Hour)
	ctx := context.Background()

	if _, _, err := svc.Register(ctx, "bob@example.com", "my-secure-password"); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	if _, _, err := svc.Login(ctx, "bob@example.com", "wrong-password"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials for wrong password, got %v", err)
	}
	if _, _, err := svc.Login(ctx, "nobody@example.com", "my-secure-password"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials for unknown user, got %v", err)
	}

	user, sess, err := svc.Login(ctx, "BOB@example.com", "my-secure-password")
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}
	if user.Email != "bob@example.com" {
		t.Errorf("expected bob@example.com, got %q", user.Email)
	}

	validated, err := svc.ValidateSession(ctx, sess.Token)
	if err != nil {
		t.Fatalf("ValidateSession failed: %v", err)
	}
	if validated.ID != user.ID || validated.Email != user.Email {
		t.Errorf("unexpected validated user: %+v", validated)
	}

	if err := svc.Logout(ctx, sess.Token); err != nil {
		t.Fatalf("Logout failed: %v", err)
	}
	if _, err := svc.ValidateSession(ctx, sess.Token); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound after logout, got %v", err)
	}
}

func TestService_ValidateSessionRejectsEmptyOrExpiredToken(t *testing.T) {
	store := newMemoryStore()
	svc := auth.NewService(store, time.Hour)
	ctx := context.Background()

	if _, err := svc.ValidateSession(ctx, ""); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Errorf("expected ErrSessionNotFound for empty token, got %v", err)
	}

	_, sess, err := svc.Register(ctx, "carol@example.com", "strong-password-123")
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	// Expire the session in the store
	hash := auth.HashToken(sess.Token)
	rec := store.sessions[hash]
	rec.ExpiresAt = time.Now().UTC().Add(-time.Minute)
	store.sessions[hash] = rec

	if _, err := svc.ValidateSession(ctx, sess.Token); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Errorf("expected ErrSessionNotFound for expired token, got %v", err)
	}
}
