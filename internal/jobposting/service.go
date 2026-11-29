package jobposting

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/jobsource"
)

const (
	// SourceManual identifies a Job Posting manually entered by a User.
	SourceManual = "manual"

	// DefaultInboxPageSize is the default number of Job Postings displayed per Inbox page.
	DefaultInboxPageSize = 20
	// MaxInboxPageSize caps the maximum number of Job Postings returned per Inbox page.
	MaxInboxPageSize = 100

	unknownCompanyName = "Unknown Company"
)

// TriageStatus represents the intake review state of a Job Posting.
type TriageStatus string

const (
	StatusNew       TriageStatus = "new"
	StatusSaved     TriageStatus = "saved"
	StatusDismissed TriageStatus = "dismissed"
)

// Label returns the human-readable Glossary label for a TriageStatus.
func (s TriageStatus) Label() string {
	switch s {
	case StatusSaved:
		return "Saved"
	case StatusDismissed:
		return "Dismissed"
	default:
		return "New"
	}
}

// Valid reports whether s is one of the canonical Triage Status values.
func (s TriageStatus) Valid() bool {
	switch s {
	case StatusNew, StatusSaved, StatusDismissed:
		return true
	default:
		return false
	}
}

// ParseTriageStatus normalizes and validates a raw Triage Status string.
func ParseTriageStatus(raw string) (TriageStatus, error) {
	status := TriageStatus(strings.ToLower(strings.TrimSpace(raw)))
	if !status.Valid() {
		return "", ErrInvalidTriageStatus
	}
	return status, nil
}

var (
	ErrNotFound            = errors.New("job posting not found")
	ErrInvalidTitle        = errors.New("job posting title is required")
	ErrInvalidCompany      = errors.New("company is required")
	ErrInvalidURL          = errors.New("invalid external url")
	ErrInvalidExternalID   = errors.New("external job posting id is required")
	ErrInvalidTriageStatus = errors.New("invalid triage status")
	ErrSourceUnavailable   = errors.New("job source is not configured")
)

// JobPosting represents a User-owned Job Posting linked to a Company with a preserved description snapshot.
type JobPosting struct {
	ID           string
	UserID       string
	CompanyID    string
	CompanyName  string
	Source       string
	ExternalID   string
	Title        string
	Location     string
	Description  string
	ExternalURL  string
	TriageStatus TriageStatus
	PublishedAt  *time.Time
	ImportedAt   time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// ImportRecord holds normalized fields persisted on external Job Posting import.
type ImportRecord struct {
	CompanyID   string
	CompanyName string
	Source      string
	ExternalID  string
	Title       string
	Location    string
	Description string
	ExternalURL string
	PublishedAt *time.Time
}

// ManualRecord holds validated fields persisted on manual Job Posting creation.
type ManualRecord struct {
	CompanyID   string
	CompanyName string
	Title       string
	Location    string
	Description string
	ExternalURL string
	PublishedAt *time.Time
}

// ImportResult reports the persisted Job Posting and whether it was newly created.
type ImportResult struct {
	Posting JobPosting
	Created bool
}

// ExternalSearchItem pairs a live external search summary with the User's local import status.
type ExternalSearchItem struct {
	jobsource.ExternalPostingSummary
	AlreadyImported   bool
	ImportedPostingID string
}

// ExternalSearchResult holds a page of annotated external search items.
type ExternalSearchResult struct {
	Items      []ExternalSearchItem
	TotalCount int
	Page       int
	PageSize   int
}

// ManualInput holds user-submitted values for manually entering a Job Posting.
type ManualInput struct {
	CompanyID      string
	NewCompanyName string
	Title          string
	Location       string
	Description    string
	ExternalURL    string
	PublishedAt    *time.Time
}

// ListFilter specifies filtering and pagination parameters for the Job Posting Inbox.
type ListFilter struct {
	Status    TriageStatus
	CompanyID string
	Query     string
	Page      int
	PageSize  int
}

// TriageCounts holds per-Triage Status counts for a User's Inbox.
type TriageCounts struct {
	New       int
	Saved     int
	Dismissed int
}

// For returns the count corresponding to status.
func (c TriageCounts) For(status TriageStatus) int {
	switch status {
	case StatusSaved:
		return c.Saved
	case StatusDismissed:
		return c.Dismissed
	default:
		return c.New
	}
}

// InboxPage holds a filtered page of Job Postings along with live Triage Status counts.
type InboxPage struct {
	Status     TriageStatus
	Postings   []JobPosting
	Counts     TriageCounts
	TotalCount int
	Page       int
	PageSize   int
	TotalPages int
}

// Store defines per-User persistence operations for Job Postings.
type Store interface {
	Import(ctx context.Context, userID string, rec ImportRecord) (JobPosting, bool, error)
	CreateManual(ctx context.Context, userID string, rec ManualRecord) (JobPosting, error)
	GetByID(ctx context.Context, userID, id string) (JobPosting, error)
	GetByExternalID(ctx context.Context, userID, source, externalID string) (JobPosting, error)
	ListByUser(ctx context.Context, userID string) ([]JobPosting, error)
	ListByCompany(ctx context.Context, userID, companyID string) ([]JobPosting, error)
	ListFiltered(ctx context.Context, userID string, filter ListFilter) ([]JobPosting, error)
	CountByTriageStatus(ctx context.Context, userID, companyID, query string) (TriageCounts, error)
	ListImportedExternalIDs(ctx context.Context, userID, source string, externalIDs []string) (map[string]string, error)
	UpdateTriageStatus(ctx context.Context, userID, id string, status TriageStatus) (JobPosting, error)
}

// CompanyResolver resolves or creates User-owned Companies when linking Job Postings.
type CompanyResolver interface {
	Get(ctx context.Context, userID, id string) (company.Company, error)
	ResolveOrCreate(ctx context.Context, userID, name, externalEmployerHash string) (company.Company, error)
}

// Service coordinates external Job Source search/import and manual Job Posting storage.
type Service struct {
	store     Store
	companies CompanyResolver
	source    jobsource.JobSource
}

// NewService constructs a Job Posting Service.
func NewService(store Store, companies CompanyResolver, source jobsource.JobSource) *Service {
	return &Service{
		store:     store,
		companies: companies,
		source:    source,
	}
}

// SearchExternal queries the configured Job Source and annotates results already imported by userID.
func (s *Service) SearchExternal(ctx context.Context, userID string, params jobsource.SearchParams) (ExternalSearchResult, error) {
	if s.source == nil {
		return ExternalSearchResult{}, ErrSourceUnavailable
	}

	res, err := s.source.Search(ctx, params)
	if err != nil {
		return ExternalSearchResult{}, err
	}

	externalIDs := make([]string, 0, len(res.Postings))
	for _, p := range res.Postings {
		if id := strings.TrimSpace(p.ExternalID); id != "" {
			externalIDs = append(externalIDs, id)
		}
	}

	var importedByExternalID map[string]string
	if len(externalIDs) > 0 {
		importedByExternalID, err = s.store.ListImportedExternalIDs(ctx, userID, s.source.Name(), externalIDs)
		if err != nil {
			return ExternalSearchResult{}, err
		}
	}

	items := make([]ExternalSearchItem, 0, len(res.Postings))
	for _, p := range res.Postings {
		postingID, already := importedByExternalID[p.ExternalID]
		items = append(items, ExternalSearchItem{
			ExternalPostingSummary: p,
			AlreadyImported:        already,
			ImportedPostingID:      postingID,
		})
	}

	return ExternalSearchResult{
		Items:      items,
		TotalCount: res.TotalCount,
		Page:       res.Page,
		PageSize:   res.PageSize,
	}, nil
}

// ImportExternal fetches full details for externalID from the configured Job Source,
// resolves or creates the Company, and stores the Job Posting idempotently.
func (s *Service) ImportExternal(ctx context.Context, userID, externalID string) (ImportResult, error) {
	if s.source == nil {
		return ImportResult{}, ErrSourceUnavailable
	}
	trimmedID := strings.TrimSpace(externalID)
	if trimmedID == "" {
		return ImportResult{}, ErrInvalidExternalID
	}

	sourceName := s.source.Name()
	if existing, err := s.store.GetByExternalID(ctx, userID, sourceName, trimmedID); err == nil {
		return ImportResult{Posting: existing, Created: false}, nil
	} else if !errors.Is(err, ErrNotFound) {
		return ImportResult{}, err
	}

	detail, err := s.source.GetDetails(ctx, trimmedID)
	if err != nil {
		return ImportResult{}, err
	}

	title := strings.TrimSpace(detail.Title)
	if title == "" {
		return ImportResult{}, ErrInvalidTitle
	}

	companyName := strings.TrimSpace(detail.CompanyName)
	if companyName == "" {
		companyName = unknownCompanyName
	}
	co, err := s.companies.ResolveOrCreate(ctx, userID, companyName, detail.ExternalEmployerHash)
	if err != nil {
		return ImportResult{}, err
	}

	posting, created, err := s.store.Import(ctx, userID, ImportRecord{
		CompanyID:   co.ID,
		CompanyName: co.Name,
		Source:      sourceName,
		ExternalID:  trimmedID,
		Title:       title,
		Location:    strings.TrimSpace(detail.Location),
		Description: strings.TrimSpace(detail.Description),
		ExternalURL: strings.TrimSpace(detail.ExternalURL),
		PublishedAt: detail.PublishedAt,
	})
	if err != nil {
		return ImportResult{}, err
	}
	if posting.CompanyName == "" {
		posting.CompanyName = co.Name
	}
	return ImportResult{Posting: posting, Created: created}, nil
}

// CreateManual validates and persists a manually entered Job Posting linked to an existing
// or newly created User-owned Company.
func (s *Service) CreateManual(ctx context.Context, userID string, input ManualInput) (JobPosting, error) {
	title := strings.TrimSpace(input.Title)
	if title == "" {
		return JobPosting{}, ErrInvalidTitle
	}

	externalURL, err := validateOptionalURL(input.ExternalURL)
	if err != nil {
		return JobPosting{}, err
	}

	var co company.Company
	if newName := strings.TrimSpace(input.NewCompanyName); newName != "" {
		co, err = s.companies.ResolveOrCreate(ctx, userID, newName, "")
		if err != nil {
			if errors.Is(err, company.ErrInvalidName) {
				return JobPosting{}, ErrInvalidCompany
			}
			return JobPosting{}, err
		}
	} else if cid := strings.TrimSpace(input.CompanyID); cid != "" {
		co, err = s.companies.Get(ctx, userID, cid)
		if err != nil {
			if errors.Is(err, company.ErrNotFound) {
				return JobPosting{}, ErrInvalidCompany
			}
			return JobPosting{}, err
		}
	} else {
		return JobPosting{}, ErrInvalidCompany
	}

	posting, err := s.store.CreateManual(ctx, userID, ManualRecord{
		CompanyID:   co.ID,
		CompanyName: co.Name,
		Title:       title,
		Location:    strings.TrimSpace(input.Location),
		Description: strings.TrimSpace(input.Description),
		ExternalURL: externalURL,
		PublishedAt: input.PublishedAt,
	})
	if err != nil {
		return JobPosting{}, err
	}
	if posting.CompanyName == "" {
		posting.CompanyName = co.Name
	}
	return posting, nil
}

// Get retrieves a single Job Posting owned by userID.
func (s *Service) Get(ctx context.Context, userID, id string) (JobPosting, error) {
	return s.store.GetByID(ctx, userID, id)
}

// ListByUser returns all Job Postings owned by userID, newest first.
func (s *Service) ListByUser(ctx context.Context, userID string) ([]JobPosting, error) {
	return s.store.ListByUser(ctx, userID)
}

// ListByCompany returns all Job Postings owned by userID linked to companyID.
func (s *Service) ListByCompany(ctx context.Context, userID, companyID string) ([]JobPosting, error) {
	return s.store.ListByCompany(ctx, userID, companyID)
}

// UpdateTriageStatus transitions a User-owned Job Posting to a valid Triage Status.
func (s *Service) UpdateTriageStatus(ctx context.Context, userID, id string, status TriageStatus) (JobPosting, error) {
	normalized, err := ParseTriageStatus(string(status))
	if err != nil {
		return JobPosting{}, err
	}
	return s.store.UpdateTriageStatus(ctx, userID, id, normalized)
}

// ListInbox returns a paginated, filtered page of Job Postings for userID along with live counts per Triage Status.
// An empty filter.Status defaults to StatusNew.
func (s *Service) ListInbox(ctx context.Context, userID string, filter ListFilter) (InboxPage, error) {
	status := StatusNew
	if strings.TrimSpace(string(filter.Status)) != "" {
		parsed, err := ParseTriageStatus(string(filter.Status))
		if err != nil {
			return InboxPage{}, err
		}
		status = parsed
	}

	pageSize := filter.PageSize
	if pageSize <= 0 {
		pageSize = DefaultInboxPageSize
	} else if pageSize > MaxInboxPageSize {
		pageSize = MaxInboxPageSize
	}

	page := filter.Page
	if page < 1 {
		page = 1
	}

	companyID := strings.TrimSpace(filter.CompanyID)
	query := strings.TrimSpace(filter.Query)

	counts, err := s.store.CountByTriageStatus(ctx, userID, companyID, query)
	if err != nil {
		return InboxPage{}, err
	}

	totalCount := counts.For(status)
	totalPages := 0
	if totalCount > 0 {
		totalPages = (totalCount + pageSize - 1) / pageSize
		if page > totalPages {
			page = totalPages
		}
	}

	normalizedFilter := ListFilter{
		Status:    status,
		CompanyID: companyID,
		Query:     query,
		Page:      page,
		PageSize:  pageSize,
	}

	var postings []JobPosting
	if totalCount > 0 {
		postings, err = s.store.ListFiltered(ctx, userID, normalizedFilter)
		if err != nil {
			return InboxPage{}, err
		}
	} else {
		postings = []JobPosting{}
	}

	return InboxPage{
		Status:     status,
		Postings:   postings,
		Counts:     counts,
		TotalCount: totalCount,
		Page:       page,
		PageSize:   pageSize,
		TotalPages: totalPages,
	}, nil
}

// CountByTriageStatus returns live counts across New, Saved, and Dismissed for userID under optional filters.
func (s *Service) CountByTriageStatus(ctx context.Context, userID, companyID, query string) (TriageCounts, error) {
	return s.store.CountByTriageStatus(ctx, userID, strings.TrimSpace(companyID), strings.TrimSpace(query))
}

func validateOptionalURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", ErrInvalidURL
	}
	scheme := strings.ToLower(parsed.Scheme)
	if (scheme != "http" && scheme != "https") || parsed.Host == "" {
		return "", ErrInvalidURL
	}
	return trimmed, nil
}
