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
