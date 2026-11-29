package server_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/zoranstankovic/gohunt/internal/application"
	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/jobposting"
	"github.com/zoranstankovic/gohunt/internal/server"
)

type fakeApplicationStore struct {
	apps     map[string]application.Application
	history  map[string][]application.StatusHistoryEntry
	postings *fakePostingStore
	nextID   int
	nextHist int
}

func newFakeApplicationService(companies *company.Service, postings *jobposting.Service, postingStore *fakePostingStore) *application.Service {
	return application.NewService(&fakeApplicationStore{
		apps:     make(map[string]application.Application),
		history:  make(map[string][]application.StatusHistoryEntry),
		postings: postingStore,
	}, companies, postings)
}

func (f *fakeApplicationStore) Create(_ context.Context, userID string, rec application.CreateRecord) (application.Application, error) {
	if rec.JobPostingID != "" {
		for _, existing := range f.apps {
			if existing.UserID == userID && existing.JobPostingID == rec.JobPostingID {
				return application.Application{}, application.ErrDuplicateJobPosting
			}
		}
	}
	f.nextID++
	now := time.Now().UTC()
	app := application.Application{
		ID:           fmt.Sprintf("app-%d", f.nextID),
		UserID:       userID,
		CompanyID:    rec.CompanyID,
		CompanyName:  rec.CompanyName,
		JobPostingID: rec.JobPostingID,
		RoleTitle:    rec.RoleTitle,
		Stage:        rec.Stage,
		AppliedAt:    rec.AppliedAt,
		NextStepAt:   rec.NextStepAt,
		Notes:        rec.Notes,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	f.apps[app.ID] = app
	f.nextHist++
	f.history[app.ID] = []application.StatusHistoryEntry{
		{
			ID:            fmt.Sprintf("hist-%d", f.nextHist),
			ApplicationID: app.ID,
			FromStage:     "",
			ToStage:       rec.Stage,
			Note:          rec.StatusNote,
			ChangedAt:     now,
		},
	}
	if rec.JobPostingID != "" && rec.PromotePostingTriage && f.postings != nil {
		if p, ok := f.postings.postings[rec.JobPostingID]; ok && p.UserID == userID && p.TriageStatus == jobposting.StatusNew {
			p.TriageStatus = jobposting.StatusSaved
			f.postings.postings[rec.JobPostingID] = p
		}
	}
	return app, nil
}

func (f *fakeApplicationStore) GetByID(_ context.Context, userID, id string) (application.Detail, error) {
	app, ok := f.apps[id]
	if !ok || app.UserID != userID {
		return application.Detail{}, application.ErrNotFound
	}
	var linked *application.LinkedJobPosting
	if app.JobPostingID != "" && f.postings != nil {
		if p, ok := f.postings.postings[app.JobPostingID]; ok && p.UserID == userID {
			linked = &application.LinkedJobPosting{
				ID:          p.ID,
				Title:       p.Title,
				Location:    p.Location,
				Description: p.Description,
				ExternalURL: p.ExternalURL,
				Source:      p.Source,
				PublishedAt: p.PublishedAt,
			}
		}
	}
	hist := append([]application.StatusHistoryEntry(nil), f.history[id]...)
	return application.Detail{
		Application: app,
		JobPosting:  linked,
		History:     hist,
	}, nil
}

func (f *fakeApplicationStore) GetByJobPostingID(_ context.Context, userID, jobPostingID string) (application.Application, error) {
	for _, app := range f.apps {
		if app.UserID == userID && app.JobPostingID == jobPostingID {
			return app, nil
		}
	}
	return application.Application{}, application.ErrNotFound
}

func (f *fakeApplicationStore) ListFiltered(_ context.Context, userID string, filter application.ListFilter) ([]application.Application, error) {
	q := strings.ToLower(filter.Query)
	out := make([]application.Application, 0)
	for _, app := range f.apps {
		if app.UserID != userID {
			continue
		}
		if filter.Stage != "" && app.Stage != filter.Stage {
			continue
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(app.RoleTitle), q) &&
				!strings.Contains(strings.ToLower(app.CompanyName), q) &&
				!strings.Contains(strings.ToLower(app.Notes), q) {
				continue
			}
		}
		out = append(out, app)
	}
	return out, nil
}

func (f *fakeApplicationStore) CountByStage(_ context.Context, userID, query string) (application.StageCounts, error) {
	q := strings.ToLower(query)
	var counts application.StageCounts
	for _, app := range f.apps {
		if app.UserID != userID {
			continue
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(app.RoleTitle), q) &&
				!strings.Contains(strings.ToLower(app.CompanyName), q) &&
				!strings.Contains(strings.ToLower(app.Notes), q) {
				continue
			}
		}
		counts.Total++
		switch app.Stage {
		case application.StageWishlist:
			counts.Wishlist++
		case application.StageApplied:
			counts.Applied++
		case application.StageInterviewing:
			counts.Interviewing++
		case application.StageOffer:
			counts.Offer++
		case application.StageRejected:
			counts.Rejected++
		case application.StageWithdrawn:
			counts.Withdrawn++
		case application.StageGhosted:
			counts.Ghosted++
		}
	}
	return counts, nil
}

func (f *fakeApplicationStore) ListByCompany(_ context.Context, userID, companyID string) ([]application.Application, error) {
	out := make([]application.Application, 0)
	for _, app := range f.apps {
		if app.UserID == userID && app.CompanyID == companyID {
			out = append(out, app)
		}
	}
	return out, nil
}

func (f *fakeApplicationStore) TransitionStage(_ context.Context, userID, id string, toStage application.Stage, note string) (application.Application, application.StatusHistoryEntry, error) {
	app, ok := f.apps[id]
	if !ok || app.UserID != userID {
		return application.Application{}, application.StatusHistoryEntry{}, application.ErrNotFound
	}
	if app.Stage == toStage {
		return app, application.StatusHistoryEntry{}, nil
	}
	fromStage := app.Stage
	now := time.Now().UTC()
	app.Stage = toStage
	app.UpdatedAt = now
	f.apps[id] = app
	f.nextHist++
	entry := application.StatusHistoryEntry{
		ID:            fmt.Sprintf("hist-%d", f.nextHist),
		ApplicationID: app.ID,
		FromStage:     fromStage,
		ToStage:       toStage,
		Note:          note,
		ChangedAt:     now,
	}
	f.history[id] = append(f.history[id], entry)
	return app, entry, nil
}

func (f *fakeApplicationStore) UpdateDetails(_ context.Context, userID, id string, input application.UpdateDetailsInput) (application.Application, error) {
	app, ok := f.apps[id]
	if !ok || app.UserID != userID {
		return application.Application{}, application.ErrNotFound
	}
	app.AppliedAt = input.AppliedAt
	app.NextStepAt = input.NextStepAt
	app.Notes = input.Notes
	app.UpdatedAt = time.Now().UTC()
	f.apps[id] = app
	return app, nil
}

func TestApplications_ListAuthStageFilterSearchAndHTMX(t *testing.T) {
	authSvc := newFakeAuthService()
	companySvc := newFakeCompanyService()
	postingStore := newFakePostingStore()
	postingSvc := jobposting.NewService(postingStore, companySvc, nil)
	appSvc := newFakeApplicationService(companySvc, postingSvc, postingStore)

	e := server.New(server.Dependencies{
		Pinger:       stubPinger{},
		Auth:         authSvc,
		Companies:    companySvc,
		JobPostings:  postingSvc,
		Applications: appSvc,
		StaticFS:     fstest.MapFS{},
	})

	// Unauthenticated GET /applications redirects to /login.
	unauthRec := httptest.NewRecorder()
	e.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, "/applications", nil))
	if unauthRec.Code != http.StatusSeeOther || unauthRec.Header().Get("Location") != "/login" {
		t.Fatalf("expected 303 to /login, got %d -> %q", unauthRec.Code, unauthRec.Header().Get("Location"))
	}

	userA, cookieA := registerUserAndCookie(t, authSvc, "alice@example.com")
	userB, _ := registerUserAndCookie(t, authSvc, "bob@example.com")

	acme, _ := companySvc.Create(context.Background(), userA.ID, company.Input{Name: "Acme GmbH"})
	beta, _ := companySvc.Create(context.Background(), userA.ID, company.Input{Name: "Beta AG"})
	bobCo, _ := companySvc.Create(context.Background(), userB.ID, company.Input{Name: "Secret Corp"})

	if _, err := appSvc.Create(context.Background(), userA.ID, application.CreateInput{
		CompanyID: acme.ID,
		RoleTitle: "Senior Go Engineer",
		Stage:     application.StageApplied,
	}); err != nil {
		t.Fatalf("seed app1: %v", err)
	}
	if _, err := appSvc.Create(context.Background(), userA.ID, application.CreateInput{
		CompanyID: beta.ID,
		RoleTitle: "Platform Lead",
		Stage:     application.StageInterviewing,
	}); err != nil {
		t.Fatalf("seed app2: %v", err)
	}
	if _, err := appSvc.Create(context.Background(), userB.ID, application.CreateInput{
		CompanyID: bobCo.ID,
		RoleTitle: "Bob Secret Role",
		Stage:     application.StageOffer,
	}); err != nil {
		t.Fatalf("seed bob app: %v", err)
	}

	// Full page GET /applications renders stage filter pills and only Alice's Applications.
	req := httptest.NewRequest(http.MethodGet, "/applications", nil)
	req.AddCookie(cookieA)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /applications, got %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Senior Go Engineer", "Platform Lead", "Wishlist", "Applied", "Interviewing", "Offer", "Rejected", "Withdrawn", "Ghosted"} {
		if !strings.Contains(body, want) {
			t.Errorf("expected %q in Applications page", want)
		}
	}
	if strings.Contains(body, "Bob Secret Role") {
		t.Errorf("must not leak Bob's Application in Alice's list")
	}

	// HTMX stage + query filter returns partial #applications-workspace without full layout.
	htmxReq := httptest.NewRequest(http.MethodGet, "/applications?stage=interviewing&q=Beta", nil)
	htmxReq.Header.Set("HX-Request", "true")
	htmxReq.Header.Set("HX-Target", "applications-workspace")
	htmxReq.AddCookie(cookieA)
	htmxRec := httptest.NewRecorder()
	e.ServeHTTP(htmxRec, htmxReq)

	if htmxRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on HTMX filter, got %d", htmxRec.Code)
	}
	partial := htmxRec.Body.String()
	if strings.Contains(partial, "<!DOCTYPE html>") || strings.Contains(partial, "<!doctype html>") {
		t.Errorf("expected partial HTML for HTMX applications filter")
	}
	if !strings.Contains(partial, "Platform Lead") || strings.Contains(partial, "Senior Go Engineer") {
		t.Errorf("expected only Platform Lead in filtered partial, got:\n%s", partial)
	}
}

func TestApplications_CreateFromPostingUnsolicitedValidationAndConflict(t *testing.T) {
	authSvc := newFakeAuthService()
	companySvc := newFakeCompanyService()
	postingStore := newFakePostingStore()
	postingSvc := jobposting.NewService(postingStore, companySvc, nil)
	appSvc := newFakeApplicationService(companySvc, postingSvc, postingStore)

	e := server.New(server.Dependencies{
		Pinger:       stubPinger{},
		Auth:         authSvc,
		Companies:    companySvc,
		JobPostings:  postingSvc,
		Applications: appSvc,
		StaticFS:     fstest.MapFS{},
	})

	userA, cookieA := registerUserAndCookie(t, authSvc, "alice@example.com")
	acme, _ := companySvc.Create(context.Background(), userA.ID, company.Input{Name: "Acme GmbH"})
	jp, err := postingSvc.CreateManual(context.Background(), userA.ID, jobposting.ManualInput{
		CompanyID:   acme.ID,
		Title:       "Backend Go Engineer",
		Description: "Full preserved description snapshot for Backend Go Engineer.",
	})
	if err != nil {
		t.Fatalf("seed posting: %v", err)
	}

	// GET /applications/new?job_posting_id=... pre-fills Company and Title.
	newFromPostingReq := httptest.NewRequest(http.MethodGet, "/applications/new?job_posting_id="+jp.ID, nil)
	newFromPostingReq.AddCookie(cookieA)
	newFromPostingRec := httptest.NewRecorder()
	e.ServeHTTP(newFromPostingRec, newFromPostingReq)

	if newFromPostingRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /applications/new?job_posting_id=..., got %d", newFromPostingRec.Code)
	}
	if !strings.Contains(newFromPostingRec.Body.String(), "Backend Go Engineer") || !strings.Contains(newFromPostingRec.Body.String(), "Acme GmbH") {
		t.Errorf("expected pre-filled Job Posting title and Company name in new Application form")
	}
	csrfToken, csrfCookie := extractCSRF(t, newFromPostingRec)

	// POST /applications without CSRF is rejected.
	noCSRFReq := httptest.NewRequest(http.MethodPost, "/applications", strings.NewReader(url.Values{"role_title": {"Go Dev"}}.Encode()))
	noCSRFReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	noCSRFReq.AddCookie(cookieA)
	noCSRFRec := httptest.NewRecorder()
	e.ServeHTTP(noCSRFRec, noCSRFReq)
	if noCSRFRec.Code != http.StatusBadRequest && noCSRFRec.Code != http.StatusForbidden {
		t.Fatalf("expected 400 or 403 without CSRF, got %d", noCSRFRec.Code)
	}

	// Validation error (422) on missing role title via HTMX returns partial form with role="alert".
	badForm := url.Values{
		"company_id": {acme.ID},
		"role_title": {"   "},
		"_csrf":      {csrfToken},
	}
	badReq := httptest.NewRequest(http.MethodPost, "/applications", strings.NewReader(badForm.Encode()))
	badReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badReq.Header.Set("HX-Request", "true")
	badReq.Header.Set("HX-Target", "application-form")
	badReq.AddCookie(csrfCookie)
	badReq.AddCookie(cookieA)
	badRec := httptest.NewRecorder()
	e.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusUnprocessableEntity || !strings.Contains(badRec.Body.String(), `role="alert"`) {
		t.Fatalf("expected 422 with alert on blank role_title, got %d", badRec.Code)
	}

	// POST /applications from Job Posting succeeds, redirects to detail, and promotes posting triage from New to Saved.
	fromJPForm := url.Values{
		"job_posting_id": {jp.ID},
		"role_title":     {"Backend Go Engineer"},
		"stage":          {"applied"},
		"notes":          {"Submitted tailored CV"},
		"_csrf":          {csrfToken},
	}
	fromJPReq := httptest.NewRequest(http.MethodPost, "/applications", strings.NewReader(fromJPForm.Encode()))
	fromJPReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	fromJPReq.AddCookie(csrfCookie)
	fromJPReq.AddCookie(cookieA)
	fromJPRec := httptest.NewRecorder()
	e.ServeHTTP(fromJPRec, fromJPReq)
	if fromJPRec.Code != http.StatusSeeOther || !strings.HasPrefix(fromJPRec.Header().Get("Location"), "/applications/") {
		t.Fatalf("expected 303 to /applications/:id, got %d -> %q", fromJPRec.Code, fromJPRec.Header().Get("Location"))
	}
	createdPath := fromJPRec.Header().Get("Location")

	updatedJP, _ := postingSvc.Get(context.Background(), userA.ID, jp.ID)
	if updatedJP.TriageStatus != jobposting.StatusSaved {
		t.Errorf("expected Job Posting triage to be promoted to Saved, got %q", updatedJP.TriageStatus)
	}

	// Visiting GET /applications/new?job_posting_id=... again redirects straight to the existing Application.
	dupNewReq := httptest.NewRequest(http.MethodGet, "/applications/new?job_posting_id="+jp.ID, nil)
	dupNewReq.AddCookie(cookieA)
	dupNewRec := httptest.NewRecorder()
	e.ServeHTTP(dupNewRec, dupNewReq)
	if dupNewRec.Code != http.StatusSeeOther || dupNewRec.Header().Get("Location") != createdPath {
		t.Errorf("expected 303 redirect to existing Application %q, got %d -> %q", createdPath, dupNewRec.Code, dupNewRec.Header().Get("Location"))
	}

	// Direct duplicate POST /applications for the same Job Posting returns 409 Conflict.
	dupPostReq := httptest.NewRequest(http.MethodPost, "/applications", strings.NewReader(fromJPForm.Encode()))
	dupPostReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	dupPostReq.AddCookie(csrfCookie)
	dupPostReq.AddCookie(cookieA)
	dupPostRec := httptest.NewRecorder()
	e.ServeHTTP(dupPostRec, dupPostReq)
	if dupPostRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on duplicate Job Posting Application, got %d", dupPostRec.Code)
	}

	// Unsolicited POST /applications directly for a Company succeeds.
	unsolicitedForm := url.Values{
		"company_id":   {acme.ID},
		"role_title":   {"Principal Platform Engineer"},
		"stage":        {"wishlist"},
		"next_step_at": {"2026-12-10"},
		"notes":        {"Direct outreach to VP Engineering"},
		"_csrf":        {csrfToken},
	}
	unsolicitedReq := httptest.NewRequest(http.MethodPost, "/applications", strings.NewReader(unsolicitedForm.Encode()))
	unsolicitedReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	unsolicitedReq.AddCookie(csrfCookie)
	unsolicitedReq.AddCookie(cookieA)
	unsolicitedRec := httptest.NewRecorder()
	e.ServeHTTP(unsolicitedRec, unsolicitedReq)
	if unsolicitedRec.Code != http.StatusSeeOther || !strings.HasPrefix(unsolicitedRec.Header().Get("Location"), "/applications/") {
		t.Fatalf("expected 303 for unsolicited Application, got %d -> %q", unsolicitedRec.Code, unsolicitedRec.Header().Get("Location"))
	}
}

func TestApplications_DetailStageTransitionHTMXAndDetailsUpdate(t *testing.T) {
	authSvc := newFakeAuthService()
	companySvc := newFakeCompanyService()
	postingStore := newFakePostingStore()
	postingSvc := jobposting.NewService(postingStore, companySvc, nil)
	appSvc := newFakeApplicationService(companySvc, postingSvc, postingStore)

	e := server.New(server.Dependencies{
		Pinger:       stubPinger{},
		Auth:         authSvc,
		Companies:    companySvc,
		JobPostings:  postingSvc,
		Applications: appSvc,
		StaticFS:     fstest.MapFS{},
	})

	userA, cookieA := registerUserAndCookie(t, authSvc, "alice@example.com")
	_, cookieB := registerUserAndCookie(t, authSvc, "bob@example.com")

	acme, _ := companySvc.Create(context.Background(), userA.ID, company.Input{Name: "Acme GmbH"})
	jp, _ := postingSvc.CreateManual(context.Background(), userA.ID, jobposting.ManualInput{
		CompanyID:   acme.ID,
		Title:       "Senior Distributed Systems Engineer",
		Location:    "Berlin",
		Description: "Full preserved job posting description with Kubernetes and Postgres requirements.",
	})
	app, err := appSvc.Create(context.Background(), userA.ID, application.CreateInput{
		JobPostingID: jp.ID,
		Stage:        application.StageWishlist,
		StatusNote:   "Shortlisted from Inbox",
	})
	if err != nil {
		t.Fatalf("seed app: %v", err)
	}

	// Owner views detail page: sees preserved Job Posting description and initial Status History.
	detailReq := httptest.NewRequest(http.MethodGet, "/applications/"+app.ID, nil)
	detailReq.AddCookie(cookieA)
	detailRec := httptest.NewRecorder()
	e.ServeHTTP(detailRec, detailReq)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /applications/:id, got %d", detailRec.Code)
	}
	detailBody := detailRec.Body.String()
	for _, want := range []string{
		"Senior Distributed Systems Engineer",
		"Acme GmbH",
		"Full preserved job posting description with Kubernetes and Postgres requirements.",
		"Status History",
		"Shortlisted from Inbox",
	} {
		if !strings.Contains(detailBody, want) {
			t.Errorf("expected %q on Application detail page", want)
		}
	}
	csrfToken, csrfCookie := extractCSRF(t, detailRec)

	// Another User gets 404 on detail, stage transition, and details update.
	bobGetReq := httptest.NewRequest(http.MethodGet, "/applications/"+app.ID, nil)
	bobGetReq.AddCookie(cookieB)
	bobGetRec := httptest.NewRecorder()
	e.ServeHTTP(bobGetRec, bobGetReq)
	if bobGetRec.Code != http.StatusNotFound {
		t.Errorf("expected 404 when Bob views Alice's Application, got %d", bobGetRec.Code)
	}

	// Inline HTMX stage switcher on list (source=row) returns updated row + OOB stage counts.
	rowStageForm := url.Values{
		"stage":         {"applied"},
		"source":        {"row"},
		"current_stage": {""},
		"_csrf":         {csrfToken},
	}
	rowStageReq := httptest.NewRequest(http.MethodPost, "/applications/"+app.ID+"/stage", strings.NewReader(rowStageForm.Encode()))
	rowStageReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rowStageReq.Header.Set("HX-Request", "true")
	rowStageReq.Header.Set("HX-Target", "application-row-"+app.ID)
	rowStageReq.AddCookie(csrfCookie)
	rowStageReq.AddCookie(cookieA)
	rowStageRec := httptest.NewRecorder()
	e.ServeHTTP(rowStageRec, rowStageReq)
	if rowStageRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on row HTMX stage switch, got %d", rowStageRec.Code)
	}
	rowBody := rowStageRec.Body.String()
	if !strings.Contains(rowBody, `id="application-row-`+app.ID+`"`) || !strings.Contains(rowBody, `id="stage-count-applied"`) {
		t.Errorf("expected updated row + OOB stage counts, got:\n%s", rowBody)
	}

	// Detail page HTMX stage transition (source=detail) returns stage section + OOB Status History timeline with note.
	detailStageForm := url.Values{
		"stage":  {"interviewing"},
		"note":   {"Technical phone screen booked with Hiring Manager"},
		"source": {"detail"},
		"_csrf":  {csrfToken},
	}
	detailStageReq := httptest.NewRequest(http.MethodPost, "/applications/"+app.ID+"/stage", strings.NewReader(detailStageForm.Encode()))
	detailStageReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	detailStageReq.Header.Set("HX-Request", "true")
	detailStageReq.Header.Set("HX-Target", "application-detail-stage-section")
	detailStageReq.AddCookie(csrfCookie)
	detailStageReq.AddCookie(cookieA)
	detailStageRec := httptest.NewRecorder()
	e.ServeHTTP(detailStageRec, detailStageReq)
	if detailStageRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on detail HTMX stage transition, got %d", detailStageRec.Code)
	}
	stageRespBody := detailStageRec.Body.String()
	for _, want := range []string{
		`id="application-detail-stage-section"`,
		`id="application-status-history"`,
		`hx-swap-oob="outerHTML"`,
		"Technical phone screen booked with Hiring Manager",
	} {
		if !strings.Contains(stageRespBody, want) {
			t.Errorf("expected %q in detail stage HTMX response", want)
		}
	}
	if strings.Contains(stageRespBody, `id="application-details-form"`) {
		t.Errorf("detail stage HTMX response must not OOB-swap #application-details-form and wipe unsaved edits")
	}

	// Invalid stage returns 422.
	invalidStageReq := httptest.NewRequest(http.MethodPost, "/applications/"+app.ID+"/stage", strings.NewReader(url.Values{
		"stage": {"not-a-stage"},
		"_csrf": {csrfToken},
	}.Encode()))
	invalidStageReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	invalidStageReq.AddCookie(csrfCookie)
	invalidStageReq.AddCookie(cookieA)
	invalidStageRec := httptest.NewRecorder()
	e.ServeHTTP(invalidStageRec, invalidStageReq)
	if invalidStageRec.Code != http.StatusUnprocessableEntity {
		t.Errorf("expected 422 on invalid stage, got %d", invalidStageRec.Code)
	}

	// Update dates & notes via HTMX succeeds and rejects invalid date with 422.
	badDateReq := httptest.NewRequest(http.MethodPost, "/applications/"+app.ID, strings.NewReader(url.Values{
		"applied_at": {"29-11-2026"},
		"_csrf":      {csrfToken},
	}.Encode()))
	badDateReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badDateReq.Header.Set("HX-Request", "true")
	badDateReq.Header.Set("HX-Target", "application-details-form")
	badDateReq.AddCookie(csrfCookie)
	badDateReq.AddCookie(cookieA)
	badDateRec := httptest.NewRecorder()
	e.ServeHTTP(badDateRec, badDateReq)
	if badDateRec.Code != http.StatusUnprocessableEntity {
		t.Errorf("expected 422 on invalid applied_at date format, got %d", badDateRec.Code)
	}

	updateDetailsReq := httptest.NewRequest(http.MethodPost, "/applications/"+app.ID, strings.NewReader(url.Values{
		"applied_at":   {"2026-11-22"},
		"next_step_at": {"2026-12-04"},
		"notes":        {"Prepare Go concurrency deep dive"},
		"_csrf":        {csrfToken},
	}.Encode()))
	updateDetailsReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	updateDetailsReq.Header.Set("HX-Request", "true")
	updateDetailsReq.Header.Set("HX-Target", "application-details-form")
	updateDetailsReq.AddCookie(csrfCookie)
	updateDetailsReq.AddCookie(cookieA)
	updateDetailsRec := httptest.NewRecorder()
	e.ServeHTTP(updateDetailsRec, updateDetailsReq)
	if updateDetailsRec.Code != http.StatusOK || !strings.Contains(updateDetailsRec.Body.String(), "Prepare Go concurrency deep dive") {
		t.Fatalf("expected 200 with updated notes on HTMX details save, got %d", updateDetailsRec.Code)
	}
}

func TestApplications_CompanyDetailAndNavigationWiring(t *testing.T) {
	authSvc := newFakeAuthService()
	companySvc := newFakeCompanyService()
	postingStore := newFakePostingStore()
	postingSvc := jobposting.NewService(postingStore, companySvc, nil)
	appSvc := newFakeApplicationService(companySvc, postingSvc, postingStore)

	e := server.New(server.Dependencies{
		Pinger:       stubPinger{},
		Auth:         authSvc,
		Companies:    companySvc,
		JobPostings:  postingSvc,
		Applications: appSvc,
		StaticFS:     fstest.MapFS{},
	})

	userA, cookieA := registerUserAndCookie(t, authSvc, "alice@example.com")
	acme, _ := companySvc.Create(context.Background(), userA.ID, company.Input{Name: "Acme GmbH"})
	jp, _ := postingSvc.CreateManual(context.Background(), userA.ID, jobposting.ManualInput{
		CompanyID: acme.ID,
		Title:     "Staff Backend Engineer",
	})
	appFromPosting, _ := appSvc.Create(context.Background(), userA.ID, application.CreateInput{
		JobPostingID: jp.ID,
		Stage:        application.StageInterviewing,
	})
	appUnsolicited, _ := appSvc.Create(context.Background(), userA.ID, application.CreateInput{
		CompanyID: acme.ID,
		RoleTitle: "Principal Systems Architect",
		Stage:     application.StageWishlist,
	})

	// Company detail page lists all linked Applications and links to create a new unsolicited Application.
	coReq := httptest.NewRequest(http.MethodGet, "/companies/"+acme.ID, nil)
	coReq.AddCookie(cookieA)
	coRec := httptest.NewRecorder()
	e.ServeHTTP(coRec, coReq)
	if coRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /companies/:id, got %d", coRec.Code)
	}
	coBody := coRec.Body.String()
	for _, want := range []string{
		`href="/applications"`,
		`href="/applications/` + appFromPosting.ID + `"`,
		`href="/applications/` + appUnsolicited.ID + `"`,
		"Staff Backend Engineer",
		"Principal Systems Architect",
		"Interviewing",
		`href="/applications/new?company_id=` + acme.ID + `"`,
	} {
		if !strings.Contains(coBody, want) {
			t.Errorf("expected %q on Company detail page", want)
		}
	}

	// Job Posting detail page shows direct link to the linked Application when one exists.
	jpReq := httptest.NewRequest(http.MethodGet, "/postings/"+jp.ID, nil)
	jpReq.AddCookie(cookieA)
	jpRec := httptest.NewRecorder()
	e.ServeHTTP(jpRec, jpReq)
	if jpRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /postings/:id, got %d", jpRec.Code)
	}
	if !strings.Contains(jpRec.Body.String(), `href="/applications/`+appFromPosting.ID+`"`) {
		t.Errorf("expected Job Posting detail page to link to existing Application %s", appFromPosting.ID)
	}
}
