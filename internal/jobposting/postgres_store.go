package jobposting

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/zoranstankovic/gohunt/internal/db/sqlc"
)

// PostgresStore adapts sqlc.Queries to the jobposting.Store interface.
type PostgresStore struct {
	queries *sqlc.Queries
}

// NewPostgresStore creates a PostgresStore backed by db.
func NewPostgresStore(db sqlc.DBTX) *PostgresStore {
	return &PostgresStore{queries: sqlc.New(db)}
}

func (p *PostgresStore) Import(ctx context.Context, userID string, rec ImportRecord) (JobPosting, bool, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return JobPosting{}, false, fmt.Errorf("parse user id %q: %w", userID, err)
	}
	cid, err := parseUUID(rec.CompanyID)
	if err != nil {
		return JobPosting{}, false, fmt.Errorf("parse company id %q: %w", rec.CompanyID, err)
	}

	row, err := p.queries.ImportJobPosting(ctx, sqlc.ImportJobPostingParams{
		UserID:      uid,
		CompanyID:   cid,
		Source:      rec.Source,
		ExternalID:  nullableText(rec.ExternalID),
		Title:       rec.Title,
		Location:    nullableText(rec.Location),
		Description: rec.Description,
		ExternalUrl: nullableText(rec.ExternalURL),
		PublishedAt: nullableTimestamptz(rec.PublishedAt),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			existing, getErr := p.GetByExternalID(ctx, userID, rec.Source, rec.ExternalID)
			if getErr != nil {
				return JobPosting{}, false, getErr
			}
			return existing, false, nil
		}
		return JobPosting{}, false, fmt.Errorf("import job posting: %w", err)
	}

	return fromSQLCModel(row, rec.CompanyName), true, nil
}

func (p *PostgresStore) CreateManual(ctx context.Context, userID string, rec ManualRecord) (JobPosting, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return JobPosting{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}
	cid, err := parseUUID(rec.CompanyID)
	if err != nil {
		return JobPosting{}, fmt.Errorf("parse company id %q: %w", rec.CompanyID, err)
	}

	row, err := p.queries.CreateManualJobPosting(ctx, sqlc.CreateManualJobPostingParams{
		UserID:      uid,
		CompanyID:   cid,
		Title:       rec.Title,
		Location:    nullableText(rec.Location),
		Description: rec.Description,
		ExternalUrl: nullableText(rec.ExternalURL),
		PublishedAt: nullableTimestamptz(rec.PublishedAt),
	})
	if err != nil {
		return JobPosting{}, fmt.Errorf("create manual job posting: %w", err)
	}
	return fromSQLCModel(row, rec.CompanyName), nil
}

func (p *PostgresStore) GetByID(ctx context.Context, userID, id string) (JobPosting, error) {
	pid, err := parseUUID(id)
	if err != nil {
		return JobPosting{}, ErrNotFound
	}
	uid, err := parseUUID(userID)
	if err != nil {
		return JobPosting{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	row, err := p.queries.GetJobPostingByID(ctx, sqlc.GetJobPostingByIDParams{
		ID:     pid,
		UserID: uid,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return JobPosting{}, ErrNotFound
		}
		return JobPosting{}, fmt.Errorf("get job posting: %w", err)
	}
	return fromSQLCModel(row.JobPosting, row.CompanyName), nil
}

func (p *PostgresStore) GetByExternalID(ctx context.Context, userID, source, externalID string) (JobPosting, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return JobPosting{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	row, err := p.queries.GetJobPostingByExternalID(ctx, sqlc.GetJobPostingByExternalIDParams{
		UserID:     uid,
		Source:     source,
		ExternalID: nullableText(externalID),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return JobPosting{}, ErrNotFound
		}
		return JobPosting{}, fmt.Errorf("get job posting by external id: %w", err)
	}
	return fromSQLCModel(row.JobPosting, row.CompanyName), nil
}

func (p *PostgresStore) ListByUser(ctx context.Context, userID string) ([]JobPosting, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return nil, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	rows, err := p.queries.ListJobPostingsByUser(ctx, uid)
	if err != nil {
		return nil, fmt.Errorf("list job postings by user: %w", err)
	}
	out := make([]JobPosting, 0, len(rows))
	for _, row := range rows {
		out = append(out, fromSQLCModel(row.JobPosting, row.CompanyName))
	}
	return out, nil
}

func (p *PostgresStore) ListByCompany(ctx context.Context, userID, companyID string) ([]JobPosting, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return nil, fmt.Errorf("parse user id %q: %w", userID, err)
	}
	cid, err := parseUUID(companyID)
	if err != nil {
		return []JobPosting{}, nil
	}

	rows, err := p.queries.ListJobPostingsByCompany(ctx, sqlc.ListJobPostingsByCompanyParams{
		UserID:    uid,
		CompanyID: cid,
	})
	if err != nil {
		return nil, fmt.Errorf("list job postings by company: %w", err)
	}
	out := make([]JobPosting, 0, len(rows))
	for _, row := range rows {
		out = append(out, fromSQLCModel(row.JobPosting, row.CompanyName))
	}
	return out, nil
}

func (p *PostgresStore) ListFiltered(ctx context.Context, userID string, filter ListFilter) ([]JobPosting, error) {
	uid, cid, query, invalidCompany, err := parseFilterArgs(userID, filter.CompanyID, filter.Query)
	if err != nil {
		return nil, err
	}
	if invalidCompany {
		return []JobPosting{}, nil
	}

	offset := int32((filter.Page - 1) * filter.PageSize)
	if offset < 0 {
		offset = 0
	}

	rows, err := p.queries.ListJobPostingsFiltered(ctx, sqlc.ListJobPostingsFilteredParams{
		UserID:       uid,
		TriageStatus: string(filter.Status),
		CompanyID:    cid,
		Query:        query,
		PageOffset:   offset,
		PageLimit:    int32(filter.PageSize),
	})
	if err != nil {
		return nil, fmt.Errorf("list filtered job postings: %w", err)
	}
	out := make([]JobPosting, 0, len(rows))
	for _, row := range rows {
		out = append(out, fromSQLCModel(row.JobPosting, row.CompanyName))
	}
	return out, nil
}

func (p *PostgresStore) CountByTriageStatus(ctx context.Context, userID, companyID, query string) (TriageCounts, error) {
	uid, cid, q, invalidCompany, err := parseFilterArgs(userID, companyID, query)
	if err != nil {
		return TriageCounts{}, err
	}
	if invalidCompany {
		return TriageCounts{}, nil
	}

	row, err := p.queries.CountJobPostingsByTriageStatus(ctx, sqlc.CountJobPostingsByTriageStatusParams{
		UserID:    uid,
		CompanyID: cid,
		Query:     q,
	})
	if err != nil {
		return TriageCounts{}, fmt.Errorf("count job postings by triage status: %w", err)
	}
	return TriageCounts{
		New:       int(row.NewCount),
		Saved:     int(row.SavedCount),
		Dismissed: int(row.DismissedCount),
	}, nil
}

func parseFilterArgs(userID, companyID, query string) (pgtype.UUID, pgtype.UUID, pgtype.Text, bool, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, pgtype.Text{}, false, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	var cid pgtype.UUID
	if companyID != "" {
		parsed, err := parseUUID(companyID)
		if err != nil {
			return uid, pgtype.UUID{}, pgtype.Text{}, true, nil
		}
		cid = parsed
	}

	var q pgtype.Text
	if query != "" {
		q = pgtype.Text{String: escapeLikePattern(query), Valid: true}
	}
	return uid, cid, q, false, nil
}

func (p *PostgresStore) ListImportedExternalIDs(ctx context.Context, userID, source string, externalIDs []string) (map[string]string, error) {
	if len(externalIDs) == 0 {
		return map[string]string{}, nil
	}
	uid, err := parseUUID(userID)
	if err != nil {
		return nil, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	rows, err := p.queries.ListImportedExternalIDs(ctx, sqlc.ListImportedExternalIDsParams{
		UserID:      uid,
		Source:      source,
		ExternalIds: externalIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("list imported external ids: %w", err)
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		if r.ExternalID.Valid {
			out[r.ExternalID.String] = r.ID.String()
		}
	}
	return out, nil
}

func (p *PostgresStore) UpdateTriageStatus(ctx context.Context, userID, id string, status TriageStatus) (JobPosting, error) {
	pid, err := parseUUID(id)
	if err != nil {
		return JobPosting{}, ErrNotFound
	}
	uid, err := parseUUID(userID)
	if err != nil {
		return JobPosting{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}

	row, err := p.queries.UpdateJobPostingTriageStatus(ctx, sqlc.UpdateJobPostingTriageStatusParams{
		ID:           pid,
		UserID:       uid,
		TriageStatus: string(status),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return JobPosting{}, ErrNotFound
		}
		return JobPosting{}, fmt.Errorf("update job posting triage status: %w", err)
	}
	return fromSQLCModel(row.JobPosting, row.CompanyName), nil
}

func parseUUID(raw string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		return pgtype.UUID{}, err
	}
	return id, nil
}

func nullableText(s string) pgtype.Text {
	if s == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: s, Valid: true}
}

func escapeLikePattern(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func nullableTimestamptz(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: t.UTC(), Valid: true}
}

func fromSQLCModel(row sqlc.JobPosting, companyName string) JobPosting {
	var pub *time.Time
	if row.PublishedAt.Valid {
		t := row.PublishedAt.Time.UTC()
		pub = &t
	}
	return JobPosting{
		ID:           row.ID.String(),
		UserID:       row.UserID.String(),
		CompanyID:    row.CompanyID.String(),
		CompanyName:  companyName,
		Source:       row.Source,
		ExternalID:   row.ExternalID.String,
		Title:        row.Title,
		Location:     row.Location.String,
		Description:  row.Description,
		ExternalURL:  row.ExternalUrl.String,
		TriageStatus: TriageStatus(row.TriageStatus),
		PublishedAt:  pub,
		ImportedAt:   row.ImportedAt.Time.UTC(),
		CreatedAt:    row.CreatedAt.Time.UTC(),
		UpdatedAt:    row.UpdatedAt.Time.UTC(),
	}
}
