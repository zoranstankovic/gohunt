package dashboard

import (
	"context"
	"time"

	"github.com/zoranstankovic/gohunt/internal/application"
)

const (
	// DefaultFollowUpsLimit caps how many upcoming follow-up Applications appear on the Dashboard.
	DefaultFollowUpsLimit = 5
	// DefaultRecentHistoryLimit caps how many recent Status History entries appear on the Dashboard.
	DefaultRecentHistoryLimit = 10
)

// StageCountRow represents a single Application Stage aggregate count returned from storage.
type StageCountRow struct {
	Stage application.Stage
	Count int
}

// FollowUpItem represents an active Application with an upcoming next_step_at date.
type FollowUpItem struct {
	ApplicationID string
	CompanyName   string
	RoleTitle     string
	Stage         application.Stage
	NextStepAt    time.Time
}

// RecentStatusHistoryItem represents a recent Status History entry across a User's Applications.
type RecentStatusHistoryItem struct {
	ID            string
	ApplicationID string
	CompanyName   string
	RoleTitle     string
	FromStage     application.Stage
	ToStage       application.Stage
	Note          string
	ChangedAt     time.Time
}

// Overview bundles all live metrics rendered on a User's Dashboard.
type Overview struct {
	StageCounts         application.StageCounts
	NewPostingsCount    int
	UpcomingFollowUps   []FollowUpItem
	RecentStatusHistory []RecentStatusHistoryItem
}

// Store defines per-User read-only aggregate queries backing the Dashboard.
type Store interface {
	CountApplicationsByStage(ctx context.Context, userID string) ([]StageCountRow, error)
	CountNewJobPostings(ctx context.Context, userID string) (int, error)
	ListUpcomingFollowUps(ctx context.Context, userID string, from time.Time, limit int) ([]FollowUpItem, error)
	ListRecentStatusHistory(ctx context.Context, userID string, limit int) ([]RecentStatusHistoryItem, error)
}

// Option customizes a Service instance.
type Option func(*Service)

// WithClock overrides the clock used to compute the UTC start-of-day cutoff for upcoming follow-ups.
func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
	}
}

// Service aggregates per-User Dashboard metrics from storage.
type Service struct {
	store Store
	now   func() time.Time
}

// NewService constructs a Dashboard Service.
func NewService(store Store, opts ...Option) *Service {
	s := &Service{
		store: store,
		now:   time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// GetOverview loads live Application Stage counts, New Job Postings count, upcoming follow-ups,
// and recent Status History for userID.
func (s *Service) GetOverview(ctx context.Context, userID string) (Overview, error) {
	rows, err := s.store.CountApplicationsByStage(ctx, userID)
	if err != nil {
		return Overview{}, err
	}

	var counts application.StageCounts
	for _, r := range rows {
		counts.Add(r.Stage, r.Count)
	}

	newPostingsCount, err := s.store.CountNewJobPostings(ctx, userID)
	if err != nil {
		return Overview{}, err
	}

	nowUTC := s.now().UTC()
	startOfDayUTC := time.Date(nowUTC.Year(), nowUTC.Month(), nowUTC.Day(), 0, 0, 0, 0, time.UTC)

	followUps, err := s.store.ListUpcomingFollowUps(ctx, userID, startOfDayUTC, DefaultFollowUpsLimit)
	if err != nil {
		return Overview{}, err
	}
	if followUps == nil {
		followUps = []FollowUpItem{}
	}

	recent, err := s.store.ListRecentStatusHistory(ctx, userID, DefaultRecentHistoryLimit)
	if err != nil {
		return Overview{}, err
	}
	if recent == nil {
		recent = []RecentStatusHistoryItem{}
	}

	return Overview{
		StageCounts:         counts,
		NewPostingsCount:    newPostingsCount,
		UpcomingFollowUps:   followUps,
		RecentStatusHistory: recent,
	}, nil
}
