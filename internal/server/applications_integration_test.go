//go:build integration

package server_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/zoranstankovic/gohunt/internal/application"
	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/db"
	"github.com/zoranstankovic/gohunt/internal/jobposting"
	"github.com/zoranstankovic/gohunt/internal/server"
)

func TestApplications_TransactionalPipelineUnsolicitedUniquenessAndIsolation_Integration(t *testing.T) {
	ctx := context.Background()

	pgContainer, err := postgres.Run(ctx,
		"postgres:17-alpine",
		postgres.WithDatabase("gohunt_applications_test"),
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

	authSvc := auth.NewService(auth.NewPostgresStore(pool), 24*time.Hour)
	companySvc := company.NewService(company.NewPostgresStore(pool))
	postingSvc := jobposting.NewService(jobposting.NewPostgresStore(pool), companySvc, nil)
	appStore := application.NewPostgresStore(pool)
	appSvc := application.NewService(appStore, companySvc, postingSvc)

	e := server.New(server.Dependencies{
		Pinger:       pool,
		Auth:         authSvc,
		Companies:    companySvc,
		JobPostings:  postingSvc,
		Applications: appSvc,
		StaticFS:     fstest.MapFS{},
	})

	alice, aliceSession, err := authSvc.Register(ctx, "alice@example.com", "alice-secret-pass")
	if err != nil {
		t.Fatalf("register alice: %v", err)
	}
	aliceCookie := &http.Cookie{Name: server.SessionCookieName, Value: aliceSession.Token}

	bob, bobSession, err := authSvc.Register(ctx, "bob@example.com", "bob-secret-pass")
	if err != nil {
		t.Fatalf("register bob: %v", err)
	}
	bobCookie := &http.Cookie{Name: server.SessionCookieName, Value: bobSession.Token}

	// Seed Company and New Job Posting for Alice.
	acme, err := companySvc.Create(ctx, alice.ID, company.Input{
		Name:    "Acme Robotics GmbH",
		ATSName: "Greenhouse",
	})
	if err != nil {
		t.Fatalf("create acme: %v", err)
	}
	posting, err := postingSvc.CreateManual(ctx, alice.ID, jobposting.ManualInput{
		CompanyID:   acme.ID,
		Title:       "Senior Go Backend Engineer (100%_Remote)",
		Location:    "Berlin",
		ExternalURL: "https://boards.greenhouse.io/acme/jobs/42",
		Description: "Preserved full description snapshot for Acme Robotics Senior Go Backend Engineer.",
	})
	if err != nil {
		t.Fatalf("create posting: %v", err)
	}
	if posting.TriageStatus != jobposting.StatusNew {
		t.Fatalf("expected new posting to start in New triage, got %q", posting.TriageStatus)
	}

	// Fetch CSRF token from GET /applications/new?job_posting_id=...
	newFromPostingReq := httptest.NewRequest(http.MethodGet, "/applications/new?job_posting_id="+posting.ID, nil)
	newFromPostingReq.AddCookie(aliceCookie)
	newFromPostingRec := httptest.NewRecorder()
	e.ServeHTTP(newFromPostingRec, newFromPostingReq)
	if newFromPostingRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /applications/new?job_posting_id=..., got %d", newFromPostingRec.Code)
	}
	csrfToken, csrfCookie := extractCSRF(t, newFromPostingRec)

	// 1. Create Application from Job Posting via HTTP -> records initial Status History & promotes New posting to Saved.
	createFromPostingRec := submitForm(e, http.MethodPost, "/applications", url.Values{
		"job_posting_id": {posting.ID},
		"role_title":     {posting.Title},
		"stage":          {"wishlist"},
		"status_note":    {"Added from Inbox"},
		"notes":          {"Strong fit for Go + Postgres"},
		"_csrf":          {csrfToken},
	}, csrfCookie, aliceCookie)
	if createFromPostingRec.Code != http.StatusSeeOther || !strings.HasPrefix(createFromPostingRec.Header().Get("Location"), "/applications/") {
		t.Fatalf("expected 303 redirect to /applications/:id, got %d -> %q (body: %s)",
			createFromPostingRec.Code, createFromPostingRec.Header().Get("Location"), createFromPostingRec.Body.String())
	}
	postingAppPath := createFromPostingRec.Header().Get("Location")
	postingAppID := strings.TrimPrefix(postingAppPath, "/applications/")

	// Verify Job Posting triage was atomically promoted to Saved in Postgres.
	promotedPosting, err := postingSvc.Get(ctx, alice.ID, posting.ID)
	if err != nil {
		t.Fatalf("get posting after application create: %v", err)
	}
	if promotedPosting.TriageStatus != jobposting.StatusSaved {
		t.Errorf("expected Job Posting triage promoted from New to Saved, got %q", promotedPosting.TriageStatus)
	}

	// 2. Duplicate Application for the same (user_id, job_posting_id) is blocked by Postgres partial unique index.
	dupHTTPRec := submitForm(e, http.MethodPost, "/applications", url.Values{
		"job_posting_id": {posting.ID},
		"role_title":     {"Duplicate Attempt"},
		"stage":          {"applied"},
		"_csrf":          {csrfToken},
	}, csrfCookie, aliceCookie)
	if dupHTTPRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for duplicate Job Posting Application, got %d", dupHTTPRec.Code)
	}
	// Also verify directly at PostgresStore boundary.
	_, dupStoreErr := appStore.Create(ctx, alice.ID, application.CreateRecord{
		CompanyID:    acme.ID,
		CompanyName:  acme.Name,
		JobPostingID: posting.ID,
		RoleTitle:    "Direct Store Duplicate",
		Stage:        application.StageApplied,
	})
	if !errors.Is(dupStoreErr, application.ErrDuplicateJobPosting) {
		t.Errorf("expected ErrDuplicateJobPosting from Postgres partial unique index, got %v", dupStoreErr)
	}

	// 3. Multiple unsolicited Applications (job_posting_id IS NULL) for the SAME Company are allowed.
	unsolicited1Rec := submitForm(e, http.MethodPost, "/applications", url.Values{
		"company_id":   {acme.ID},
		"role_title":   {"Staff Infrastructure Engineer"},
		"stage":        {"applied"},
		"next_step_at": {"2026-12-08"},
		"notes":        {"Direct outreach to VP Engineering"},
		"_csrf":        {csrfToken},
	}, csrfCookie, aliceCookie)
	if unsolicited1Rec.Code != http.StatusSeeOther || !strings.HasPrefix(unsolicited1Rec.Header().Get("Location"), "/applications/") {
		t.Fatalf("expected 303 for unsolicited app 1, got %d -> %q", unsolicited1Rec.Code, unsolicited1Rec.Header().Get("Location"))
	}
	unsolicited2Rec := submitForm(e, http.MethodPost, "/applications", url.Values{
		"company_id": {acme.ID},
		"role_title": {"Principal Distributed Systems Architect"},
		"stage":      {"wishlist"},
		"_csrf":      {csrfToken},
	}, csrfCookie, aliceCookie)
	if unsolicited2Rec.Code != http.StatusSeeOther || !strings.HasPrefix(unsolicited2Rec.Header().Get("Location"), "/applications/") {
		t.Fatalf("expected 303 for unsolicited app 2 (same Company), got %d -> %q", unsolicited2Rec.Code, unsolicited2Rec.Header().Get("Location"))
	}

	// 4. Transactional free stage transitions atomically update stage and append chronological Status History rows.
	// Jump non-linearly: Wishlist -> Offer -> Applied -> Interviewing -> Rejected -> Withdrawn -> Ghosted.
	rowSwitchRec := submitHTMXForm(e, http.MethodPost, "/applications/"+postingAppID+"/stage", "application-row-"+postingAppID, url.Values{
		"stage":         {"applied"},
		"source":        {"row"},
		"current_stage": {""},
		"_csrf":         {csrfToken},
	}, csrfCookie, aliceCookie)
	if rowSwitchRec.Code != http.StatusOK || !strings.Contains(rowSwitchRec.Body.String(), `id="stage-count-applied"`) {
		t.Fatalf("expected 200 with OOB stage counts on inline row stage switch, got %d", rowSwitchRec.Code)
	}

	detailSwitchRec := submitHTMXForm(e, http.MethodPost, "/applications/"+postingAppID+"/stage", "application-detail-stage-section", url.Values{
		"stage":  {"offer"},
		"note":   {"Received written offer package"},
		"source": {"detail"},
		"_csrf":  {csrfToken},
	}, csrfCookie, aliceCookie)
	if detailSwitchRec.Code != http.StatusOK || !strings.Contains(detailSwitchRec.Body.String(), "Received written offer package") {
		t.Fatalf("expected 200 with Status History OOB update on detail stage switch, got %d", detailSwitchRec.Code)
	}

	if _, _, err := appSvc.TransitionStage(ctx, alice.ID, postingAppID, application.StageInterviewing, "Extra team match call"); err != nil {
		t.Fatalf("TransitionStage Offer -> Interviewing failed: %v", err)
	}

	// Same-stage submission is a no-op and must not append a spurious Interviewing -> Interviewing Status History row.
	if _, sameEntry, err := appSvc.TransitionStage(ctx, alice.ID, postingAppID, application.StageInterviewing, "Should not log"); err != nil {
		t.Fatalf("same-stage TransitionStage failed: %v", err)
	} else if sameEntry.ID != "" {
		t.Errorf("expected no-op StatusHistoryEntry on same-stage transition, got %+v", sameEntry)
	}

	// Verify multi-statement transaction rollback atomicity: if inserting Status History fails,
	// applications.stage must roll back cleanly instead of committing a partial update.
	if _, err := pool.Exec(ctx, `
		CREATE OR REPLACE FUNCTION fail_status_history_for_rollback_test() RETURNS trigger AS $$
		BEGIN
			IF NEW.note = 'FORCE_TX_ROLLBACK' THEN
				RAISE EXCEPTION 'simulated status history insert failure';
			END IF;
			RETURN NEW;
		END;
		$$ LANGUAGE plpgsql;
		CREATE TRIGGER trg_fail_status_history_rollback
		BEFORE INSERT ON application_status_history
		FOR EACH ROW EXECUTE FUNCTION fail_status_history_for_rollback_test();
	`); err != nil {
		t.Fatalf("install rollback test trigger: %v", err)
	}
	if _, _, err := appSvc.TransitionStage(ctx, alice.ID, postingAppID, application.StageRejected, "FORCE_TX_ROLLBACK"); err == nil {
		t.Fatalf("expected error from simulated status history failure")
	}
	if _, err := pool.Exec(ctx, `
		DROP TRIGGER IF EXISTS trg_fail_status_history_rollback ON application_status_history;
		DROP FUNCTION IF EXISTS fail_status_history_for_rollback_test();
	`); err != nil {
		t.Fatalf("cleanup rollback test trigger: %v", err)
	}

	// Verify atomic persisted stage (still Interviewing after rollback) and 4 chronological Status History rows.
	detail, err := appSvc.Get(ctx, alice.ID, postingAppID)
	if err != nil {
		t.Fatalf("Get Application detail failed: %v", err)
	}
	if detail.Application.Stage != application.StageInterviewing {
		t.Errorf("expected stage Interviewing (rolled back from failed Rejected tx), got %q", detail.Application.Stage)
	}
	if detail.JobPosting == nil || detail.JobPosting.Description != "Preserved full description snapshot for Acme Robotics Senior Go Backend Engineer." {
		t.Errorf("expected preserved Job Posting description in Postgres Detail, got %+v", detail.JobPosting)
	}
	if len(detail.History) != 4 {
		t.Fatalf("expected 4 chronological Status History entries, got %d: %+v", len(detail.History), detail.History)
	}
	wantHistory := []struct {
		from application.Stage
		to   application.Stage
		note string
	}{
		{"", application.StageWishlist, "Added from Inbox"},
		{application.StageWishlist, application.StageApplied, ""},
		{application.StageApplied, application.StageOffer, "Received written offer package"},
		{application.StageOffer, application.StageInterviewing, "Extra team match call"},
	}
	for i, want := range wantHistory {
		got := detail.History[i]
		if got.FromStage != want.from || got.ToStage != want.to || got.Note != want.note {
			t.Errorf("history[%d] = (%q -> %q, %q), want (%q -> %q, %q)", i, got.FromStage, got.ToStage, got.Note, want.from, want.to, want.note)
		}
	}

	// 5. Update details (applied_at, next_step_at, notes) and verify full detail page renders preserved description + timeline.
	updateRec := submitHTMXForm(e, http.MethodPost, "/applications/"+postingAppID, "application-details-form", url.Values{
		"applied_at":   {"2026-11-25"},
		"next_step_at": {"2026-12-09"},
		"notes":        {"Updated notes after team match"},
		"_csrf":        {csrfToken},
	}, csrfCookie, aliceCookie)
	if updateRec.Code != http.StatusOK || !strings.Contains(updateRec.Body.String(), "Saved Application details.") {
		t.Fatalf("expected 200 on HTMX details update, got %d", updateRec.Code)
	}

	detailReq := httptest.NewRequest(http.MethodGet, postingAppPath, nil)
	detailReq.AddCookie(aliceCookie)
	detailRec := httptest.NewRecorder()
	e.ServeHTTP(detailRec, detailReq)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET %s, got %d", postingAppPath, detailRec.Code)
	}
	detailBody := detailRec.Body.String()
	for _, want := range []string{
		"Preserved full description snapshot for Acme Robotics Senior Go Backend Engineer.",
		"Added from Inbox",
		"Received written offer package",
		"Extra team match call",
		"Updated notes after team match",
		"2026-11-25",
		"2026-12-09",
	} {
		if !strings.Contains(detailBody, want) {
			t.Errorf("expected %q on Application detail page", want)
		}
	}

	// 6. LIKE-escaped search & stage filtering in Postgres.
	escapedSearch, err := appSvc.List(ctx, alice.ID, application.ListFilter{
		Stage: application.StageInterviewing,
		Query: "100%_",
	})
	if err != nil {
		t.Fatalf("List with escaped LIKE query failed: %v", err)
	}
	if len(escapedSearch.Applications) != 1 || escapedSearch.Applications[0].ID != postingAppID {
		t.Errorf("expected exact LIKE-escaped match [postingAppID], got %+v", escapedSearch.Applications)
	}

	// 7. Company detail page lists all 3 linked Applications for Acme Robotics GmbH.
	companyReq := httptest.NewRequest(http.MethodGet, "/companies/"+acme.ID, nil)
	companyReq.AddCookie(aliceCookie)
	companyRec := httptest.NewRecorder()
	e.ServeHTTP(companyRec, companyReq)
	if companyRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on Company detail page, got %d", companyRec.Code)
	}
	companyBody := companyRec.Body.String()
	for _, want := range []string{
		"Senior Go Backend Engineer (100%_Remote)",
		"Staff Infrastructure Engineer",
		"Principal Distributed Systems Architect",
	} {
		if !strings.Contains(companyBody, want) {
			t.Errorf("expected %q listed on Company detail page", want)
		}
	}

	// 8. Per-User isolation in Postgres: Bob cannot view, transition stage, or edit Alice's Application.
	bobDetailReq := httptest.NewRequest(http.MethodGet, postingAppPath, nil)
	bobDetailReq.AddCookie(bobCookie)
	bobDetailRec := httptest.NewRecorder()
	e.ServeHTTP(bobDetailRec, bobDetailReq)
	if bobDetailRec.Code != http.StatusNotFound {
		t.Errorf("expected 404 when Bob views Alice's Application, got %d", bobDetailRec.Code)
	}

	bobListReq := httptest.NewRequest(http.MethodGet, "/applications", nil)
	bobListReq.AddCookie(bobCookie)
	bobListRec := httptest.NewRecorder()
	e.ServeHTTP(bobListRec, bobListReq)
	if bobListRec.Code != http.StatusOK || strings.Contains(bobListRec.Body.String(), "Acme Robotics") {
		t.Errorf("Bob's Applications list must not expose Alice's Applications")
	}
	bobCSRFToken, bobCSRFCookie := extractCSRF(t, bobListRec)

	bobStageRec := submitHTMXForm(e, http.MethodPost, "/applications/"+postingAppID+"/stage", "application-detail-stage-section", url.Values{
		"stage":  {"rejected"},
		"source": {"detail"},
		"_csrf":  {bobCSRFToken},
	}, bobCSRFCookie, bobCookie)
	if bobStageRec.Code != http.StatusNotFound {
		t.Errorf("expected 404 when Bob attempts to transition Alice's Application stage, got %d", bobStageRec.Code)
	}

	// Confirm Alice's Application remained untouched in Postgres.
	stillInterviewing, err := appSvc.Get(ctx, alice.ID, postingAppID)
	if err != nil || stillInterviewing.Application.Stage != application.StageInterviewing || len(stillInterviewing.History) != 4 {
		t.Errorf("expected Alice's Application untouched after Bob's 404 attempt, got stage=%q histLen=%d err=%v",
			stillInterviewing.Application.Stage, len(stillInterviewing.History), err)
	}
	_ = bob
}
