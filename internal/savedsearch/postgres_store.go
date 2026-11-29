package savedsearch

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/zoranstankovic/gohunt/internal/db/sqlc"
)

// PostgresStore adapts sqlc.Queries to the savedsearch.Store and sync worker store interfaces.
type PostgresStore struct {
	queries *sqlc.Queries
}

// NewPostgresStore creates a PostgresStore backed by db.
func NewPostgresStore(db sqlc.DBTX) *PostgresStore {
	return &PostgresStore{queries: sqlc.New(db)}
}

func (p *PostgresStore) Create(ctx context.Context, userID string, rec CreateRecord) (SavedSearch, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return SavedSearch{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	row, err := p.queries.CreateSavedSearch(ctx, sqlc.CreateSavedSearchParams{
		UserID:              uid,
		Name:                rec.Name,
		Source:              rec.Source,
		QueryWas:            rec.QueryWas,
		QueryWo:             rec.QueryWo,
		RadiusKm:            nullablePositiveInt4(rec.RadiusKm),
		IncludeTempAgency:   rec.IncludeTempAgency,
		SyncIntervalMinutes: int32(rec.SyncIntervalMinutes),
		Enabled:             rec.Enabled,
		NextSyncAt:          nullableTimestamptz(rec.NextSyncAt),
	})
	if err != nil {
		return SavedSearch{}, fmt.Errorf("create saved search: %w", err)
	}
	return fromSQLC(row), nil
}

func (p *PostgresStore) GetByID(ctx context.Context, userID, id string) (SavedSearch, error) {
	sid, uid, err := parseSearchAndUserIDs(id, userID)
	if err != nil {
		return SavedSearch{}, err
	}

	row, err := p.queries.GetSavedSearchByID(ctx, sqlc.GetSavedSearchByIDParams{
		ID:     sid,
		UserID: uid,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SavedSearch{}, ErrNotFound
		}
		return SavedSearch{}, fmt.Errorf("get saved search: %w", err)
	}
	return fromSQLC(row), nil
}

func (p *PostgresStore) ListByUser(ctx context.Context, userID string) ([]SavedSearch, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return nil, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	rows, err := p.queries.ListSavedSearchesByUser(ctx, uid)
	if err != nil {
		return nil, fmt.Errorf("list saved searches: %w", err)
	}
	return fromSQLCSlice(rows), nil
}

func (p *PostgresStore) Update(ctx context.Context, userID, id string, rec UpdateRecord) (SavedSearch, error) {
	sid, uid, err := parseSearchAndUserIDs(id, userID)
	if err != nil {
		return SavedSearch{}, err
	}

	row, err := p.queries.UpdateSavedSearch(ctx, sqlc.UpdateSavedSearchParams{
		ID:                  sid,
		UserID:              uid,
		Name:                rec.Name,
		QueryWas:            rec.QueryWas,
		QueryWo:             rec.QueryWo,
		RadiusKm:            nullablePositiveInt4(rec.RadiusKm),
		IncludeTempAgency:   rec.IncludeTempAgency,
		SyncIntervalMinutes: int32(rec.SyncIntervalMinutes),
		Enabled:             rec.Enabled,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SavedSearch{}, ErrNotFound
		}
		return SavedSearch{}, fmt.Errorf("update saved search: %w", err)
	}
	return fromSQLC(row), nil
}

func (p *PostgresStore) ToggleEnabled(ctx context.Context, userID, id string) (SavedSearch, error) {
	sid, uid, err := parseSearchAndUserIDs(id, userID)
	if err != nil {
		return SavedSearch{}, err
	}

	row, err := p.queries.ToggleSavedSearchEnabled(ctx, sqlc.ToggleSavedSearchEnabledParams{
		ID:     sid,
		UserID: uid,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SavedSearch{}, ErrNotFound
		}
		return SavedSearch{}, fmt.Errorf("toggle saved search enabled: %w", err)
	}
	return fromSQLC(row), nil
}

func (p *PostgresStore) Delete(ctx context.Context, userID, id string) error {
	sid, uid, err := parseSearchAndUserIDs(id, userID)
	if err != nil {
		return err
	}

	affected, err := p.queries.DeleteSavedSearch(ctx, sqlc.DeleteSavedSearchParams{
		ID:     sid,
		UserID: uid,
	})
	if err != nil {
		return fmt.Errorf("delete saved search: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// ClaimDue atomically claims up to limit enabled Saved Searches due at or before now,
// advancing their next_sync_at to leaseUntil so concurrent pollers skip them.
func (p *PostgresStore) ClaimDue(ctx context.Context, now time.Time, limit int, leaseUntil time.Time) ([]SavedSearch, error) {
	if limit <= 0 {
		return []SavedSearch{}, nil
	}
	rows, err := p.queries.ClaimDueSavedSearches(ctx, sqlc.ClaimDueSavedSearchesParams{
		Now:        pgtype.Timestamptz{Time: now.UTC(), Valid: true},
		BatchLimit: int32(limit),
		LeaseUntil: pgtype.Timestamptz{Time: leaseUntil.UTC(), Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("claim due saved searches: %w", err)
	}
	return fromSQLCSlice(rows), nil
}

// RecordSyncResult persists the post-sync timestamps and error status for a Saved Search.
func (p *PostgresStore) RecordSyncResult(ctx context.Context, userID, id string, rec SyncResultRecord) (SavedSearch, error) {
	sid, uid, err := parseSearchAndUserIDs(id, userID)
	if err != nil {
		return SavedSearch{}, err
	}

	row, err := p.queries.RecordSavedSearchSyncResult(ctx, sqlc.RecordSavedSearchSyncResultParams{
		ID:           sid,
		UserID:       uid,
		LastSyncedAt: nullableTimestamptz(rec.LastSyncedAt),
		NextSyncAt:   pgtype.Timestamptz{Time: rec.NextSyncAt.UTC(), Valid: true},
		LastError:    nullableText(rec.LastError),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SavedSearch{}, ErrNotFound
		}
		return SavedSearch{}, fmt.Errorf("record saved search sync result: %w", err)
	}
	return fromSQLC(row), nil
}

func parseSearchAndUserIDs(id, userID string) (pgtype.UUID, pgtype.UUID, error) {
	sid, err := parseUUID(id)
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, ErrNotFound
	}
	uid, err := parseUUID(userID)
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}
	return sid, uid, nil
}

func parseUUID(raw string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		return pgtype.UUID{}, err
	}
	return id, nil
}

func nullablePositiveInt4(v int) pgtype.Int4 {
	if v <= 0 {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: int32(v), Valid: true}
}

func nullableText(s string) pgtype.Text {
	if s == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: s, Valid: true}
}

func nullableTimestamptz(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: t.UTC(), Valid: true}
}

func fromSQLC(row sqlc.SavedSearch) SavedSearch {
	var lastSynced *time.Time
	if row.LastSyncedAt.Valid {
		t := row.LastSyncedAt.Time.UTC()
		lastSynced = &t
	}
	var nextSync *time.Time
	if row.NextSyncAt.Valid {
		t := row.NextSyncAt.Time.UTC()
		nextSync = &t
	}
	radiusKm := 0
	if row.RadiusKm.Valid {
		radiusKm = int(row.RadiusKm.Int32)
	}
	return SavedSearch{
		ID:                  row.ID.String(),
		UserID:              row.UserID.String(),
		Name:                row.Name,
		Source:              row.Source,
		QueryWas:            row.QueryWas,
		QueryWo:             row.QueryWo,
		RadiusKm:            radiusKm,
		IncludeTempAgency:   row.IncludeTempAgency,
		SyncIntervalMinutes: int(row.SyncIntervalMinutes),
		Enabled:             row.Enabled,
		LastSyncedAt:        lastSynced,
		NextSyncAt:          nextSync,
		LastError:           row.LastError.String,
		CreatedAt:           row.CreatedAt.Time.UTC(),
		UpdatedAt:           row.UpdatedAt.Time.UTC(),
	}
}

func fromSQLCSlice(rows []sqlc.SavedSearch) []SavedSearch {
	out := make([]SavedSearch, 0, len(rows))
	for _, r := range rows {
		out = append(out, fromSQLC(r))
	}
	return out
}
