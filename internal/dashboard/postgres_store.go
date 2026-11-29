package dashboard

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/zoranstankovic/gohunt/internal/application"
	"github.com/zoranstankovic/gohunt/internal/db/sqlc"
)

// PostgresStore adapts sqlc.Queries to the dashboard.Store interface.
type PostgresStore struct {
	queries *sqlc.Queries
}

// NewPostgresStore constructs a PostgresStore backed by db.
func NewPostgresStore(db sqlc.DBTX) *PostgresStore {
	return &PostgresStore{
		queries: sqlc.New(db),
	}
}

func (p *PostgresStore) CountApplicationsByStage(ctx context.Context, userID string) ([]StageCountRow, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return nil, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	rows, err := p.queries.CountDashboardApplicationsByStage(ctx, uid)
	if err != nil {
		return nil, fmt.Errorf("count dashboard applications by stage: %w", err)
	}

	out := make([]StageCountRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, StageCountRow{
			Stage: application.Stage(r.Stage),
			Count: int(r.Count),
		})
	}
	return out, nil
}

func (p *PostgresStore) CountNewJobPostings(ctx context.Context, userID string) (int, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return 0, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	count, err := p.queries.CountDashboardNewJobPostings(ctx, uid)
	if err != nil {
		return 0, fmt.Errorf("count dashboard new job postings: %w", err)
	}
	return int(count), nil
}

func (p *PostgresStore) ListUpcomingFollowUps(ctx context.Context, userID string, from time.Time, limit int) ([]FollowUpItem, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return nil, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	rows, err := p.queries.ListDashboardUpcomingFollowUps(ctx, sqlc.ListDashboardUpcomingFollowUpsParams{
		UserID:   uid,
		FromTime: pgtype.Timestamptz{Time: from.UTC(), Valid: true},
		RowLimit: int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list dashboard upcoming follow-ups: %w", err)
	}

	out := make([]FollowUpItem, 0, len(rows))
	for _, r := range rows {
		out = append(out, FollowUpItem{
			ApplicationID: r.ID.String(),
			CompanyName:   r.CompanyName,
			RoleTitle:     r.RoleTitle,
			Stage:         application.Stage(r.Stage),
			NextStepAt:    r.NextStepAt.Time.UTC(),
		})
	}
	return out, nil
}

func (p *PostgresStore) ListRecentStatusHistory(ctx context.Context, userID string, limit int) ([]RecentStatusHistoryItem, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return nil, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	rows, err := p.queries.ListDashboardRecentStatusHistory(ctx, sqlc.ListDashboardRecentStatusHistoryParams{
		UserID:   uid,
		RowLimit: int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list dashboard recent status history: %w", err)
	}

	out := make([]RecentStatusHistoryItem, 0, len(rows))
	for _, r := range rows {
		var fromStage application.Stage
		if r.FromStage.Valid {
			fromStage = application.Stage(r.FromStage.String)
		}
		out = append(out, RecentStatusHistoryItem{
			ID:            r.ID.String(),
			ApplicationID: r.ApplicationID.String(),
			CompanyName:   r.CompanyName,
			RoleTitle:     r.RoleTitle,
			FromStage:     fromStage,
			ToStage:       application.Stage(r.ToStage),
			Note:          r.Note,
			ChangedAt:     r.ChangedAt.Time.UTC(),
		})
	}
	return out, nil
}

func parseUUID(raw string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		return pgtype.UUID{}, err
	}
	return id, nil
}
