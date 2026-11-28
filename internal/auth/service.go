package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
)

const (
	defaultSessionTTL = 7 * 24 * time.Hour
	minPasswordLength = 8
	sessionTokenBytes = 32
)

var (
	ErrInvalidEmail       = errors.New("invalid email address")
	ErrWeakPassword       = errors.New("password must be at least 8 characters")
	ErrEmailTaken         = errors.New("email is already registered")
	ErrUserNotFound       = errors.New("user not found")
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrSessionNotFound    = errors.New("session not found or expired")
)

// User represents an authenticated GoHunt User.
type User struct {
	ID        string
	Email     string
	CreatedAt time.Time
}

// StoredUser includes the persisted Argon2id password hash for credential verification.
type StoredUser struct {
	User
	PasswordHash string
}

// Session represents a newly issued user session with its raw cookie token.
type Session struct {
	Token     string
	ExpiresAt time.Time
}

// SessionRecord represents a persisted session joined with its owning User.
type SessionRecord struct {
	User      User
	TokenHash string
	ExpiresAt time.Time
}

// Store defines the persistence operations required by the authentication Service.
type Store interface {
	CreateUser(ctx context.Context, email, passwordHash string) (StoredUser, error)
	GetUserByEmail(ctx context.Context, email string) (StoredUser, error)
	CreateSession(ctx context.Context, userID, tokenHash string, expiresAt time.Time) error
	GetSessionWithUserByTokenHash(ctx context.Context, tokenHash string) (SessionRecord, error)
	DeleteSessionByTokenHash(ctx context.Context, tokenHash string) error
	DeleteExpiredSessions(ctx context.Context) (int64, error)
}

// Service implements User registration, login, logout, and session validation.
type Service struct {
	store      Store
	sessionTTL time.Duration
	now        func() time.Time
}

// NewService constructs an auth Service backed by store.
func NewService(store Store, sessionTTL time.Duration) *Service {
	if sessionTTL <= 0 {
		sessionTTL = defaultSessionTTL
	}
	return &Service{
		store:      store,
		sessionTTL: sessionTTL,
		now:        func() time.Time { return time.Now().UTC() },
	}
}

// Register creates a new User with an Argon2id password hash and starts a session.
func (s *Service) Register(ctx context.Context, email, password string) (User, Session, error) {
	normalizedEmail, err := normalizeAndValidateEmail(email)
	if err != nil {
		return User{}, Session{}, err
	}
	if len(password) < minPasswordLength {
		return User{}, Session{}, ErrWeakPassword
	}

	passwordHash, err := HashPassword(password)
	if err != nil {
		return User{}, Session{}, fmt.Errorf("hash password: %w", err)
	}

	stored, err := s.store.CreateUser(ctx, normalizedEmail, passwordHash)
	if err != nil {
		return User{}, Session{}, err
	}

	sess, err := s.createSession(ctx, stored.ID)
	if err != nil {
		return User{}, Session{}, err
	}

	return stored.User, sess, nil
}

// Login verifies email and password and issues a new session.
func (s *Service) Login(ctx context.Context, email, password string) (User, Session, error) {
	normalizedEmail, err := normalizeAndValidateEmail(email)
	if err != nil {
		return User{}, Session{}, ErrInvalidCredentials
	}

	stored, err := s.store.GetUserByEmail(ctx, normalizedEmail)
	if err != nil {
		if errors.Is(err, ErrUserNotFound) {
			return User{}, Session{}, ErrInvalidCredentials
		}
		return User{}, Session{}, err
	}

	ok, err := VerifyPassword(password, stored.PasswordHash)
	if err != nil || !ok {
		return User{}, Session{}, ErrInvalidCredentials
	}

	sess, err := s.createSession(ctx, stored.ID)
	if err != nil {
		return User{}, Session{}, err
	}

	return stored.User, sess, nil
}

// Logout revokes the session associated with rawToken.
func (s *Service) Logout(ctx context.Context, rawToken string) error {
	if strings.TrimSpace(rawToken) == "" {
		return nil
	}
	return s.store.DeleteSessionByTokenHash(ctx, HashToken(rawToken))
}

// ValidateSession resolves rawToken to its owning User if the session exists and is not expired.
func (s *Service) ValidateSession(ctx context.Context, rawToken string) (User, error) {
	if strings.TrimSpace(rawToken) == "" {
		return User{}, ErrSessionNotFound
	}

	rec, err := s.store.GetSessionWithUserByTokenHash(ctx, HashToken(rawToken))
	if err != nil {
		return User{}, err
	}
	if !rec.ExpiresAt.After(s.now()) {
		return User{}, ErrSessionNotFound
	}
	return rec.User, nil
}

// CleanupExpiredSessions deletes expired sessions from the store.
func (s *Service) CleanupExpiredSessions(ctx context.Context) (int64, error) {
	return s.store.DeleteExpiredSessions(ctx)
}

// HashToken returns the hex-encoded SHA-256 hash of a raw session token.
func HashToken(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}

func (s *Service) createSession(ctx context.Context, userID string) (Session, error) {
	rawToken, err := generateSessionToken()
	if err != nil {
		return Session{}, fmt.Errorf("generate session token: %w", err)
	}
	expiresAt := s.now().Add(s.sessionTTL)
	if err := s.store.CreateSession(ctx, userID, HashToken(rawToken), expiresAt); err != nil {
		return Session{}, fmt.Errorf("create session: %w", err)
	}
	return Session{
		Token:     rawToken,
		ExpiresAt: expiresAt,
	}, nil
}

func generateSessionToken() (string, error) {
	buf := make([]byte, sessionTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func normalizeAndValidateEmail(raw string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	if normalized == "" || strings.ContainsAny(normalized, " \t\r\n") {
		return "", ErrInvalidEmail
	}
	parsed, err := mail.ParseAddress(normalized)
	if err != nil || parsed.Address != normalized || !strings.Contains(normalized, "@") {
		return "", ErrInvalidEmail
	}
	parts := strings.Split(normalized, "@")
	if len(parts) != 2 || parts[0] == "" || !strings.Contains(parts[1], ".") {
		return "", ErrInvalidEmail
	}
	return normalized, nil
}
