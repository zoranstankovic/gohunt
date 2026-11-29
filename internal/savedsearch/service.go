package savedsearch

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/zoranstankovic/gohunt/internal/jobsource/arbeitsagentur"
)

const (
	// DefaultSyncIntervalMinutes is the default sync cadence (6 hours) when omitted.
	DefaultSyncIntervalMinutes = 360

	// MinSyncIntervalMinutes is the shortest user-configurable sync cadence (15 minutes).
	MinSyncIntervalMinutes = 15

	// MaxSyncIntervalMinutes is the longest user-configurable sync cadence (7 days).
	MaxSyncIntervalMinutes = 10080
)

var (
	ErrNotFound        = errors.New("saved search not found")
	ErrInvalidName     = errors.New("saved search name is required")
	ErrInvalidCriteria = errors.New("keywords or location is required")
	ErrInvalidSource   = errors.New("unsupported job source")
	ErrInvalidRadius   = errors.New("radius must be zero or positive")
	ErrInvalidInterval = errors.New("sync interval out of allowed range")
)

// SavedSearch represents a User-defined set of search criteria periodically synced against a Job Source.
type SavedSearch struct {
	ID                  string
	UserID              string
	Name                string
	Source              string
	QueryWas            string
	QueryWo             string
	RadiusKm            int
	IncludeTempAgency   bool
	SyncIntervalMinutes int
	Enabled             bool
	LastSyncedAt        *time.Time
	NextSyncAt          *time.Time
	LastError           string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// Input holds user-submitted values for creating or updating a Saved Search.
type Input struct {
	Name                string
	Source              string
	QueryWas            string
	QueryWo             string
	RadiusKm            int
	IncludeTempAgency   bool
	SyncIntervalMinutes int
	Enabled             bool
}

// CreateRecord holds validated values passed to Store.Create.
type CreateRecord struct {
	Name                string
	Source              string
	QueryWas            string
	QueryWo             string
	RadiusKm            int
	IncludeTempAgency   bool
	SyncIntervalMinutes int
	Enabled             bool
	NextSyncAt          *time.Time
}

// UpdateRecord holds validated values passed to Store.Update.
type UpdateRecord struct {
	Name                string
	QueryWas            string
	QueryWo             string
	RadiusKm            int
	IncludeTempAgency   bool
	SyncIntervalMinutes int
	Enabled             bool
}

// SyncResultRecord holds post-sync scheduling and error fields persisted after a sync run.
type SyncResultRecord struct {
	LastSyncedAt *time.Time
	NextSyncAt   time.Time
	LastError    string
}

// Store defines per-User CRUD persistence operations for Saved Searches.
type Store interface {
	Create(ctx context.Context, userID string, rec CreateRecord) (SavedSearch, error)
	GetByID(ctx context.Context, userID, id string) (SavedSearch, error)
	ListByUser(ctx context.Context, userID string) ([]SavedSearch, error)
	Update(ctx context.Context, userID, id string, rec UpdateRecord) (SavedSearch, error)
	ToggleEnabled(ctx context.Context, userID, id string) (SavedSearch, error)
	Delete(ctx context.Context, userID, id string) error
}

// Service implements Saved Search CRUD with validation and per-User scoping.
type Service struct {
	store Store
	now   func() time.Time
}

// NewService constructs a Saved Search Service backed by store.
func NewService(store Store) *Service {
	return &Service{
		store: store,
		now:   func() time.Time { return time.Now().UTC() },
	}
}

// Create validates and persists a new Saved Search owned by userID.
func (s *Service) Create(ctx context.Context, userID string, input Input) (SavedSearch, error) {
	source, rec, err := validateInput(input)
	if err != nil {
		return SavedSearch{}, err
	}

	var nextSync *time.Time
	if rec.Enabled {
		now := s.now()
		nextSync = &now
	}

	return s.store.Create(ctx, userID, CreateRecord{
		Name:                rec.Name,
		Source:              source,
		QueryWas:            rec.QueryWas,
		QueryWo:             rec.QueryWo,
		RadiusKm:            rec.RadiusKm,
		IncludeTempAgency:   rec.IncludeTempAgency,
		SyncIntervalMinutes: rec.SyncIntervalMinutes,
		Enabled:             rec.Enabled,
		NextSyncAt:          nextSync,
	})
}

// Get retrieves a single Saved Search owned by userID.
func (s *Service) Get(ctx context.Context, userID, id string) (SavedSearch, error) {
	return s.store.GetByID(ctx, userID, id)
}

// List returns all Saved Searches owned by userID, newest first.
func (s *Service) List(ctx context.Context, userID string) ([]SavedSearch, error) {
	return s.store.ListByUser(ctx, userID)
}

// Update validates and updates an existing Saved Search owned by userID.
func (s *Service) Update(ctx context.Context, userID, id string, input Input) (SavedSearch, error) {
	_, rec, err := validateInput(input)
	if err != nil {
		return SavedSearch{}, err
	}
	return s.store.Update(ctx, userID, id, rec)
}

// ToggleEnabled flips a Saved Search's enabled state and updates its next sync schedule.
func (s *Service) ToggleEnabled(ctx context.Context, userID, id string) (SavedSearch, error) {
	return s.store.ToggleEnabled(ctx, userID, id)
}

// Delete removes a Saved Search owned by userID.
func (s *Service) Delete(ctx context.Context, userID, id string) error {
	return s.store.Delete(ctx, userID, id)
}

func validateInput(input Input) (string, UpdateRecord, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return "", UpdateRecord{}, ErrInvalidName
	}

	queryWas := strings.TrimSpace(input.QueryWas)
	queryWo := strings.TrimSpace(input.QueryWo)
	if queryWas == "" && queryWo == "" {
		return "", UpdateRecord{}, ErrInvalidCriteria
	}

	source := strings.TrimSpace(input.Source)
	if source == "" {
		source = arbeitsagentur.SourceName
	}
	if source != arbeitsagentur.SourceName {
		return "", UpdateRecord{}, ErrInvalidSource
	}

	if input.RadiusKm < 0 {
		return "", UpdateRecord{}, ErrInvalidRadius
	}

	interval := input.SyncIntervalMinutes
	if interval == 0 {
		interval = DefaultSyncIntervalMinutes
	}
	if interval < MinSyncIntervalMinutes || interval > MaxSyncIntervalMinutes {
		return "", UpdateRecord{}, ErrInvalidInterval
	}

	return source, UpdateRecord{
		Name:                name,
		QueryWas:            queryWas,
		QueryWo:             queryWo,
		RadiusKm:            input.RadiusKm,
		IncludeTempAgency:   input.IncludeTempAgency,
		SyncIntervalMinutes: interval,
		Enabled:             input.Enabled,
	}, nil
}
