package server_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/zoranstankovic/gohunt/internal/application"
	"github.com/zoranstankovic/gohunt/internal/dashboard"
	"github.com/zoranstankovic/gohunt/internal/server"
)

type stubDashboardService struct {
	overview  dashboard.Overview
	err       error
	gotUserID string
}

func (s *stubDashboardService) GetOverview(_ context.Context, userID string) (dashboard.Overview, error) {
	s.gotUserID = userID
	if s.err != nil {
		return dashboard.Overview{}, s.err
	}
	return s.overview, nil
}

func TestDashboard_RendersMetricsFollowUpsAndRecentStatusHistory(t *testing.T) {
	authSvc := newFakeAuthService()
	user, sessionCookie := registerUserAndCookie(t, authSvc, "alice@example.com")

	dashStub := &stubDashboardService{
		overview: dashboard.Overview{
			StageCounts: application.StageCounts{
				Total:        9,
				Wishlist:     2,
				Applied:      3,
				Interviewing: 2,
				Offer:        1,
				Rejected:     1,
			},
			NewPostingsCount: 7,
			UpcomingFollowUps: []dashboard.FollowUpItem{
				{
					ApplicationID: "app-101",
					CompanyName:   "Acme Robotics GmbH",
					RoleTitle:     "Senior Go Backend Engineer",
					Stage:         application.StageInterviewing,
					NextStepAt:    time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC),
				},
			},
			RecentStatusHistory: []dashboard.RecentStatusHistoryItem{
				{
					ID:            "hist-2",
					ApplicationID: "app-101",
					CompanyName:   "Acme Robotics GmbH",
					RoleTitle:     "Senior Go Backend Engineer",
					FromStage:     application.StageApplied,
					ToStage:       application.StageInterviewing,
					Note:          "System design interview scheduled",
					ChangedAt:     time.Date(2026, 11, 29, 14, 30, 0, 0, time.UTC),
				},
				{
					ID:            "hist-1",
					ApplicationID: "app-102",
					CompanyName:   "Nordlicht Energie GmbH",
					RoleTitle:     "Platform Engineer",
					FromStage:     "",
					ToStage:       application.StageWishlist,
					Note:          "Saved from Inbox",
					ChangedAt:     time.Date(2026, 11, 28, 10, 15, 0, 0, time.UTC),
				},
			},
		},
	}

	e := server.New(server.Dependencies{
		Pinger:    stubPinger{},
		Auth:      authSvc,
		Dashboard: dashStub,
		StaticFS:  fstest.MapFS{},
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(sessionCookie)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if dashStub.gotUserID != user.ID {
		t.Errorf("GetOverview called with userID %q, want %q", dashStub.gotUserID, user.ID)
	}

	body := rec.Body.String()
	for _, want := range []string{
		"<title>Dashboard — GoHunt</title>",
		`href="/postings?status=new"`,
		`id="dashboard-new-postings-count"`,
		">7<",
		`id="dashboard-total-applications-count"`,
		">9<",
		`href="/applications?stage=wishlist"`,
		`href="/applications?stage=applied"`,
		`href="/applications?stage=interviewing"`,
		`href="/applications?stage=offer"`,
		`href="/applications?stage=rejected"`,
		`href="/applications?stage=withdrawn"`,
		`href="/applications?stage=ghosted"`,
		`href="/applications/app-101"`,
		"Senior Go Backend Engineer",
		"Acme Robotics GmbH",
		"2026-12-03",
		"System design interview scheduled",
		`href="/applications/app-102"`,
		"Platform Engineer",
		"Nordlicht Energie GmbH",
		"Saved from Inbox",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("expected Dashboard HTML to contain %q", want)
		}
	}
}

func TestDashboard_RendersEmptyStatesWhenWorkspaceIsFresh(t *testing.T) {
	authSvc := newFakeAuthService()
	_, sessionCookie := registerUserAndCookie(t, authSvc, "fresh@example.com")

	e := server.New(server.Dependencies{
		Pinger:    stubPinger{},
		Auth:      authSvc,
		Dashboard: &stubDashboardService{},
		StaticFS:  fstest.MapFS{},
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(sessionCookie)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"No upcoming follow-ups scheduled",
		"No Status History yet",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("expected empty-state Dashboard HTML to contain %q", want)
		}
	}
}

func TestDashboard_ReturnsInternalServerErrorOnServiceFailure(t *testing.T) {
	authSvc := newFakeAuthService()
	_, sessionCookie := registerUserAndCookie(t, authSvc, "err@example.com")

	e := server.New(server.Dependencies{
		Pinger:    stubPinger{},
		Auth:      authSvc,
		Dashboard: &stubDashboardService{err: errors.New("db timeout")},
		StaticFS:  fstest.MapFS{},
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(sessionCookie)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected status 500, got %d", rec.Code)
	}
}

