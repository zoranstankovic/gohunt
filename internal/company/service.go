package company

import (
	"context"
	"errors"
	"fmt"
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

// FieldValidationError identifies which URL input field failed validation while matching ErrInvalidURL.
type FieldValidationError struct {
	Field string
	Err   error
}

func (e *FieldValidationError) Error() string {
	return fmt.Sprintf("%s: %v", e.Field, e.Err)
}

func (e *FieldValidationError) Unwrap() error {
	return e.Err
}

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
// Every method accepts userID immediately after ctx to keep per-User scoping uniform.
type Store interface {
	Create(ctx context.Context, userID string, params CreateRecord) (Company, error)
	GetByID(ctx context.Context, userID, id string) (Company, error)
	ListByUser(ctx context.Context, userID string) ([]Company, error)
	SearchByUser(ctx context.Context, userID, query string) ([]Company, error)
	Update(ctx context.Context, userID, id string, params UpdateRecord) (Company, error)
	Delete(ctx context.Context, userID, id string) error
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
	rec, err := validateInput(input)
	if err != nil {
		return Company{}, err
	}
	return s.store.Create(ctx, userID, CreateRecord{
		Name:                 rec.Name,
		NormalizedName:       rec.NormalizedName,
		ExternalEmployerHash: strings.TrimSpace(input.ExternalEmployerHash),
		ATSName:              rec.ATSName,
		CareersURL:           rec.CareersURL,
		WebsiteURL:           rec.WebsiteURL,
		Notes:                rec.Notes,
	})
}

// Get retrieves a single Company owned by userID.
func (s *Service) Get(ctx context.Context, userID, id string) (Company, error) {
	return s.store.GetByID(ctx, userID, id)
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
	rec, err := validateInput(input)
	if err != nil {
		return Company{}, err
	}
	return s.store.Update(ctx, userID, id, rec)
}

// Delete removes a Company owned by userID.
func (s *Service) Delete(ctx context.Context, userID, id string) error {
	return s.store.Delete(ctx, userID, id)
}

func validateInput(input Input) (UpdateRecord, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return UpdateRecord{}, ErrInvalidName
	}
	careersURL, err := validateOptionalURL("careers_url", input.CareersURL)
	if err != nil {
		return UpdateRecord{}, err
	}
	websiteURL, err := validateOptionalURL("website_url", input.WebsiteURL)
	if err != nil {
		return UpdateRecord{}, err
	}
	return UpdateRecord{
		Name:           name,
		NormalizedName: NormalizeName(name),
		ATSName:        strings.TrimSpace(input.ATSName),
		CareersURL:     careersURL,
		WebsiteURL:     websiteURL,
		Notes:          strings.TrimSpace(input.Notes),
	}, nil
}

func validateOptionalURL(field, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", &FieldValidationError{Field: field, Err: ErrInvalidURL}
	}
	scheme := strings.ToLower(parsed.Scheme)
	if (scheme != "http" && scheme != "https") || parsed.Host == "" {
		return "", &FieldValidationError{Field: field, Err: ErrInvalidURL}
	}
	return trimmed, nil
}
