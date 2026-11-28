package company

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/zoranstankovic/gohunt/internal/db/sqlc"
)

const pgUniqueViolationCode = "23505"

// PostgresStore adapts sqlc.Queries to the company.Store interface.
type PostgresStore struct {
	queries *sqlc.Queries
}

// NewPostgresStore creates a PostgresStore backed by db.
func NewPostgresStore(db sqlc.DBTX) *PostgresStore {
	return &PostgresStore{queries: sqlc.New(db)}
}

func (p *PostgresStore) Create(ctx context.Context, userID string, params CreateRecord) (Company, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return Company{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}
	row, err := p.queries.CreateCompany(ctx, sqlc.CreateCompanyParams{
		UserID:               uid,
		Name:                 params.Name,
		NormalizedName:       params.NormalizedName,
		ExternalEmployerHash: nullableText(params.ExternalEmployerHash),
		AtsName:              nullableText(params.ATSName),
		CareersUrl:           nullableText(params.CareersURL),
		WebsiteUrl:           nullableText(params.WebsiteURL),
		Notes:                nullableText(params.Notes),
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode {
			return Company{}, ErrDuplicateName
		}
		return Company{}, fmt.Errorf("create company: %w", err)
	}
	return fromSQLC(row), nil
}

func (p *PostgresStore) GetByID(ctx context.Context, userID, id string) (Company, error) {
	cid, err := parseUUID(id)
	if err != nil {
		return Company{}, ErrNotFound
	}
	uid, err := parseUUID(userID)
	if err != nil {
		return Company{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}
	row, err := p.queries.GetCompanyByID(ctx, sqlc.GetCompanyByIDParams{
		ID:     cid,
		UserID: uid,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Company{}, ErrNotFound
		}
		return Company{}, fmt.Errorf("get company: %w", err)
	}
	return fromSQLC(row), nil
}

func (p *PostgresStore) GetByExternalEmployerHash(ctx context.Context, userID, hash string) (Company, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return Company{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}
	row, err := p.queries.GetCompanyByExternalEmployerHash(ctx, sqlc.GetCompanyByExternalEmployerHashParams{
		UserID:               uid,
		ExternalEmployerHash: nullableText(hash),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Company{}, ErrNotFound
		}
		return Company{}, fmt.Errorf("get company by external employer hash: %w", err)
	}
	return fromSQLC(row), nil
}

func (p *PostgresStore) GetByNormalizedName(ctx context.Context, userID, normalizedName string) (Company, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return Company{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}
	row, err := p.queries.GetCompanyByNormalizedName(ctx, sqlc.GetCompanyByNormalizedNameParams{
		UserID:         uid,
		NormalizedName: normalizedName,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Company{}, ErrNotFound
		}
		return Company{}, fmt.Errorf("get company by normalized name: %w", err)
	}
	return fromSQLC(row), nil
}

func (p *PostgresStore) SetExternalEmployerHash(ctx context.Context, userID, id, hash string) (Company, error) {
	cid, err := parseUUID(id)
	if err != nil {
		return Company{}, ErrNotFound
	}
	uid, err := parseUUID(userID)
	if err != nil {
		return Company{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}
	row, err := p.queries.SetCompanyExternalEmployerHash(ctx, sqlc.SetCompanyExternalEmployerHashParams{
		ID:                   cid,
		UserID:               uid,
		ExternalEmployerHash: nullableText(hash),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Company{}, ErrNotFound
		}
		return Company{}, fmt.Errorf("set company external employer hash: %w", err)
	}
	return fromSQLC(row), nil
}

func (p *PostgresStore) ListByUser(ctx context.Context, userID string) ([]Company, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return nil, fmt.Errorf("parse user id %q: %w", userID, err)
	}
	rows, err := p.queries.ListCompaniesByUser(ctx, uid)
	if err != nil {
		return nil, fmt.Errorf("list companies: %w", err)
	}
	return fromSQLCSlice(rows), nil
}

func (p *PostgresStore) SearchByUser(ctx context.Context, userID, query string) ([]Company, error) {
	uid, err := parseUUID(userID)
	if err != nil {
		return nil, fmt.Errorf("parse user id %q: %w", userID, err)
	}
	rows, err := p.queries.SearchCompaniesByUser(ctx, sqlc.SearchCompaniesByUserParams{
		UserID: uid,
		Query:  escapeLikePattern(query),
	})
	if err != nil {
		return nil, fmt.Errorf("search companies: %w", err)
	}
	return fromSQLCSlice(rows), nil
}

func (p *PostgresStore) Update(ctx context.Context, userID, id string, params UpdateRecord) (Company, error) {
	cid, err := parseUUID(id)
	if err != nil {
		return Company{}, ErrNotFound
	}
	uid, err := parseUUID(userID)
	if err != nil {
		return Company{}, fmt.Errorf("parse user id %q: %w", userID, err)
	}
	row, err := p.queries.UpdateCompany(ctx, sqlc.UpdateCompanyParams{
		ID:             cid,
		UserID:         uid,
		Name:           params.Name,
		NormalizedName: params.NormalizedName,
		AtsName:        nullableText(params.ATSName),
		CareersUrl:     nullableText(params.CareersURL),
		WebsiteUrl:     nullableText(params.WebsiteURL),
		Notes:          nullableText(params.Notes),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Company{}, ErrNotFound
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode {
			return Company{}, ErrDuplicateName
		}
		return Company{}, fmt.Errorf("update company: %w", err)
	}
	return fromSQLC(row), nil
}

func (p *PostgresStore) Delete(ctx context.Context, userID, id string) error {
	cid, err := parseUUID(id)
	if err != nil {
		return ErrNotFound
	}
	uid, err := parseUUID(userID)
	if err != nil {
		return fmt.Errorf("parse user id %q: %w", userID, err)
	}
	affected, err := p.queries.DeleteCompany(ctx, sqlc.DeleteCompanyParams{
		ID:     cid,
		UserID: uid,
	})
	if err != nil {
		return fmt.Errorf("delete company: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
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

func fromSQLC(row sqlc.Company) Company {
	return Company{
		ID:                   row.ID.String(),
		UserID:               row.UserID.String(),
		Name:                 row.Name,
		NormalizedName:       row.NormalizedName,
		ExternalEmployerHash: row.ExternalEmployerHash.String,
		ATSName:              row.AtsName.String,
		CareersURL:           row.CareersUrl.String,
		WebsiteURL:           row.WebsiteUrl.String,
		Notes:                row.Notes.String,
		CreatedAt:            row.CreatedAt.Time,
		UpdatedAt:            row.UpdatedAt.Time,
	}
}

func fromSQLCSlice(rows []sqlc.Company) []Company {
	out := make([]Company, 0, len(rows))
	for _, r := range rows {
		out = append(out, fromSQLC(r))
	}
	return out
}
