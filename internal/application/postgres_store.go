package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/zoranstankovic/gohunt/internal/db/sqlc"
)

const pgUniqueViolationCode = "23505"

// DB defines the pgx connection pool capabilities required by PostgresStore,
// including starting multi-statement transactions.
type DB interface {
	sqlc.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// PostgresStore adapts sqlc.Queries and pgx transactions to the application.Store interface.
type PostgresStore struct {
	db      DB
	queries *sqlc.Queries
}

// NewPostgresStore creates a PostgresStore backed by db.
func NewPostgresStore(db DB) *PostgresStore {
	return &PostgresStore{
		db:      db,
		queries: sqlc.New(db),
	}
}

func (p *PostgresStore) Create(ctx context.Context, userID string, rec CreateRecord) (Application, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return Application{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}
	cid, err := parseUUID(rec.CompanyID)
	if err != nil {
		return Application{}, fmt.Errorf("parse company id %q: %w", rec.CompanyID, err)
	}
	var jpid pgtype.UUID
	if rec.JobPostingID != "" {
		jpid, err = parseUUID(rec.JobPostingID)
		if err != nil {
			return Application{}, ErrInvalidJobPosting
		}
	}

	tx, err := p.db.Begin(ctx)
	if err != nil {
		return Application{}, fmt.Errorf("begin create application tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	qtx := p.queries.WithTx(tx)

	row, err := qtx.CreateApplication(ctx, sqlc.CreateApplicationParams{
		UserID:       uid,
		CompanyID:    cid,
		JobPostingID: jpid,
		RoleTitle:    rec.RoleTitle,
		Stage:        string(rec.Stage),
		AppliedAt:    nullableTimestamptz(rec.AppliedAt),
		NextStepAt:   nullableTimestamptz(rec.NextStepAt),
		Notes:        rec.Notes,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode {
			return Application{}, ErrDuplicateJobPosting
		}
		return Application{}, fmt.Errorf("create application: %w", err)
	}

	if _, err := qtx.InsertApplicationStatusHistory(ctx, sqlc.InsertApplicationStatusHistoryParams{
		ApplicationID: row.ID,
		FromStage:     pgtype.Text{},
		ToStage:       string(rec.Stage),
		Note:          rec.StatusNote,
	}); err != nil {
		return Application{}, fmt.Errorf("insert initial status history: %w", err)
	}

	if jpid.Valid && rec.PromotePostingTriage {
		if err := qtx.PromoteJobPostingTriageIfNew(ctx, sqlc.PromoteJobPostingTriageIfNewParams{
			ID:     jpid,
			UserID: uid,
		}); err != nil {
			return Application{}, fmt.Errorf("promote job posting triage: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return Application{}, fmt.Errorf("commit create application tx: %w", err)
	}

	return fromSQLCApplication(row, rec.CompanyName), nil
}

func (p *PostgresStore) GetByID(ctx context.Context, userID, id string) (Detail, error) {
	aid, err := parseUUID(id)
	if err != nil {
		return Detail{}, ErrNotFound
	}
	uid, err := parseUUID(userID)
	if err != nil {
		return Detail{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	row, err := p.queries.GetApplicationByID(ctx, sqlc.GetApplicationByIDParams{
		ID:     aid,
		UserID: uid,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Detail{}, ErrNotFound
		}
		return Detail{}, fmt.Errorf("get application: %w", err)
	}

	historyRows, err := p.queries.ListApplicationStatusHistory(ctx, sqlc.ListApplicationStatusHistoryParams{
		ApplicationID: aid,
		UserID:        uid,
	})
	if err != nil {
		return Detail{}, fmt.Errorf("list application status history: %w", err)
	}

	history := make([]StatusHistoryEntry, 0, len(historyRows))
	for _, hr := range historyRows {
		history = append(history, fromSQLCHistory(hr))
	}

	var linked *LinkedJobPosting
	if row.Application.JobPostingID.Valid {
		var pub *time.Time
		if row.JobPostingPublishedAt.Valid {
			t := row.JobPostingPublishedAt.Time.UTC()
			pub = &t
		}
		linked = &LinkedJobPosting{
			ID:          row.Application.JobPostingID.String(),
			Title:       row.JobPostingTitle.String,
			Location:    row.JobPostingLocation.String,
			Description: row.JobPostingDescription.String,
			ExternalURL: row.JobPostingExternalUrl.String,
			Source:      row.JobPostingSource.String,
			PublishedAt: pub,
		}
	}

	return Detail{
		Application: fromSQLCApplication(row.Application, row.CompanyName),
		JobPosting:  linked,
		History:     history,
	}, nil
}

func (p *PostgresStore) GetByJobPostingID(ctx context.Context, userID, jobPostingID string) (Application, error) {
	jpid, err := parseUUID(jobPostingID)
	if err != nil {
		return Application{}, ErrNotFound
	}
	uid, err := parseUUID(userID)
	if err != nil {
		return Application{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	row, err := p.queries.GetApplicationByJobPostingID(ctx, sqlc.GetApplicationByJobPostingIDParams{
		UserID:       uid,
		JobPostingID: jpid,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Application{}, ErrNotFound
		}
		return Application{}, fmt.Errorf("get application by job posting id: %w", err)
	}
	return fromSQLCApplication(row.Application, row.CompanyName), nil
}

func (p *PostgresStore) ListFiltered(ctx context.Context, userID string, filter ListFilter) ([]Application, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return nil, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	var stageArg pgtype.Text
	if filter.Stage != "" {
		stageArg = pgtype.Text{String: string(filter.Stage), Valid: true}
	}
	var queryArg pgtype.Text
	if filter.Query != "" {
		queryArg = pgtype.Text{String: escapeLikePattern(filter.Query), Valid: true}
	}

	rows, err := p.queries.ListApplicationsFiltered(ctx, sqlc.ListApplicationsFilteredParams{
		UserID: uid,
		Stage:  stageArg,
		Query:  queryArg,
	})
	if err != nil {
		return nil, fmt.Errorf("list filtered applications: %w", err)
	}

	out := make([]Application, 0, len(rows))
	for _, r := range rows {
		out = append(out, fromSQLCApplication(r.Application, r.CompanyName))
	}
	return out, nil
}

func (p *PostgresStore) CountByStage(ctx context.Context, userID, query string) (StageCounts, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return StageCounts{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	var queryArg pgtype.Text
	if query != "" {
		queryArg = pgtype.Text{String: escapeLikePattern(query), Valid: true}
	}

	row, err := p.queries.CountApplicationsByStage(ctx, sqlc.CountApplicationsByStageParams{
		UserID: uid,
		Query:  queryArg,
	})
	if err != nil {
		return StageCounts{}, fmt.Errorf("count applications by stage: %w", err)
	}

	return StageCounts{
		Total:        int(row.TotalCount),
		Wishlist:     int(row.WishlistCount),
		Applied:      int(row.AppliedCount),
		Interviewing: int(row.InterviewingCount),
		Offer:        int(row.OfferCount),
		Rejected:     int(row.RejectedCount),
		Withdrawn:    int(row.WithdrawnCount),
		Ghosted:      int(row.GhostedCount),
	}, nil
}

func (p *PostgresStore) ListByCompany(ctx context.Context, userID, companyID string) ([]Application, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return nil, fmt.Errorf("parse user id %q: %w", userID, err)
	}
	cid, err := parseUUID(companyID)
	if err != nil {
		return []Application{}, nil
	}

	rows, err := p.queries.ListApplicationsByCompany(ctx, sqlc.ListApplicationsByCompanyParams{
		UserID:    uid,
		CompanyID: cid,
	})
	if err != nil {
		return nil, fmt.Errorf("list applications by company: %w", err)
	}

	out := make([]Application, 0, len(rows))
	for _, r := range rows {
		out = append(out, fromSQLCApplication(r.Application, r.CompanyName))
	}
	return out, nil
}

func (p *PostgresStore) TransitionStage(ctx context.Context, userID, id string, toStage Stage, note string) (Application, StatusHistoryEntry, error) {
	aid, err := parseUUID(id)
	if err != nil {
		return Application{}, StatusHistoryEntry{}, ErrNotFound
	}
	uid, err := parseUUID(userID)
	if err != nil {
		return Application{}, StatusHistoryEntry{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	tx, err := p.db.Begin(ctx)
	if err != nil {
		return Application{}, StatusHistoryEntry{}, fmt.Errorf("begin transition stage tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	qtx := p.queries.WithTx(tx)

	current, err := qtx.GetApplicationByIDForUpdate(ctx, sqlc.GetApplicationByIDForUpdateParams{
		ID:     aid,
		UserID: uid,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Application{}, StatusHistoryEntry{}, ErrNotFound
		}
		return Application{}, StatusHistoryEntry{}, fmt.Errorf("lock application for stage transition: %w", err)
	}

	if Stage(current.Stage) == toStage {
		existing, getErr := qtx.GetApplicationByID(ctx, sqlc.GetApplicationByIDParams{
			ID:     aid,
			UserID: uid,
		})
		if getErr != nil {
			return Application{}, StatusHistoryEntry{}, fmt.Errorf("load unchanged application: %w", getErr)
		}
		return fromSQLCApplication(existing.Application, existing.CompanyName), StatusHistoryEntry{}, nil
	}

	updated, err := qtx.UpdateApplicationStage(ctx, sqlc.UpdateApplicationStageParams{
		ID:     aid,
		UserID: uid,
		Stage:  string(toStage),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Application{}, StatusHistoryEntry{}, ErrNotFound
		}
		return Application{}, StatusHistoryEntry{}, fmt.Errorf("update application stage: %w", err)
	}

	histRow, err := qtx.InsertApplicationStatusHistory(ctx, sqlc.InsertApplicationStatusHistoryParams{
		ApplicationID: aid,
		FromStage:     pgtype.Text{String: current.Stage, Valid: true},
		ToStage:       string(toStage),
		Note:          note,
	})
	if err != nil {
		return Application{}, StatusHistoryEntry{}, fmt.Errorf("insert status history: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return Application{}, StatusHistoryEntry{}, fmt.Errorf("commit transition stage tx: %w", err)
	}

	return fromSQLCApplication(updated.Application, updated.CompanyName), fromSQLCHistory(histRow), nil
}

func (p *PostgresStore) UpdateDetails(ctx context.Context, userID, id string, input UpdateDetailsInput) (Application, error) {
	aid, err := parseUUID(id)
	if err != nil {
		return Application{}, ErrNotFound
	}
	uid, err := parseUUID(userID)
	if err != nil {
		return Application{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	row, err := p.queries.UpdateApplicationDetails(ctx, sqlc.UpdateApplicationDetailsParams{
		ID:         aid,
		UserID:     uid,
		AppliedAt:  nullableTimestamptz(input.AppliedAt),
		NextStepAt: nullableTimestamptz(input.NextStepAt),
		Notes:      input.Notes,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Application{}, ErrNotFound
		}
		return Application{}, fmt.Errorf("update application details: %w", err)
	}

	return fromSQLCApplication(row.Application, row.CompanyName), nil
}

func parseUUID(raw string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		return pgtype.UUID{}, err
	}
	return id, nil
}

func nullableTimestamptz(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: t.UTC(), Valid: true}
}

func escapeLikePattern(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func fromSQLCApplication(row sqlc.Application, companyName string) Application {
	var jobPostingID string
	if row.JobPostingID.Valid {
		jobPostingID = row.JobPostingID.String()
	}
	var appliedAt *time.Time
	if row.AppliedAt.Valid {
		t := row.AppliedAt.Time.UTC()
		appliedAt = &t
	}
	var nextStepAt *time.Time
	if row.NextStepAt.Valid {
		t := row.NextStepAt.Time.UTC()
		nextStepAt = &t
	}
	return Application{
		ID:           row.ID.String(),
		UserID:       row.UserID.String(),
		CompanyID:    row.CompanyID.String(),
		CompanyName:  companyName,
		JobPostingID: jobPostingID,
		RoleTitle:    row.RoleTitle,
		Stage:        Stage(row.Stage),
		AppliedAt:    appliedAt,
		NextStepAt:   nextStepAt,
		Notes:        row.Notes,
		CreatedAt:    row.CreatedAt.Time.UTC(),
		UpdatedAt:    row.UpdatedAt.Time.UTC(),
	}
}

func fromSQLCHistory(row sqlc.ApplicationStatusHistory) StatusHistoryEntry {
	var fromStage Stage
	if row.FromStage.Valid {
		fromStage = Stage(row.FromStage.String)
	}
	return StatusHistoryEntry{
		ID:            row.ID.String(),
		ApplicationID: row.ApplicationID.String(),
		FromStage:     fromStage,
		ToStage:       Stage(row.ToStage),
		Note:          row.Note,
		ChangedAt:     row.ChangedAt.Time.UTC(),
	}
}
