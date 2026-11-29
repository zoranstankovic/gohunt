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

	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/jobposting"
	"github.com/zoranstankovic/gohunt/internal/jobsource"
	"github.com/zoranstankovic/gohunt/internal/server"
)

type fakePostingStore struct {
	postings map[string]jobposting.JobPosting
	order    []string
	nextID   int
}

func newFakePostingStore() *fakePostingStore {
	return &fakePostingStore{
		postings: make(map[string]jobposting.JobPosting),
	}
}

func (f *fakePostingStore) Import(_ context.Context, userID string, rec jobposting.ImportRecord) (jobposting.JobPosting, bool, error) {
	for _, existing := range f.postings {
		if existing.UserID == userID && existing.Source == rec.Source && existing.ExternalID == rec.ExternalID {
			return existing, false, nil
		}
	}
	f.nextID++
	now := time.Now().UTC()
	p := jobposting.JobPosting{
		ID:           fmt.Sprintf("posting-%d", f.nextID),
		UserID:       userID,
		CompanyID:    rec.CompanyID,
		CompanyName:  rec.CompanyName,
		Source:       rec.Source,
		ExternalID:   rec.ExternalID,
		Title:        rec.Title,
		Location:     rec.Location,
		Description:  rec.Description,
		ExternalURL:  rec.ExternalURL,
		TriageStatus: jobposting.StatusNew,
		PublishedAt:  rec.PublishedAt,
		ImportedAt:   now,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	f.postings[p.ID] = p
	f.order = append([]string{p.ID}, f.order...)
	return p, true, nil
}

func (f *fakePostingStore) CreateManual(_ context.Context, userID string, rec jobposting.ManualRecord) (jobposting.JobPosting, error) {
	f.nextID++
	now := time.Now().UTC()
	p := jobposting.JobPosting{
		ID:           fmt.Sprintf("posting-%d", f.nextID),
		UserID:       userID,
		CompanyID:    rec.CompanyID,
		CompanyName:  rec.CompanyName,
		Source:       jobposting.SourceManual,
		Title:        rec.Title,
		Location:     rec.Location,
		Description:  rec.Description,
		ExternalURL:  rec.ExternalURL,
		TriageStatus: jobposting.StatusNew,
		PublishedAt:  rec.PublishedAt,
		ImportedAt:   now,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	f.postings[p.ID] = p
	f.order = append([]string{p.ID}, f.order...)
	return p, nil
}

func (f *fakePostingStore) GetByID(_ context.Context, userID, id string) (jobposting.JobPosting, error) {
	p, ok := f.postings[id]
	if !ok || p.UserID != userID {
		return jobposting.JobPosting{}, jobposting.ErrNotFound
	}
	return p, nil
}

func (f *fakePostingStore) GetByExternalID(_ context.Context, userID, source, externalID string) (jobposting.JobPosting, error) {
	for _, p := range f.postings {
		if p.UserID == userID && p.Source == source && p.ExternalID == externalID {
			return p, nil
		}
	}
	return jobposting.JobPosting{}, jobposting.ErrNotFound
}

func (f *fakePostingStore) ListByUser(_ context.Context, userID string) ([]jobposting.JobPosting, error) {
	var out []jobposting.JobPosting
	for _, id := range f.order {
		if p := f.postings[id]; p.UserID == userID {
			out = append(out, p)
		}
	}
	return out, nil
}

func (f *fakePostingStore) ListByCompany(_ context.Context, userID, companyID string) ([]jobposting.JobPosting, error) {
	var out []jobposting.JobPosting
	for _, id := range f.order {
		if p := f.postings[id]; p.UserID == userID && p.CompanyID == companyID {
			out = append(out, p)
		}
	}
	return out, nil
}

func matchesFakePostingFilter(p jobposting.JobPosting, userID, companyID, query string) bool {
	if p.UserID != userID {
		return false
	}
	if companyID != "" && p.CompanyID != companyID {
		return false
	}
	if query != "" {
		q := strings.ToLower(query)
		if !strings.Contains(strings.ToLower(p.Title), q) &&
			!strings.Contains(strings.ToLower(p.CompanyName), q) &&
			!strings.Contains(strings.ToLower(p.Location), q) &&
			!strings.Contains(strings.ToLower(p.Description), q) {
			return false
		}
	}
	return true
}

func (f *fakePostingStore) ListFiltered(_ context.Context, userID string, filter jobposting.ListFilter) ([]jobposting.JobPosting, error) {
	var matched []jobposting.JobPosting
	for _, id := range f.order {
		p := f.postings[id]
		if p.TriageStatus != filter.Status {
			continue
		}
		if matchesFakePostingFilter(p, userID, filter.CompanyID, filter.Query) {
			matched = append(matched, p)
		}
	}
	start := (filter.Page - 1) * filter.PageSize
	if start < 0 {
		start = 0
	}
	if start >= len(matched) {
		return []jobposting.JobPosting{}, nil
	}
	end := start + filter.PageSize
	if end > len(matched) {
		end = len(matched)
	}
	return matched[start:end], nil
}

func (f *fakePostingStore) CountByTriageStatus(_ context.Context, userID, companyID, query string) (jobposting.TriageCounts, error) {
	var counts jobposting.TriageCounts
	for _, id := range f.order {
		p := f.postings[id]
		if !matchesFakePostingFilter(p, userID, companyID, query) {
			continue
		}
		switch p.TriageStatus {
		case jobposting.StatusSaved:
			counts.Saved++
		case jobposting.StatusDismissed:
			counts.Dismissed++
		default:
			counts.New++
		}
	}
	return counts, nil
}

func (f *fakePostingStore) ListImportedExternalIDs(_ context.Context, userID, source string, externalIDs []string) (map[string]string, error) {
	want := make(map[string]struct{}, len(externalIDs))
	for _, id := range externalIDs {
		want[id] = struct{}{}
	}
	out := make(map[string]string)
	for _, p := range f.postings {
		if p.UserID == userID && p.Source == source {
			if _, ok := want[p.ExternalID]; ok {
				out[p.ExternalID] = p.ID
			}
		}
	}
	return out, nil
}

func (f *fakePostingStore) UpdateTriageStatus(_ context.Context, userID, id string, status jobposting.TriageStatus) (jobposting.JobPosting, error) {
	p, ok := f.postings[id]
	if !ok || p.UserID != userID {
		return jobposting.JobPosting{}, jobposting.ErrNotFound
	}
	p.TriageStatus = status
	p.UpdatedAt = time.Now().UTC()
	f.postings[id] = p
	return p, nil
}

type stubLiveJobSource struct {
	searchCalls  int
	lastParams   jobsource.SearchParams
	searchResult jobsource.SearchResult
	searchErr    error
	detailsByID  map[string]jobsource.ExternalPostingDetail
}

func (s *stubLiveJobSource) Name() string {
	return "arbeitsagentur"
}

func (s *stubLiveJobSource) Search(_ context.Context, params jobsource.SearchParams) (jobsource.SearchResult, error) {
	s.searchCalls++
	s.lastParams = params
	if s.searchErr != nil {
		return jobsource.SearchResult{}, s.searchErr
	}
	return s.searchResult, nil
}

func (s *stubLiveJobSource) GetDetails(_ context.Context, externalID string) (jobsource.ExternalPostingDetail, error) {
	d, ok := s.detailsByID[externalID]
	if !ok {
		return jobsource.ExternalPostingDetail{}, jobsource.ErrNotFound
	}
	return d, nil
}

func TestSearch_RequiresAuthQueriesJobSourceViaHTMXAndImportsIdempotently(t *testing.T) {
	authSvc := newFakeAuthService()
	companySvc := newFakeCompanyService()
	published := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	src := &stubLiveJobSource{
		searchResult: jobsource.SearchResult{
			Postings: []jobsource.ExternalPostingSummary{
				{
					ExternalID:           "10001-1004064225-S",
					Source:               "arbeitsagentur",
					Title:                "Backend-Softwareentwickler Python (m/w/d)",
					CompanyName:          "Nordlicht Energie GmbH",
					ExternalEmployerHash: "hash-nordlicht-1",
					Location:             "10115 Berlin",
					ExternalURL:          "https://www.arbeitsagentur.de/jobsuche/jobdetail/10001-1004064225-S",
					PublishedAt:          &published,
				},
			},
			TotalCount: 1,
			Page:       1,
			PageSize:   25,
		},
		detailsByID: map[string]jobsource.ExternalPostingDetail{
			"10001-1004064225-S": {
				ExternalPostingSummary: jobsource.ExternalPostingSummary{
					ExternalID:           "10001-1004064225-S",
					Source:               "arbeitsagentur",
					Title:                "Backend-Softwareentwickler Python (m/w/d)",
					CompanyName:          "Nordlicht Energie GmbH",
					ExternalEmployerHash: "hash-nordlicht-1",
					Location:             "10115 Berlin",
					ExternalURL:          "https://www.arbeitsagentur.de/jobsuche/jobdetail/10001-1004064225-S",
					PublishedAt:          &published,
				},
				Description: "Detailed full description snapshot from Agentur für Arbeit.",
			},
		},
	}
	postingSvc := jobposting.NewService(newFakePostingStore(), companySvc, src)

	e := server.New(server.Dependencies{
		Pinger:      stubPinger{},
		Auth:        authSvc,
		Companies:   companySvc,
		JobPostings: postingSvc,
		StaticFS:    fstest.MapFS{},
	})

	// Unauthenticated GET /search redirects to /login
	unauthRec := httptest.NewRecorder()
	e.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, "/search", nil))
	if unauthRec.Code != http.StatusSeeOther || unauthRec.Header().Get("Location") != "/login" {
		t.Fatalf("expected 303 to /login for unauthenticated /search, got %d", unauthRec.Code)
	}

	_, aliceCookie := registerUserAndCookie(t, authSvc, "alice@example.com")
	_, bobCookie := registerUserAndCookie(t, authSvc, "bob@example.com")

	// Initial GET /search renders search UI + loading indicator without calling external API
	pageReq := httptest.NewRequest(http.MethodGet, "/search", nil)
	pageReq.AddCookie(aliceCookie)
	pageRec := httptest.NewRecorder()
	e.ServeHTTP(pageRec, pageReq)
	if pageRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /search, got %d", pageRec.Code)
	}
	if src.searchCalls != 0 {
		t.Errorf("expected 0 external search calls on initial empty /search page, got %d", src.searchCalls)
	}
	pageBody := pageRec.Body.String()
	if !strings.Contains(pageBody, "<search") || !strings.Contains(pageBody, "loading-spinner") {
		t.Errorf("expected semantic <search> landmark and accessible loading-spinner on /search")
	}
	csrfToken, csrfCookie := extractCSRF(t, pageRec)

	// HTMX Live Search queries Agentur für Arbeit and returns partial results with Import button
	searchReq := httptest.NewRequest(http.MethodGet, "/search?q=Python&location=Berlin&radius=25&exclude_temp=true&submitted=1", nil)
	searchReq.Header.Set("HX-Request", "true")
	searchReq.Header.Set("HX-Target", "search-results")
	searchReq.AddCookie(aliceCookie)
	searchRec := httptest.NewRecorder()
	e.ServeHTTP(searchRec, searchReq)
	if searchRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on HTMX /search, got %d", searchRec.Code)
	}
	partial := searchRec.Body.String()
	if strings.Contains(partial, "<!DOCTYPE html>") || strings.Contains(partial, "<!doctype html>") {
		t.Errorf("expected partial HTML swap for HTMX search results")
	}
	if !strings.Contains(partial, "Backend-Softwareentwickler Python (m/w/d)") || !strings.Contains(partial, "Import") {
		t.Errorf("expected posting title and Import button in search results, got:\n%s", partial)
	}
	if src.lastParams.Query != "Python" || src.lastParams.Location != "Berlin" || src.lastParams.RadiusKm != 25 || src.lastParams.IncludeTempAgency == nil || *src.lastParams.IncludeTempAgency {
		t.Errorf("unexpected search params passed to JobSource: %+v", src.lastParams)
	}

	// POST /search/import without CSRF is rejected
	noCSRFReq := httptest.NewRequest(http.MethodPost, "/search/import", strings.NewReader(url.Values{"external_id": {"10001-1004064225-S"}}.Encode()))
	noCSRFReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	noCSRFReq.AddCookie(aliceCookie)
	noCSRFRec := httptest.NewRecorder()
	e.ServeHTTP(noCSRFRec, noCSRFReq)
	if noCSRFRec.Code != http.StatusBadRequest && noCSRFRec.Code != http.StatusForbidden {
		t.Fatalf("expected 400 or 403 without CSRF token on POST /search/import, got %d", noCSRFRec.Code)
	}

	// HTMX 1-click Import swaps action to "Imported" badge linking to the stored Job Posting
	importForm := url.Values{
		"external_id": {"10001-1004064225-S"},
		"_csrf":       {csrfToken},
	}
	importReq := httptest.NewRequest(http.MethodPost, "/search/import", strings.NewReader(importForm.Encode()))
	importReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	importReq.Header.Set("HX-Request", "true")
	importReq.AddCookie(csrfCookie)
	importReq.AddCookie(aliceCookie)
	importRec := httptest.NewRecorder()
	e.ServeHTTP(importRec, importReq)
	if importRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on HTMX POST /search/import, got %d (body: %s)", importRec.Code, importRec.Body.String())
	}
	importBody := importRec.Body.String()
	if !strings.Contains(importBody, "Imported") || !strings.Contains(importBody, "/postings/posting-1") {
		t.Errorf("expected Imported badge and posting link after HTMX import, got:\n%s", importBody)
	}

	// Subsequent search for Alice shows "Imported" badge; Bob still sees "Import" button
	aliceReSearch := httptest.NewRequest(http.MethodGet, "/search?q=Python&submitted=1", nil)
	aliceReSearch.Header.Set("HX-Request", "true")
	aliceReSearch.Header.Set("HX-Target", "search-results")
	aliceReSearch.AddCookie(aliceCookie)
	aliceReRec := httptest.NewRecorder()
	e.ServeHTTP(aliceReRec, aliceReSearch)
	if !strings.Contains(aliceReRec.Body.String(), "Imported") {
		t.Errorf("expected Imported badge on repeat search for Alice")
	}

	bobSearch := httptest.NewRequest(http.MethodGet, "/search?q=Python&submitted=1", nil)
	bobSearch.Header.Set("HX-Request", "true")
	bobSearch.Header.Set("HX-Target", "search-results")
	bobSearch.AddCookie(bobCookie)
	bobSearchRec := httptest.NewRecorder()
	e.ServeHTTP(bobSearchRec, bobSearch)
	if strings.Contains(bobSearchRec.Body.String(), "Imported") {
		t.Errorf("Bob must not see Alice's Imported badge")
	}

	// Non-HTMX import error renders SearchPage with 422 and accessible role="alert" instead of silently redirecting
	missingImportForm := url.Values{
		"external_id": {"does-not-exist"},
		"_csrf":       {csrfToken},
	}
	missingImportReq := httptest.NewRequest(http.MethodPost, "/search/import", strings.NewReader(missingImportForm.Encode()))
	missingImportReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	missingImportReq.AddCookie(csrfCookie)
	missingImportReq.AddCookie(aliceCookie)
	missingImportRec := httptest.NewRecorder()
	e.ServeHTTP(missingImportRec, missingImportReq)
	if missingImportRec.Code != http.StatusUnprocessableEntity || !strings.Contains(missingImportRec.Body.String(), `role="alert"`) {
		t.Errorf("expected 422 with role=alert on non-HTMX import error, got %d", missingImportRec.Code)
	}
}

func TestJobPostings_ManualEntryDetailCompanyListingAndIsolation(t *testing.T) {
	authSvc := newFakeAuthService()
	companySvc := newFakeCompanyService()
	postingSvc := jobposting.NewService(newFakePostingStore(), companySvc, nil)

	e := server.New(server.Dependencies{
		Pinger:      stubPinger{},
		Auth:        authSvc,
		Companies:   companySvc,
		JobPostings: postingSvc,
		StaticFS:    fstest.MapFS{},
	})

	alice, aliceCookie := registerUserAndCookie(t, authSvc, "alice@example.com")
	_, bobCookie := registerUserAndCookie(t, authSvc, "bob@example.com")

	acme, err := companySvc.Create(context.Background(), alice.ID, company.Input{Name: "Acme GmbH"})
	if err != nil {
		t.Fatalf("seed acme: %v", err)
	}

	// GET /postings/new renders form with Alice's Company option
	newReq := httptest.NewRequest(http.MethodGet, "/postings/new?company_id="+acme.ID, nil)
	newReq.AddCookie(aliceCookie)
	newRec := httptest.NewRecorder()
	e.ServeHTTP(newRec, newReq)
	if newRec.Code != http.StatusOK || !strings.Contains(newRec.Body.String(), "Acme GmbH") {
		t.Fatalf("expected 200 on GET /postings/new with Acme GmbH option, got %d", newRec.Code)
	}
	csrfToken, csrfCookie := extractCSRF(t, newRec)

	// Invalid manual submission via HTMX returns 422 partial form with role="alert"
	badForm := url.Values{
		"company_id": {acme.ID},
		"title":      {"   "},
		"_csrf":      {csrfToken},
	}
	badReq := httptest.NewRequest(http.MethodPost, "/postings", strings.NewReader(badForm.Encode()))
	badReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badReq.Header.Set("HX-Request", "true")
	badReq.Header.Set("HX-Target", "jobposting-form")
	badReq.AddCookie(csrfCookie)
	badReq.AddCookie(aliceCookie)
	badRec := httptest.NewRecorder()
	e.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusUnprocessableEntity || !strings.Contains(badRec.Body.String(), `role="alert"`) {
		t.Fatalf("expected 422 partial form with role=alert for blank title, got %d", badRec.Code)
	}

	// Valid manual submission linked to existing Company redirects to /postings/:id
	validForm := url.Values{
		"company_id":   {acme.ID},
		"title":        {"Senior Go Engineer"},
		"location":     {"Berlin"},
		"external_url": {"https://boards.greenhouse.io/acme/jobs/99"},
		"description":  {"Preserved manual description text for Senior Go Engineer."},
		"_csrf":        {csrfToken},
	}
	createReq := httptest.NewRequest(http.MethodPost, "/postings", strings.NewReader(validForm.Encode()))
	createReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	createReq.AddCookie(csrfCookie)
	createReq.AddCookie(aliceCookie)
	createRec := httptest.NewRecorder()
	e.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusSeeOther || !strings.HasPrefix(createRec.Header().Get("Location"), "/postings/") {
		t.Fatalf("expected 303 redirect to /postings/:id, got %d -> %q", createRec.Code, createRec.Header().Get("Location"))
	}
	postingPath := createRec.Header().Get("Location")

	// Detail page shows full preserved description text and Company link
	detailReq := httptest.NewRequest(http.MethodGet, postingPath, nil)
	detailReq.AddCookie(aliceCookie)
	detailRec := httptest.NewRecorder()
	e.ServeHTTP(detailRec, detailReq)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET %s, got %d", postingPath, detailRec.Code)
	}
	detailBody := detailRec.Body.String()
	for _, want := range []string{
		"Senior Go Engineer",
		"Acme GmbH",
		"/companies/" + acme.ID,
		"Preserved manual description text for Senior Go Engineer.",
		"https://boards.greenhouse.io/acme/jobs/99",
	} {
		if !strings.Contains(detailBody, want) {
			t.Errorf("expected %q in Job Posting detail page", want)
		}
	}

	// Company detail page now lists the linked Job Posting
	coDetailReq := httptest.NewRequest(http.MethodGet, "/companies/"+acme.ID, nil)
	coDetailReq.AddCookie(aliceCookie)
	coDetailRec := httptest.NewRecorder()
	e.ServeHTTP(coDetailRec, coDetailReq)
	if coDetailRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /companies/%s, got %d", acme.ID, coDetailRec.Code)
	}
	if !strings.Contains(coDetailRec.Body.String(), "Senior Go Engineer") || !strings.Contains(coDetailRec.Body.String(), postingPath) {
		t.Errorf("expected linked Job Posting on Company detail page")
	}

	// Cross-User isolation: Bob gets 404 on Alice's Job Posting detail page
	bobDetailReq := httptest.NewRequest(http.MethodGet, postingPath, nil)
	bobDetailReq.AddCookie(bobCookie)
	bobDetailRec := httptest.NewRecorder()
	e.ServeHTTP(bobDetailRec, bobDetailReq)
	if bobDetailRec.Code != http.StatusNotFound {
		t.Errorf("expected 404 when Bob views Alice's Job Posting, got %d", bobDetailRec.Code)
	}
}

func TestJobPostings_InboxTriageHTMXPreviewFiltersAndIsolation(t *testing.T) {
	authSvc := newFakeAuthService()
	companySvc := newFakeCompanyService()
	postingSvc := jobposting.NewService(newFakePostingStore(), companySvc, nil)

	e := server.New(server.Dependencies{
		Pinger:      stubPinger{},
		Auth:        authSvc,
		Companies:   companySvc,
		JobPostings: postingSvc,
		StaticFS:    fstest.MapFS{},
	})

	alice, aliceCookie := registerUserAndCookie(t, authSvc, "alice@example.com")
	_, bobCookie := registerUserAndCookie(t, authSvc, "bob@example.com")

	acme, err := companySvc.Create(context.Background(), alice.ID, company.Input{Name: "Acme GmbH"})
	if err != nil {
		t.Fatalf("seed acme: %v", err)
	}
	beta, err := companySvc.Create(context.Background(), alice.ID, company.Input{Name: "Beta Cloud AG"})
	if err != nil {
		t.Fatalf("seed beta: %v", err)
	}

	p1, err := postingSvc.CreateManual(context.Background(), alice.ID, jobposting.ManualInput{
		CompanyID:   acme.ID,
		Title:       "Go Backend Engineer",
		Location:    "Berlin",
		Description: "Full preserved description for Go Backend Engineer at Acme.",
	})
	if err != nil {
		t.Fatalf("seed p1: %v", err)
	}
	p2, err := postingSvc.CreateManual(context.Background(), alice.ID, jobposting.ManualInput{
		CompanyID:   beta.ID,
		Title:       "Platform Engineer",
		Location:    "Munich",
		Description: "Full preserved description for Platform Engineer at Beta.",
	})
	if err != nil {
		t.Fatalf("seed p2: %v", err)
	}

	// 1. GET /postings defaults to New tab, shows live counts (New=2, Saved=0, Dismissed=0),
	// Company filter options, Start Application links, and side panel preview.
	inboxReq := httptest.NewRequest(http.MethodGet, "/postings", nil)
	inboxReq.AddCookie(aliceCookie)
	inboxRec := httptest.NewRecorder()
	e.ServeHTTP(inboxRec, inboxReq)
	if inboxRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /postings, got %d", inboxRec.Code)
	}
	inboxBody := inboxRec.Body.String()
	for _, want := range []string{
		`aria-current="page"`,
		`id="triage-count-new"`,
		`id="triage-count-saved"`,
		`id="triage-count-dismissed"`,
		"Go Backend Engineer",
		"Platform Engineer",
		"/applications/new?job_posting_id=" + p1.ID,
		"Full preserved description for Platform Engineer at Beta.",
	} {
		if !strings.Contains(inboxBody, want) {
			t.Errorf("expected %q in Inbox page", want)
		}
	}
	csrfToken, csrfCookie := extractCSRF(t, inboxRec)

	// 2. GET /postings/:id/preview via HTMX returns side panel with preserved full description
	prevReq := httptest.NewRequest(http.MethodGet, "/postings/"+p1.ID+"/preview?status=new", nil)
	prevReq.Header.Set("HX-Request", "true")
	prevReq.AddCookie(aliceCookie)
	prevRec := httptest.NewRecorder()
	e.ServeHTTP(prevRec, prevReq)
	if prevRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /postings/%s/preview, got %d", p1.ID, prevRec.Code)
	}
	prevBody := prevRec.Body.String()
	if strings.Contains(prevBody, "<!DOCTYPE html>") {
		t.Errorf("expected partial HTML for preview side panel")
	}
	if !strings.Contains(prevBody, "Full preserved description for Go Backend Engineer at Acme.") ||
		!strings.Contains(prevBody, "/applications/new?job_posting_id="+p1.ID) {
		t.Errorf("expected preserved full description and Start Application link in preview panel, got:\n%s", prevBody)
	}

	// 3. POST /postings/:id/triage without CSRF is rejected
	noCSRFReq := httptest.NewRequest(http.MethodPost, "/postings/"+p1.ID+"/triage", strings.NewReader(url.Values{"status": {"saved"}}.Encode()))
	noCSRFReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	noCSRFReq.AddCookie(aliceCookie)
	noCSRFRec := httptest.NewRecorder()
	e.ServeHTTP(noCSRFRec, noCSRFReq)
	if noCSRFRec.Code != http.StatusBadRequest && noCSRFRec.Code != http.StatusForbidden {
		t.Fatalf("expected 400/403 without CSRF on POST /postings/:id/triage, got %d", noCSRFRec.Code)
	}

	// 4. POST /postings/:id/triage with invalid status returns 422
	badStatusReq := httptest.NewRequest(http.MethodPost, "/postings/"+p1.ID+"/triage", strings.NewReader(url.Values{
		"status": {"archived"},
		"_csrf":  {csrfToken},
	}.Encode()))
	badStatusReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badStatusReq.Header.Set("HX-Request", "true")
	badStatusReq.AddCookie(csrfCookie)
	badStatusReq.AddCookie(aliceCookie)
	badStatusRec := httptest.NewRecorder()
	e.ServeHTTP(badStatusRec, badStatusReq)
	if badStatusRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for invalid triage status, got %d", badStatusRec.Code)
	}

	// 5. HTMX Save on p1 returns out-of-band counter updates (New=1, Saved=1, Dismissed=0)
	saveReq := httptest.NewRequest(http.MethodPost, "/postings/"+p1.ID+"/triage", strings.NewReader(url.Values{
		"status":         {"saved"},
		"current_status": {"new"},
		"source":         {"card"},
		"_csrf":          {csrfToken},
	}.Encode()))
	saveReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	saveReq.Header.Set("HX-Request", "true")
	saveReq.Header.Set("HX-Target", "posting-card-"+p1.ID)
	saveReq.AddCookie(csrfCookie)
	saveReq.AddCookie(aliceCookie)
	saveRec := httptest.NewRecorder()
	e.ServeHTTP(saveRec, saveReq)
	if saveRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on HTMX Save triage, got %d (body: %s)", saveRec.Code, saveRec.Body.String())
	}
	saveBody := saveRec.Body.String()
	for _, want := range []string{
		`id="triage-count-new"`,
		`hx-swap-oob="true"`,
		`id="triage-count-saved"`,
		`id="triage-count-dismissed"`,
	} {
		if !strings.Contains(saveBody, want) {
			t.Errorf("expected %q in HTMX triage response, got:\n%s", want, saveBody)
		}
	}

	// Verify p1 now appears under Saved tab and no longer under New tab
	savedTabReq := httptest.NewRequest(http.MethodGet, "/postings?status=saved", nil)
	savedTabReq.AddCookie(aliceCookie)
	savedTabRec := httptest.NewRecorder()
	e.ServeHTTP(savedTabRec, savedTabReq)
	if savedTabRec.Code != http.StatusOK || !strings.Contains(savedTabRec.Body.String(), "Go Backend Engineer") || strings.Contains(savedTabRec.Body.String(), "Platform Engineer") {
		t.Errorf("expected only Go Backend Engineer under Saved tab")
	}

	// 6. HTMX Dismiss on p2 moves it to Dismissed tab, and it can be Restored to Inbox (New)
	dismissReq := httptest.NewRequest(http.MethodPost, "/postings/"+p2.ID+"/triage", strings.NewReader(url.Values{
		"status":         {"dismissed"},
		"current_status": {"new"},
		"source":         {"card"},
		"_csrf":          {csrfToken},
	}.Encode()))
	dismissReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	dismissReq.Header.Set("HX-Request", "true")
	dismissReq.Header.Set("HX-Target", "posting-card-"+p2.ID)
	dismissReq.AddCookie(csrfCookie)
	dismissReq.AddCookie(aliceCookie)
	dismissRec := httptest.NewRecorder()
	e.ServeHTTP(dismissRec, dismissReq)
	if dismissRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on HTMX Dismiss triage, got %d", dismissRec.Code)
	}

	dismissedTabReq := httptest.NewRequest(http.MethodGet, "/postings?status=dismissed", nil)
	dismissedTabReq.AddCookie(aliceCookie)
	dismissedTabRec := httptest.NewRecorder()
	e.ServeHTTP(dismissedTabRec, dismissedTabReq)
	if dismissedTabRec.Code != http.StatusOK || !strings.Contains(dismissedTabRec.Body.String(), "Platform Engineer") || !strings.Contains(dismissedTabRec.Body.String(), "Restore to Inbox") {
		t.Errorf("expected Platform Engineer with Restore to Inbox action under Dismissed tab")
	}

	// Non-HTMX Restore to Inbox redirects back cleanly and restores p2 to New
	restoreReq := httptest.NewRequest(http.MethodPost, "/postings/"+p2.ID+"/triage", strings.NewReader(url.Values{
		"status":         {"new"},
		"current_status": {"dismissed"},
		"_csrf":          {csrfToken},
	}.Encode()))
	restoreReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	restoreReq.AddCookie(csrfCookie)
	restoreReq.AddCookie(aliceCookie)
	restoreRec := httptest.NewRecorder()
	e.ServeHTTP(restoreRec, restoreReq)
	if restoreRec.Code != http.StatusSeeOther || !strings.HasPrefix(restoreRec.Header().Get("Location"), "/postings") {
		t.Fatalf("expected 303 redirect on non-HTMX Restore to Inbox, got %d -> %q", restoreRec.Code, restoreRec.Header().Get("Location"))
	}

	gotP2, err := postingSvc.Get(context.Background(), alice.ID, p2.ID)
	if err != nil || gotP2.TriageStatus != jobposting.StatusNew {
		t.Fatalf("expected p2 restored to New, got status=%q err=%v", gotP2.TriageStatus, err)
	}

	// 7. Filtering by Company + keyword via HTMX returns partial without full HTML layout
	filterReq := httptest.NewRequest(http.MethodGet, "/postings?status=new&company_id="+beta.ID+"&q=Platform", nil)
	filterReq.Header.Set("HX-Request", "true")
	filterReq.Header.Set("HX-Target", "inbox-workspace")
	filterReq.AddCookie(aliceCookie)
	filterRec := httptest.NewRecorder()
	e.ServeHTTP(filterRec, filterReq)
	if filterRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on HTMX filtered inbox, got %d", filterRec.Code)
	}
	filterBody := filterRec.Body.String()
	if strings.Contains(filterBody, "<!DOCTYPE html>") {
		t.Errorf("expected partial HTML for HTMX inbox-workspace swap")
	}
	if !strings.Contains(filterBody, "Platform Engineer") {
		t.Errorf("expected Platform Engineer in filtered inbox")
	}
	if !strings.Contains(filterBody, `id="inbox-filter-clear" hx-swap-oob="outerHTML"`) || !strings.Contains(filterBody, ">Clear<") {
		t.Errorf("expected OOB Clear filter link when filtering via HTMX, got:\n%s", filterBody)
	}

	// 8. Cross-User isolation: Bob gets 404 on Alice's preview and triage endpoints
	bobPrevReq := httptest.NewRequest(http.MethodGet, "/postings/"+p1.ID+"/preview", nil)
	bobPrevReq.Header.Set("HX-Request", "true")
	bobPrevReq.AddCookie(bobCookie)
	bobPrevRec := httptest.NewRecorder()
	e.ServeHTTP(bobPrevRec, bobPrevReq)
	if bobPrevRec.Code != http.StatusNotFound {
		t.Errorf("expected 404 when Bob previews Alice's posting, got %d", bobPrevRec.Code)
	}

	bobInboxReq := httptest.NewRequest(http.MethodGet, "/postings", nil)
	bobInboxReq.AddCookie(bobCookie)
	bobInboxRec := httptest.NewRecorder()
	e.ServeHTTP(bobInboxRec, bobInboxReq)
	bobCSRFToken, bobCSRFCookie := extractCSRF(t, bobInboxRec)

	bobTriageReq := httptest.NewRequest(http.MethodPost, "/postings/"+p1.ID+"/triage", strings.NewReader(url.Values{
		"status": {"dismissed"},
		"_csrf":  {bobCSRFToken},
	}.Encode()))
	bobTriageReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	bobTriageReq.Header.Set("HX-Request", "true")
	bobTriageReq.AddCookie(bobCSRFCookie)
	bobTriageReq.AddCookie(bobCookie)
	bobTriageRec := httptest.NewRecorder()
	e.ServeHTTP(bobTriageRec, bobTriageReq)
	if bobTriageRec.Code != http.StatusNotFound {
		t.Errorf("expected 404 when Bob triages Alice's posting, got %d", bobTriageRec.Code)
	}
}

func TestJobPostings_TriageFromPreviewAndDetailSyncsDOMAndEmptyState(t *testing.T) {
	authSvc := newFakeAuthService()
	companySvc := newFakeCompanyService()
	postingSvc := jobposting.NewService(newFakePostingStore(), companySvc, nil)

	e := server.New(server.Dependencies{
		Pinger:      stubPinger{},
		Auth:        authSvc,
		Companies:   companySvc,
		JobPostings: postingSvc,
		StaticFS:    fstest.MapFS{},
	})

	alice, aliceCookie := registerUserAndCookie(t, authSvc, "alice@example.com")

	p1, err := postingSvc.CreateManual(context.Background(), alice.ID, jobposting.ManualInput{
		NewCompanyName: "Acme GmbH",
		Title:          "Staff Go Engineer",
		Description:    "Build reliable distributed systems.",
	})
	if err != nil {
		t.Fatalf("seed p1: %v", err)
	}

	inboxReq := httptest.NewRequest(http.MethodGet, "/postings", nil)
	inboxReq.AddCookie(aliceCookie)
	inboxRec := httptest.NewRecorder()
	e.ServeHTTP(inboxRec, inboxReq)
	csrfToken, csrfCookie := extractCSRF(t, inboxRec)

	// 1. Triaging from the preview side panel when last item replaces #inbox-list-column OOB with empty state
	previewSaveReq := httptest.NewRequest(http.MethodPost, "/postings/"+p1.ID+"/triage", strings.NewReader(url.Values{
		"status":         {"saved"},
		"current_status": {"new"},
		"source":         {"preview"},
		"_csrf":          {csrfToken},
	}.Encode()))
	previewSaveReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	previewSaveReq.Header.Set("HX-Request", "true")
	previewSaveReq.Header.Set("HX-Target", "posting-preview")
	previewSaveReq.AddCookie(csrfCookie)
	previewSaveReq.AddCookie(aliceCookie)
	previewSaveRec := httptest.NewRecorder()
	e.ServeHTTP(previewSaveRec, previewSaveReq)
	if previewSaveRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on preview triage, got %d", previewSaveRec.Code)
	}
	previewSaveBody := previewSaveRec.Body.String()
	for _, want := range []string{
		`id="posting-preview"`,
		`id="inbox-list-column" hx-swap-oob="outerHTML"`,
		"Your Inbox is clear",
		"Restore to Inbox",
	} {
		if !strings.Contains(previewSaveBody, want) {
			t.Errorf("expected %q in preview triage response, got:\n%s", want, previewSaveBody)
		}
	}

	// 1b. Clicking Restore to Inbox inside the open preview panel re-inserts the card OOB into #inbox-list-column
	previewUndoReq := httptest.NewRequest(http.MethodPost, "/postings/"+p1.ID+"/triage", strings.NewReader(url.Values{
		"status":         {"new"},
		"current_status": {"new"},
		"source":         {"preview"},
		"_csrf":          {csrfToken},
	}.Encode()))
	previewUndoReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	previewUndoReq.Header.Set("HX-Request", "true")
	previewUndoReq.Header.Set("HX-Target", "posting-preview")
	previewUndoReq.AddCookie(csrfCookie)
	previewUndoReq.AddCookie(aliceCookie)
	previewUndoRec := httptest.NewRecorder()
	e.ServeHTTP(previewUndoRec, previewUndoReq)
	if previewUndoRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on preview restore, got %d", previewUndoRec.Code)
	}
	previewUndoBody := previewUndoRec.Body.String()
	if !strings.Contains(previewUndoBody, `id="inbox-list-column" hx-swap-oob="outerHTML"`) ||
		!strings.Contains(previewUndoBody, `id="posting-card-`+p1.ID+`"`) {
		t.Errorf("expected OOB list column refresh restoring card on preview undo, got:\n%s", previewUndoBody)
	}

	// Re-save p1 so it is Saved for step 2
	if _, err := postingSvc.UpdateTriageStatus(context.Background(), alice.ID, p1.ID, jobposting.StatusSaved); err != nil {
		t.Fatalf("re-save p1: %v", err)
	}

	// 2. Triaging from the card while previewing the same posting syncs #posting-preview OOB
	cardDismissReq := httptest.NewRequest(http.MethodPost, "/postings/"+p1.ID+"/triage", strings.NewReader(url.Values{
		"status":         {"dismissed"},
		"current_status": {"saved"},
		"source":         {"card"},
		"preview_id":     {p1.ID},
		"_csrf":          {csrfToken},
	}.Encode()))
	cardDismissReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cardDismissReq.Header.Set("HX-Request", "true")
	cardDismissReq.Header.Set("HX-Target", "posting-card-"+p1.ID)
	cardDismissReq.AddCookie(csrfCookie)
	cardDismissReq.AddCookie(aliceCookie)
	cardDismissRec := httptest.NewRecorder()
	e.ServeHTTP(cardDismissRec, cardDismissReq)
	if cardDismissRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on card dismiss triage, got %d", cardDismissRec.Code)
	}
	cardDismissBody := cardDismissRec.Body.String()
	if !strings.Contains(cardDismissBody, `id="posting-preview" hx-swap-oob="outerHTML"`) || !strings.Contains(cardDismissBody, "Dismissed") {
		t.Errorf("expected OOB preview sync on card triage, got:\n%s", cardDismissBody)
	}

	// 3. Triaging from /postings/:id detail page swaps #posting-detail-triage in place
	detailRestoreReq := httptest.NewRequest(http.MethodPost, "/postings/"+p1.ID+"/triage", strings.NewReader(url.Values{
		"status": {"new"},
		"source": {"detail"},
		"_csrf":  {csrfToken},
	}.Encode()))
	detailRestoreReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	detailRestoreReq.Header.Set("HX-Request", "true")
	detailRestoreReq.Header.Set("HX-Target", "posting-detail-triage")
	detailRestoreReq.AddCookie(csrfCookie)
	detailRestoreReq.AddCookie(aliceCookie)
	detailRestoreRec := httptest.NewRecorder()
	e.ServeHTTP(detailRestoreRec, detailRestoreReq)
	if detailRestoreRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on detail triage, got %d", detailRestoreRec.Code)
	}
	detailRestoreBody := detailRestoreRec.Body.String()
	if !strings.Contains(detailRestoreBody, `id="posting-detail-triage"`) || !strings.Contains(detailRestoreBody, "Restored") {
		t.Errorf("expected updated detail triage bar, got:\n%s", detailRestoreBody)
	}
}
