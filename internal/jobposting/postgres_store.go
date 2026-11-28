package jobposting

import (
	"context"
	"errors"
	"fmt"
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
	return fromJoinedFields(
		row.ID, row.UserID, row.CompanyID, row.CompanyName,
		row.Source, row.ExternalID, row.Title, row.Location,
		row.Description, row.ExternalUrl, row.TriageStatus,
		row.PublishedAt, row.ImportedAt, row.CreatedAt, row.UpdatedAt,
	), nil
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
	return fromJoinedFields(
		row.ID, row.UserID, row.CompanyID, row.CompanyName,
		row.Source, row.ExternalID, row.Title, row.Location,
		row.Description, row.ExternalUrl, row.TriageStatus,
		row.PublishedAt, row.ImportedAt, row.CreatedAt, row.UpdatedAt,
	), nil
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
		out = append(out, fromJoinedFields(
			row.ID, row.UserID, row.CompanyID, row.CompanyName,
			row.Source, row.ExternalID, row.Title, row.Location,
			row.Description, row.ExternalUrl, row.TriageStatus,
			row.PublishedAt, row.ImportedAt, row.CreatedAt, row.UpdatedAt,
		))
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
		out = append(out, fromJoinedFields(
			row.ID, row.UserID, row.CompanyID, row.CompanyName,
			row.Source, row.ExternalID, row.Title, row.Location,
			row.Description, row.ExternalUrl, row.TriageStatus,
			row.PublishedAt, row.ImportedAt, row.CreatedAt, row.UpdatedAt,
		))
	}
	return out, nil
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

func nullableTimestamptz(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: t.UTC(), Valid: true}
}

func fromSQLCModel(row sqlc.JobPosting, companyName string) JobPosting {
	return fromJoinedFields(
		row.ID, row.UserID, row.CompanyID, companyName,
		row.Source, row.ExternalID, row.Title, row.Location,
		row.Description, row.ExternalUrl, row.TriageStatus,
		row.PublishedAt, row.ImportedAt, row.CreatedAt, row.UpdatedAt,
	)
}

func fromJoinedFields(
	id, userID, companyID pgtype.UUID,
	companyName, source string,
	externalID pgtype.Text,
	title string,
	location pgtype.Text,
	description string,
	externalURL pgtype.Text,
	triageStatus string,
	publishedAt, importedAt, createdAt, updatedAt pgtype.Timestamptz,
) JobPosting {
	var pub *time.Time
	if publishedAt.Valid {
		t := publishedAt.Time.UTC()
		pub = &t
	}
	return JobPosting{
		ID:           id.String(),
		UserID:       userID.String(),
		CompanyID:    companyID.String(),
		CompanyName:  companyName,
		Source:       source,
		ExternalID:   externalID.String,
		Title:        title,
		Location:     location.String,
		Description:  description,
		ExternalURL:  externalURL.String,
		TriageStatus: TriageStatus(triageStatus),
		PublishedAt:  pub,
		ImportedAt:   importedAt.Time.UTC(),
		CreatedAt:    createdAt.Time.UTC(),
		UpdatedAt:    updatedAt.Time.UTC(),
	}
}
