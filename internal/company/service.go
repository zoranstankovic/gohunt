package company

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
)

var (
	ErrInvalidName   = errors.New("company name is required")
	ErrInvalidURL    = errors.New("invalid url")
	ErrDuplicateName = errors.New("company with this name already exists")
	ErrNotFound      = errors.New("company not found")
)

// SuggestedATS lists common Applicant Tracking Systems offered as suggestions in the UI.
var SuggestedATS = []string{
	"Greenhouse",
	"Lever",
	"Personio",
	"Workday",
	"Ashby",
	"SmartRecruiters",
	"BambooHR",
	"Teamtailor",
	"Recruitee",
}

// Company represents a User-owned Company record tracked in GoHunt.
type Company struct {
	ID                   string
	UserID               string
	Name                 string
	NormalizedName       string
	ExternalEmployerHash string
	ATSName              string
	CareersURL           string
	WebsiteURL           string
	Notes                string
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// Input contains user-submitted fields for creating or updating a Company.
type Input struct {
	Name                 string
	ExternalEmployerHash string
	ATSName              string
	CareersURL           string
	WebsiteURL           string
	Notes                string
}

// CreateRecord holds validated and normalized values passed to Store.Create.
type CreateRecord struct {
	Name                 string
	NormalizedName       string
	ExternalEmployerHash string
	ATSName              string
	CareersURL           string
	WebsiteURL           string
	Notes                string
}

// UpdateRecord holds validated and normalized values passed to Store.Update.
type UpdateRecord struct {
	Name           string
	NormalizedName string
	ATSName        string
	CareersURL     string
	WebsiteURL     string
	Notes          string
}

// Store defines per-User persistence operations for Companies.
type Store interface {
	Create(ctx context.Context, userID string, params CreateRecord) (Company, error)
	GetByID(ctx context.Context, id, userID string) (Company, error)
	ListByUser(ctx context.Context, userID string) ([]Company, error)
	SearchByUser(ctx context.Context, userID, query string) ([]Company, error)
	Update(ctx context.Context, id, userID string, params UpdateRecord) (Company, error)
	Delete(ctx context.Context, id, userID string) error
}

// Service implements Company CRUD with validation, normalization, and per-User scoping.
type Service struct {
	store Store
}

// NewService constructs a Company Service backed by store.
func NewService(store Store) *Service {
	return &Service{store: store}
}

// NormalizeName returns a canonical lowercase, whitespace-collapsed form of a Company name.
func NormalizeName(name string) string {
	return strings.ToLower(strings.Join(strings.Fields(name), " "))
}

// Create validates and persists a new Company owned by userID.
func (s *Service) Create(ctx context.Context, userID string, input Input) (Company, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return Company{}, ErrInvalidName
	}
	careersURL, err := validateOptionalURL(input.CareersURL)
	if err != nil {
		return Company{}, err
	}
	websiteURL, err := validateOptionalURL(input.WebsiteURL)
	if err != nil {
		return Company{}, err
	}

	return s.store.Create(ctx, userID, CreateRecord{
		Name:                 name,
		NormalizedName:       NormalizeName(name),
		ExternalEmployerHash: strings.TrimSpace(input.ExternalEmployerHash),
		ATSName:              strings.TrimSpace(input.ATSName),
		CareersURL:           careersURL,
		WebsiteURL:           websiteURL,
		Notes:                strings.TrimSpace(input.Notes),
	})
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

// Get retrieves a single Company owned by userID.
func (s *Service) Get(ctx context.Context, userID, id string) (Company, error) {
	return s.store.GetByID(ctx, id, userID)
}

// List returns Companies owned by userID, optionally filtered by query against name and ATS.
func (s *Service) List(ctx context.Context, userID, query string) ([]Company, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return s.store.ListByUser(ctx, userID)
	}
	return s.store.SearchByUser(ctx, userID, q)
}

// Update validates and updates an existing Company owned by userID.
func (s *Service) Update(ctx context.Context, userID, id string, input Input) (Company, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return Company{}, ErrInvalidName
	}
	careersURL, err := validateOptionalURL(input.CareersURL)
	if err != nil {
		return Company{}, err
	}
	websiteURL, err := validateOptionalURL(input.WebsiteURL)
	if err != nil {
		return Company{}, err
	}

	return s.store.Update(ctx, id, userID, UpdateRecord{
		Name:           name,
		NormalizedName: NormalizeName(name),
		ATSName:        strings.TrimSpace(input.ATSName),
		CareersURL:     careersURL,
		WebsiteURL:     websiteURL,
		Notes:          strings.TrimSpace(input.Notes),
	})
}

// Delete removes a Company owned by userID.
func (s *Service) Delete(ctx context.Context, userID, id string) error {
	return s.store.Delete(ctx, id, userID)
}
