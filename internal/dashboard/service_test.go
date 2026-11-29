package dashboard_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/zoranstankovic/gohunt/internal/application"
	"github.com/zoranstankovic/gohunt/internal/dashboard"
)

type stubStore struct {
	stageRows    []dashboard.StageCountRow
	stageErr     error
	newPostings  int
	newErr       error
	followUps    []dashboard.FollowUpItem
	followUpErr  error
	recent       []dashboard.RecentStatusHistoryItem
	recentErr    error
	gotUserID    string
	gotFromTime  time.Time
	gotFollowLim int
	gotRecentLim int
}

func (s *stubStore) CountApplicationsByStage(_ context.Context, userID string) ([]dashboard.StageCountRow, error) {
	s.gotUserID = userID
	if s.stageErr != nil {
		return nil, s.stageErr
	}
	return s.stageRows, nil
}

func (s *stubStore) CountNewJobPostings(_ context.Context, userID string) (int, error) {
	s.gotUserID = userID
	if s.newErr != nil {
		return 0, s.newErr
	}
	return s.newPostings, nil
}

func (s *stubStore) ListUpcomingFollowUps(_ context.Context, userID string, from time.Time, limit int) ([]dashboard.FollowUpItem, error) {
	s.gotUserID = userID
	s.gotFromTime = from
	s.gotFollowLim = limit
	if s.followUpErr != nil {
		return nil, s.followUpErr
	}
	return s.followUps, nil
}

func (s *stubStore) ListRecentStatusHistory(_ context.Context, userID string, limit int) ([]dashboard.RecentStatusHistoryItem, error) {
	s.gotUserID = userID
	s.gotRecentLim = limit
	if s.recentErr != nil {
		return nil, s.recentErr
	}
	return s.recent, nil
}

func TestService_GetOverview_AggregatesStageCountsAndUsesStartOfUTCDay(t *testing.T) {
	fixedNow := time.Date(2026, 11, 29, 19, 45, 30, 0, time.FixedZone("CET", 3600))
	wantStartOfDay := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	nextStep := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	changedAt := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)

	store := &stubStore{
		stageRows: []dashboard.StageCountRow{
			{Stage: application.StageWishlist, Count: 2},
			{Stage: application.StageApplied, Count: 4},
			{Stage: application.StageInterviewing, Count: 1},
			{Stage: application.StageOffer, Count: 1},
			{Stage: application.StageRejected, Count: 3},
		},
		newPostings: 7,
		followUps: []dashboard.FollowUpItem{
			{
				ApplicationID: "app-1",
				CompanyName:   "Acme Robotics GmbH",
				RoleTitle:     "Senior Go Engineer",
				Stage:         application.StageInterviewing,
				NextStepAt:    nextStep,
			},
		},
		recent: []dashboard.RecentStatusHistoryItem{
			{
				ID:            "hist-1",
				ApplicationID: "app-1",
				CompanyName:   "Acme Robotics GmbH",
				RoleTitle:     "Senior Go Engineer",
				FromStage:     application.StageApplied,
				ToStage:       application.StageInterviewing,
				Note:          "Technical screen booked",
				ChangedAt:     changedAt,
			},
		},
	}

	svc := dashboard.NewService(store, dashboard.WithClock(func() time.Time { return fixedNow }))

	got, err := svc.GetOverview(context.Background(), "user-42")
	if err != nil {
		t.Fatalf("GetOverview returned unexpected error: %v", err)
	}

	wantCounts := application.StageCounts{
		Total:        11,
		Wishlist:     2,
		Applied:      4,
		Interviewing: 1,
		Offer:        1,
		Rejected:     3,
		Withdrawn:    0,
		Ghosted:      0,
	}
	if got.StageCounts != wantCounts {
		t.Errorf("StageCounts = %+v, want %+v", got.StageCounts, wantCounts)
	}
	if got.NewPostingsCount != 7 {
		t.Errorf("NewPostingsCount = %d, want 7", got.NewPostingsCount)
	}
	if !store.gotFromTime.Equal(wantStartOfDay) {
		t.Errorf("follow-up cutoff = %v, want %v", store.gotFromTime, wantStartOfDay)
	}
	if store.gotFollowLim != dashboard.DefaultFollowUpsLimit {
		t.Errorf("follow-up limit = %d, want %d", store.gotFollowLim, dashboard.DefaultFollowUpsLimit)
	}
	if store.gotRecentLim != dashboard.DefaultRecentHistoryLimit {
		t.Errorf("recent history limit = %d, want %d", store.gotRecentLim, dashboard.DefaultRecentHistoryLimit)
	}
	if len(got.UpcomingFollowUps) != 1 || got.UpcomingFollowUps[0].ApplicationID != "app-1" {
		t.Errorf("UpcomingFollowUps = %+v, want 1 item for app-1", got.UpcomingFollowUps)
	}
	if len(got.RecentStatusHistory) != 1 || got.RecentStatusHistory[0].ID != "hist-1" {
		t.Errorf("RecentStatusHistory = %+v, want 1 item for hist-1", got.RecentStatusHistory)
	}
}

func TestService_GetOverview_NormalizesEmptySlicesAndHandlesAllStages(t *testing.T) {
	store := &stubStore{
		stageRows: []dashboard.StageCountRow{
			{Stage: application.StageWithdrawn, Count: 2},
			{Stage: application.StageGhosted, Count: 1},
		},
	}
	svc := dashboard.NewService(store)

	got, err := svc.GetOverview(context.Background(), "user-empty")
	if err != nil {
		t.Fatalf("GetOverview returned unexpected error: %v", err)
	}

	if got.StageCounts.Withdrawn != 2 || got.StageCounts.Ghosted != 1 || got.StageCounts.Total != 3 {
		t.Errorf("StageCounts = %+v, want Withdrawn=2 Ghosted=1 Total=3", got.StageCounts)
	}
	if got.UpcomingFollowUps == nil {
		t.Errorf("expected non-nil UpcomingFollowUps slice")
	}
	if got.RecentStatusHistory == nil {
		t.Errorf("expected non-nil RecentStatusHistory slice")
	}
}

func TestService_GetOverview_PropagatesStoreErrors(t *testing.T) {
	sentinel := errors.New("database unavailable")
	cases := []struct {
		name  string
		store *stubStore
	}{
		{name: "stage counts failure", store: &stubStore{stageErr: sentinel}},
		{name: "new postings count failure", store: &stubStore{newErr: sentinel}},
		{name: "follow-ups failure", store: &stubStore{followUpErr: sentinel}},
		{name: "recent status history failure", store: &stubStore{recentErr: sentinel}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := dashboard.NewService(tc.store)
			_, err := svc.GetOverview(context.Background(), "user-1")
			if !errors.Is(err, sentinel) {
				t.Fatalf("expected error %v, got %v", sentinel, err)
			}
		})
	}
}


