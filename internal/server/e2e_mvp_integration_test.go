//go:build integration

package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/zoranstankovic/gohunt/internal/application"
	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/dashboard"
	"github.com/zoranstankovic/gohunt/internal/db"
	"github.com/zoranstankovic/gohunt/internal/jobposting"
	"github.com/zoranstankovic/gohunt/internal/jobsource"
	"github.com/zoranstankovic/gohunt/internal/savedsearch"
	"github.com/zoranstankovic/gohunt/internal/server"
	workersync "github.com/zoranstankovic/gohunt/internal/sync"
)

type stubE2EJobSource struct {
	postings map[string]jobsource.ExternalPostingDetail
	order    []string
}

func (s *stubE2EJobSource) Name() string {
	return "arbeitsagentur"
}

func (s *stubE2EJobSource) Search(_ context.Context, params jobsource.SearchParams) (jobsource.SearchResult, error) {
	summaries := make([]jobsource.ExternalPostingSummary, 0, len(s.order))
	for _, id := range s.order {
		summaries = append(summaries, s.postings[id].ExternalPostingSummary)
	}
	page := params.Page
	if page < 1 {
		page = 1
	}
	pageSize := params.PageSize
	if pageSize < 1 {
		pageSize = 25
	}
	return jobsource.SearchResult{
		Postings:   summaries,
		TotalCount: len(summaries),
		Page:       page,
		PageSize:   pageSize,
	}, nil
}

func (s *stubE2EJobSource) GetDetails(_ context.Context, externalID string) (jobsource.ExternalPostingDetail, error) {
	detail, ok := s.postings[externalID]
	if !ok {
		return jobsource.ExternalPostingDetail{}, jobsource.ErrNotFound
	}
	return detail, nil
}

func registerUserViaHTTP(t *testing.T, e http.Handler, email, password string) (*http.Cookie, string, *http.Cookie) {
	t.Helper()

	getReq := httptest.NewRequest(http.MethodGet, "/register", nil)
	getRec := httptest.NewRecorder()
	e.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /register returned %d", getRec.Code)
	}
	csrfToken, csrfCookie := extractCSRF(t, getRec)

	form := url.Values{
		"email":    {email},
		"password": {password},
		"_csrf":    {csrfToken},
	}
	postReq := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(form.Encode()))
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postReq.AddCookie(csrfCookie)
	postRec := httptest.NewRecorder()
	e.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusSeeOther || postRec.Header().Get("Location") != "/" {
		t.Fatalf("POST /register for %s returned %d -> %q (body: %s)",
			email, postRec.Code, postRec.Header().Get("Location"), postRec.Body.String())
	}

	sessionCookie := findCookie(postRec.Result().Cookies(), server.SessionCookieName)
	if sessionCookie == nil {
		t.Fatalf("expected session cookie after registering %s", email)
	}

	// Load authenticated Dashboard to grab an active session-bound CSRF token.
	homeReq := httptest.NewRequest(http.MethodGet, "/", nil)
	homeReq.AddCookie(sessionCookie)
	homeRec := httptest.NewRecorder()
	e.ServeHTTP(homeRec, homeReq)
	if homeRec.Code != http.StatusOK {
		t.Fatalf("GET / after register returned %d", homeRec.Code)
	}
	activeCSRF, activeCSRFCookie := extractCSRF(t, homeRec)
	return sessionCookie, activeCSRF, activeCSRFCookie
}

var postingHrefPattern = regexp.MustCompile(`href="/postings/([0-9a-f-]{36})"`)

func TestMVPJourney_EndToEndDashboardAndIsolation_Integration(t *testing.T) {
	ctx := context.Background()

	pgContainer, err := postgres.Run(ctx,
		"postgres:17-alpine",
		postgres.WithDatabase("gohunt_e2e_test"),
		postgres.WithUsername("gohunt"),
		postgres.WithPassword("gohunt"),
		postgres.BasicWaitStrategies(),
	)
	testcontainers.CleanupContainer(t, pgContainer)
	if err != nil {
		t.Fatalf("failed to start postgres container: %v", err)
	}

	connStr, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("failed to get connection string: %v", err)
	}

	pool, err := db.NewPool(ctx, connStr)
	if err != nil {
		t.Fatalf("db.NewPool failed: %v", err)
	}
	defer pool.Close()

	if err := db.MigrateUp(ctx, pool); err != nil {
		t.Fatalf("db.MigrateUp failed: %v", err)
	}

	fixedNow := time.Date(2026, 11, 29, 15, 0, 0, 0, time.UTC)
	yesterdayStr := fixedNow.AddDate(0, 0, -1).Format("2006-01-02")
	todayStr := fixedNow.Format("2006-01-02")
	tomorrowStr := fixedNow.AddDate(0, 0, 1).Format("2006-01-02")
	nextWeekStr := fixedNow.AddDate(0, 0, 7).Format("2006-01-02")
	pubDate := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)

	stubSource := &stubE2EJobSource{
		order: []string{"stub-ref-go-1", "stub-ref-inbox-2"},
		postings: map[string]jobsource.ExternalPostingDetail{
			"stub-ref-go-1": {
				ExternalPostingSummary: jobsource.ExternalPostingSummary{
					ExternalID:           "stub-ref-go-1",
					Source:               "arbeitsagentur",
					Title:                "Senior Go Backend Engineer",
					CompanyName:          "Acme Robotics GmbH",
					ExternalEmployerHash: "acme-hash-001",
					Location:             "Berlin",
					ExternalURL:          "https://boards.greenhouse.io/acme/jobs/101",
					PublishedAt:          &pubDate,
				},
				Description: "Build distributed Go services and PostgreSQL pipelines at Acme Robotics GmbH.",
			},
			"stub-ref-inbox-2": {
				ExternalPostingSummary: jobsource.ExternalPostingSummary{
					ExternalID:           "stub-ref-inbox-2",
					Source:               "arbeitsagentur",
					Title:                "Staff Platform Engineer",
					CompanyName:          "Nordlicht Cloud GmbH",
					ExternalEmployerHash: "nordlicht-hash-002",
					Location:             "Hamburg",
					ExternalURL:          "https://careers.nordlicht.example/jobs/202",
					PublishedAt:          &pubDate,
				},
				Description: "Lead Kubernetes and Go observability platform work.",
			},
		},
	}

	authSvc := auth.NewService(auth.NewPostgresStore(pool), 24*time.Hour)
	companySvc := company.NewService(company.NewPostgresStore(pool))
	postingSvc := jobposting.NewService(jobposting.NewPostgresStore(pool), companySvc, stubSource)
	appSvc := application.NewService(application.NewPostgresStore(pool), companySvc, postingSvc)
	savedSearchStore := savedsearch.NewPostgresStore(pool)
	savedSearchSvc := savedsearch.NewService(savedSearchStore)
	syncWorker := workersync.NewWorker(savedSearchStore, postingSvc)
	dashboardSvc := dashboard.NewService(
		dashboard.NewPostgresStore(pool),
		dashboard.WithClock(func() time.Time { return fixedNow }),
	)

	e := server.New(server.Dependencies{
		Pinger:        pool,
		Auth:          authSvc,
		Companies:     companySvc,
		JobPostings:   postingSvc,
		Applications:  appSvc,
		SavedSearches: savedSearchSvc,
		Syncer:        syncWorker,
		Dashboard:     dashboardSvc,
		StaticFS:      fstest.MapFS{},
	})

	// 1. Register Alice via HTTP and verify initial empty Dashboard.
	aliceCookie, aliceCSRF, aliceCSRFCookie := registerUserViaHTTP(t, e, "alice@example.com", "alice-secret-pass")

	initialDashReq := httptest.NewRequest(http.MethodGet, "/", nil)
	initialDashReq.AddCookie(aliceCookie)
	initialDashRec := httptest.NewRecorder()
	e.ServeHTTP(initialDashRec, initialDashReq)
	if initialDashRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on initial Dashboard, got %d", initialDashRec.Code)
	}
	initialBody := initialDashRec.Body.String()
	for _, want := range []string{
		"No upcoming follow-ups scheduled",
		"No Status History yet",
	} {
		if !strings.Contains(initialBody, want) {
			t.Errorf("expected initial Dashboard to contain %q", want)
		}
	}

	// 2. Create Company via HTTP.
	createCompanyRec := submitForm(e, http.MethodPost, "/companies", url.Values{
		"name":        {"Acme Robotics GmbH"},
		"ats_name":    {"Greenhouse"},
		"careers_url": {"https://boards.greenhouse.io/acme"},
		"notes":       {"Top target Go team in Berlin"},
		"_csrf":       {aliceCSRF},
	}, aliceCSRFCookie, aliceCookie)
	if createCompanyRec.Code != http.StatusSeeOther || !strings.HasPrefix(createCompanyRec.Header().Get("Location"), "/companies/") {
		t.Fatalf("expected 303 redirect to /companies/:id, got %d -> %q (body: %s)",
			createCompanyRec.Code, createCompanyRec.Header().Get("Location"), createCompanyRec.Body.String())
	}
	acmeID := strings.TrimPrefix(createCompanyRec.Header().Get("Location"), "/companies/")

	// 3. Search external stubbed JobSource and import 2 Job Postings via HTTP.
	searchReq := httptest.NewRequest(http.MethodGet, "/search?q=Go", nil)
	searchReq.AddCookie(aliceCookie)
	searchRec := httptest.NewRecorder()
	e.ServeHTTP(searchRec, searchReq)
	if searchRec.Code != http.StatusOK || !strings.Contains(searchRec.Body.String(), "Senior Go Backend Engineer") {
		t.Fatalf("expected 200 with stubbed search result, got %d", searchRec.Code)
	}

	import1Rec := submitForm(e, http.MethodPost, "/search/import", url.Values{
		"external_id": {"stub-ref-go-1"},
		"_csrf":       {aliceCSRF},
	}, aliceCSRFCookie, aliceCookie)
	if import1Rec.Code != http.StatusSeeOther || !strings.HasPrefix(import1Rec.Header().Get("Location"), "/postings/") {
		t.Fatalf("expected 303 redirect to /postings/:id on import 1, got %d -> %q (body: %s)",
			import1Rec.Code, import1Rec.Header().Get("Location"), import1Rec.Body.String())
	}
	posting1ID := strings.TrimPrefix(import1Rec.Header().Get("Location"), "/postings/")

	import2Rec := submitForm(e, http.MethodPost, "/search/import", url.Values{
		"external_id": {"stub-ref-inbox-2"},
		"_csrf":       {aliceCSRF},
	}, aliceCSRFCookie, aliceCookie)
	if import2Rec.Code != http.StatusSeeOther || !strings.HasPrefix(import2Rec.Header().Get("Location"), "/postings/") {
		t.Fatalf("expected 303 redirect to /postings/:id on import 2, got %d -> %q",
			import2Rec.Code, import2Rec.Header().Get("Location"))
	}

	// Verify Inbox contains the imported Job Postings before creating an Application.
	inboxReq := httptest.NewRequest(http.MethodGet, "/postings?status=new", nil)
	inboxReq.AddCookie(aliceCookie)
	inboxRec := httptest.NewRecorder()
	e.ServeHTTP(inboxRec, inboxReq)
	if inboxRec.Code != http.StatusOK || len(postingHrefPattern.FindAllString(inboxRec.Body.String(), -1)) < 2 {
		t.Fatalf("expected 2 New Job Postings in Inbox, got status %d", inboxRec.Code)
	}

	// 4. Create Application from Posting 1 (promotes Posting 1 from New -> Saved, leaving 1 New posting in Inbox).
	createApp1Rec := submitForm(e, http.MethodPost, "/applications", url.Values{
		"job_posting_id": {posting1ID},
		"role_title":     {"Senior Go Backend Engineer"},
		"stage":          {"wishlist"},
		"status_note":    {"Imported from Live Search"},
		"next_step_at":   {tomorrowStr},
		"notes":          {"Strong fit for Go backend"},
		"_csrf":          {aliceCSRF},
	}, aliceCSRFCookie, aliceCookie)
	if createApp1Rec.Code != http.StatusSeeOther || !strings.HasPrefix(createApp1Rec.Header().Get("Location"), "/applications/") {
		t.Fatalf("expected 303 redirect to /applications/:id, got %d -> %q (body: %s)",
			createApp1Rec.Code, createApp1Rec.Header().Get("Location"), createApp1Rec.Body.String())
	}
	app1ID := strings.TrimPrefix(createApp1Rec.Header().Get("Location"), "/applications/")

	// 5. Advance Application 1 stage Wishlist -> Applied -> Interviewing via HTTP.
	stage1Rec := submitForm(e, http.MethodPost, "/applications/"+app1ID+"/stage", url.Values{
		"stage": {"applied"},
		"note":  {"Submitted tailored Go resume"},
		"_csrf": {aliceCSRF},
	}, aliceCSRFCookie, aliceCookie)
	if stage1Rec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 on stage transition to applied, got %d", stage1Rec.Code)
	}

	stage2Rec := submitForm(e, http.MethodPost, "/applications/"+app1ID+"/stage", url.Values{
		"stage": {"interviewing"},
		"note":  {"Technical deep-dive scheduled"},
		"_csrf": {aliceCSRF},
	}, aliceCSRFCookie, aliceCookie)
	if stage2Rec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 on stage transition to interviewing, got %d", stage2Rec.Code)
	}

	// 6. Create additional Applications to verify SQL filtering & ordering on Dashboard:
	// - Active Applied Application with follow-up TODAY (must appear BEFORE tomorrow's follow-up)
	createTodayAppRec := submitForm(e, http.MethodPost, "/applications", url.Values{
		"company_id":   {acmeID},
		"role_title":   {"Distributed Systems Engineer"},
		"stage":        {"applied"},
		"next_step_at": {todayStr},
		"status_note":  {"Direct recruiter outreach"},
		"_csrf":        {aliceCSRF},
	}, aliceCSRFCookie, aliceCookie)
	if createTodayAppRec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 creating today follow-up app, got %d", createTodayAppRec.Code)
	}

	// - Active Applied Application with PAST follow-up (yesterday) — must be excluded from Upcoming Follow-Ups
	createPastAppRec := submitForm(e, http.MethodPost, "/applications", url.Values{
		"company_id":   {acmeID},
		"role_title":   {"Legacy Follow-Up Role"},
		"stage":        {"applied"},
		"next_step_at": {yesterdayStr},
		"_csrf":        {aliceCSRF},
	}, aliceCSRFCookie, aliceCookie)
	if createPastAppRec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 creating past follow-up app, got %d", createPastAppRec.Code)
	}

	// - Closed Rejected Application with FUTURE follow-up — must be excluded from Upcoming Follow-Ups
	createClosedAppRec := submitForm(e, http.MethodPost, "/applications", url.Values{
		"company_id":   {acmeID},
		"role_title":   {"Closed Pipeline Role"},
		"stage":        {"rejected"},
		"next_step_at": {nextWeekStr},
		"_csrf":        {aliceCSRF},
	}, aliceCSRFCookie, aliceCookie)
	if createClosedAppRec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 creating closed app, got %d", createClosedAppRec.Code)
	}

	// 7. Verify Alice's Dashboard on GET /.
	dashReq := httptest.NewRequest(http.MethodGet, "/", nil)
	dashReq.AddCookie(aliceCookie)
	dashRec := httptest.NewRecorder()
	e.ServeHTTP(dashRec, dashReq)
	if dashRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on authenticated Dashboard, got %d", dashRec.Code)
	}
	dashBody := dashRec.Body.String()

	assertElementText(t, dashBody, "dashboard-new-postings-count", "1")
	assertElementText(t, dashBody, "dashboard-total-applications-count", "4")
	assertElementText(t, dashBody, "dashboard-stage-count-wishlist", "0")
	assertElementText(t, dashBody, "dashboard-stage-count-applied", "2")
	assertElementText(t, dashBody, "dashboard-stage-count-interviewing", "1")
	assertElementText(t, dashBody, "dashboard-stage-count-offer", "0")
	assertElementText(t, dashBody, "dashboard-stage-count-rejected", "1")
	assertElementText(t, dashBody, "dashboard-stage-count-withdrawn", "0")
	assertElementText(t, dashBody, "dashboard-stage-count-ghosted", "0")

	// Upcoming follow-ups: todayStr (Distributed Systems Engineer) before tomorrowStr (Senior Go Backend Engineer),
	// while yesterdayStr and nextWeekStr (Rejected) are excluded.
	todayIdx := strings.Index(dashBody, todayStr)
	tomorrowIdx := strings.Index(dashBody, tomorrowStr)
	if todayIdx == -1 || tomorrowIdx == -1 {
		t.Fatalf("expected both %s and %s in Dashboard upcoming follow-ups", todayStr, tomorrowStr)
	}
	if todayIdx >= tomorrowIdx {
		t.Errorf("expected today's follow-up (%s) ordered before tomorrow's (%s)", todayStr, tomorrowStr)
	}
	if strings.Contains(dashBody, yesterdayStr) {
		t.Errorf("expected past follow-up date %s to be excluded from Dashboard", yesterdayStr)
	}
	if strings.Contains(dashBody, nextWeekStr) {
		t.Errorf("expected closed Rejected application follow-up date %s to be excluded from Dashboard", nextWeekStr)
	}

	// Recent Status History: newest transitions appear before older ones.
	newestIdx := strings.Index(dashBody, "Technical deep-dive scheduled")
	olderIdx := strings.Index(dashBody, "Imported from Live Search")
	if newestIdx == -1 || olderIdx == -1 {
		t.Fatalf("expected recent Status History notes in Dashboard")
	}
	if newestIdx >= olderIdx {
		t.Errorf("expected newer Status History entry before older entry")
	}

	// 8. Verify per-User isolation on Dashboard: Bob sees an isolated empty Dashboard.
	bobCookie, _, _ := registerUserViaHTTP(t, e, "bob@example.com", "bob-secret-pass")
	bobDashReq := httptest.NewRequest(http.MethodGet, "/", nil)
	bobDashReq.AddCookie(bobCookie)
	bobDashRec := httptest.NewRecorder()
	e.ServeHTTP(bobDashRec, bobDashReq)
	if bobDashRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on Bob's Dashboard, got %d", bobDashRec.Code)
	}
	bobBody := bobDashRec.Body.String()
	assertElementText(t, bobBody, "dashboard-new-postings-count", "0")
	assertElementText(t, bobBody, "dashboard-total-applications-count", "0")
	for _, forbidden := range []string{
		"Acme Robotics GmbH",
		"Senior Go Backend Engineer",
		"Technical deep-dive scheduled",
	} {
		if strings.Contains(bobBody, forbidden) {
			t.Errorf("Bob's Dashboard leaked Alice's data: %q", forbidden)
		}
	}
}

func assertElementText(t *testing.T, html, id, want string) {
	t.Helper()
	pattern := regexp.MustCompile(`id="` + regexp.QuoteMeta(id) + `"[^>]*>\s*([^<\s]+)\s*<`)
	m := pattern.FindStringSubmatch(html)
	if len(m) != 2 {
		t.Fatalf("element id=%q not found in HTML", id)
	}
	if m[1] != want {
		t.Errorf("element id=%q text = %q, want %q", id, m[1], want)
	}
}
