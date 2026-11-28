package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/zoranstankovic/gohunt/internal/db/sqlc"
)

const pgUniqueViolationCode = "23505"

// PostgresStore adapts sqlc.Queries to the auth.Store interface.
type PostgresStore struct {
	queries *sqlc.Queries
}

// NewPostgresStore creates a PostgresStore backed by db.
func NewPostgresStore(db sqlc.DBTX) *PostgresStore {
	return &PostgresStore{queries: sqlc.New(db)}
}

func (p *PostgresStore) CreateUser(ctx context.Context, email, passwordHash string) (StoredUser, error) {
	row, err := p.queries.CreateUser(ctx, sqlc.CreateUserParams{
		Email:        email,
		PasswordHash: passwordHash,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode {
			return StoredUser{}, ErrEmailTaken
		}
		return StoredUser{}, fmt.Errorf("create user: %w", err)
	}
	return StoredUser{
		User: User{
			ID:        row.ID.String(),
			Email:     row.Email,
			CreatedAt: row.CreatedAt.Time,
		},
		PasswordHash: row.PasswordHash,
	}, nil
}

func (p *PostgresStore) GetUserByEmail(ctx context.Context, email string) (StoredUser, error) {
	row, err := p.queries.GetUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return StoredUser{}, ErrUserNotFound
		}
		return StoredUser{}, fmt.Errorf("get user by email: %w", err)
	}
	return StoredUser{
		User: User{
			ID:        row.ID.String(),
			Email:     row.Email,
			CreatedAt: row.CreatedAt.Time,
		},
		PasswordHash: row.PasswordHash,
	}, nil
}

func (p *PostgresStore) CreateSession(ctx context.Context, userID, tokenHash string, expiresAt time.Time) error {
	var uid pgtype.UUID
	if err := uid.Scan(userID); err != nil {
		return fmt.Errorf("parse user id %q: %w", userID, err)
	}
	_, err := p.queries.CreateSession(ctx, sqlc.CreateSessionParams{
		UserID:    uid,
		TokenHash: tokenHash,
		ExpiresAt: pgtype.Timestamptz{Time: expiresAt, Valid: true},
	})
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

func (p *PostgresStore) GetSessionWithUserByTokenHash(ctx context.Context, tokenHash string) (SessionRecord, error) {
	row, err := p.queries.GetSessionWithUserByTokenHash(ctx, tokenHash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SessionRecord{}, ErrSessionNotFound
		}
		return SessionRecord{}, fmt.Errorf("get session by token hash: %w", err)
	}
	return SessionRecord{
		User: User{
			ID:        row.UserID.String(),
			Email:     row.UserEmail,
			CreatedAt: row.UserCreatedAt.Time,
		},
		TokenHash: row.TokenHash,
		ExpiresAt: row.ExpiresAt.Time,
	}, nil
}

func (p *PostgresStore) DeleteSessionByTokenHash(ctx context.Context, tokenHash string) error {
	if err := p.queries.DeleteSessionByTokenHash(ctx, tokenHash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

func (p *PostgresStore) DeleteExpiredSessions(ctx context.Context) (int64, error) {
	n, err := p.queries.DeleteExpiredSessions(ctx)
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	return n, nil
}
