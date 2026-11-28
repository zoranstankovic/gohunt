package arbeitsagentur_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/zoranstankovic/gohunt/internal/jobsource"
	"github.com/zoranstankovic/gohunt/internal/jobsource/arbeitsagentur"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return data
}

func TestClient_Search_MapsParamsAndPostings(t *testing.T) {
	fixture := loadFixture(t, "search_page1.json")

	var gotMethod, gotPath, gotAPIKey, gotAccept string
	var gotQuery map[string]string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("X-API-Key")
		gotAccept = r.Header.Get("Accept")
		gotQuery = make(map[string]string, len(r.URL.Query()))
		for k := range r.URL.Query() {
			gotQuery[k] = r.URL.Query().Get(k)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(fixture)
	}))
	defer srv.Close()

	var src jobsource.JobSource = arbeitsagentur.NewClient(
		arbeitsagentur.WithBaseURL(srv.URL),
		arbeitsagentur.WithHTTPClient(srv.Client()),
	)

	if src.Name() != "arbeitsagentur" {
		t.Fatalf("expected Name() %q, got %q", "arbeitsagentur", src.Name())
	}

	includeTemp := false
	publishedDays := 14
	res, err := src.Search(context.Background(), jobsource.SearchParams{
		Query:             "Softwareentwickler",
		Location:          "Berlin",
		RadiusKm:          25,
		IncludeTempAgency: &includeTemp,
		PublishedDaysAgo:  &publishedDays,
		Page:              1,
		PageSize:          2,
	})
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}

	if gotMethod != http.MethodGet {
		t.Errorf("expected GET, got %s", gotMethod)
	}
	if gotPath != "/pc/v6/jobs" {
		t.Errorf("expected path /pc/v6/jobs, got %s", gotPath)
	}
	if gotAPIKey != "jobboerse-jobsuche" {
		t.Errorf("expected X-API-Key %q, got %q", "jobboerse-jobsuche", gotAPIKey)
	}
	if gotAccept != "application/json" {
		t.Errorf("expected Accept %q, got %q", "application/json", gotAccept)
	}

	expectedQuery := map[string]string{
		"was":                 "Softwareentwickler",
		"wo":                  "Berlin",
		"umkreis":             "25",
		"zeitarbeit":          "false",
		"veroeffentlichtseit": "14",
		"page":                "1",
		"size":                "2",
	}
	for k, want := range expectedQuery {
		if gotQuery[k] != want {
			t.Errorf("query param %q: want %q, got %q", k, want, gotQuery[k])
		}
	}

	if res.TotalCount != 70 || res.Page != 1 || res.PageSize != 2 {
		t.Fatalf("unexpected pagination metadata: %+v", res)
	}
	if len(res.Postings) != 2 {
		t.Fatalf("expected 2 postings, got %d", len(res.Postings))
	}

	// First posting is an external partner posting (externeURL present, no arbeitgeberKundennummerHash).
	first := res.Postings[0]
	wantDate1 := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	if first.ExternalID != "13644-267284-S" {
		t.Errorf("first.ExternalID: got %q", first.ExternalID)
	}
	if first.Source != "arbeitsagentur" {
		t.Errorf("first.Source: got %q", first.Source)
	}
	if first.Title != "Java Softwareentwickler (m/w/d)" {
		t.Errorf("first.Title: got %q", first.Title)
	}
	if first.CompanyName != "Example Retail Solutions GmbH" {
		t.Errorf("first.CompanyName: got %q", first.CompanyName)
	}
	if first.ExternalEmployerHash != "" {
		t.Errorf("first.ExternalEmployerHash: want empty, got %q", first.ExternalEmployerHash)
	}
	if first.Location != "10178 Berlin" {
		t.Errorf("first.Location: want %q, got %q", "10178 Berlin", first.Location)
	}
	if first.ExternalURL != "https://jobs.partner.example/jobsuche/p267284?utm_source=arbeitsagentur" {
		t.Errorf("first.ExternalURL: got %q", first.ExternalURL)
	}
	if first.PublishedAt == nil || !first.PublishedAt.Equal(wantDate1) {
		t.Errorf("first.PublishedAt: want %v, got %v", wantDate1, first.PublishedAt)
	}

	// Second posting is a direct BA posting (arbeitgeberKundennummerHash present, canonical detail URL fallback).
	second := res.Postings[1]
	wantDate2 := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	if second.ExternalID != "10001-1004064225-S" {
		t.Errorf("second.ExternalID: got %q", second.ExternalID)
	}
	if second.Title != "Backend-Softwareentwickler Python (m/w/d)" {
		t.Errorf("second.Title: got %q", second.Title)
	}
	if second.CompanyName != "Nordlicht Energie GmbH" {
		t.Errorf("second.CompanyName: got %q", second.CompanyName)
	}
	if second.ExternalEmployerHash != "anonHashDirectEmployer001=" {
		t.Errorf("second.ExternalEmployerHash: got %q", second.ExternalEmployerHash)
	}
	if second.Location != "10115 Berlin" {
		t.Errorf("second.Location: want %q, got %q", "10115 Berlin", second.Location)
	}
	if second.ExternalURL != "https://www.arbeitsagentur.de/jobsuche/jobdetail/10001-1004064225-S" {
		t.Errorf("second.ExternalURL fallback: got %q", second.ExternalURL)
	}
	if second.PublishedAt == nil || !second.PublishedAt.Equal(wantDate2) {
		t.Errorf("second.PublishedAt: want %v, got %v", wantDate2, second.PublishedAt)
	}
}

func TestClient_Search_PaginationAndDefaults(t *testing.T) {
	page1Fixture := loadFixture(t, "search_page1.json")
	page2Fixture := loadFixture(t, "search_page2.json")
	emptyFixture := loadFixture(t, "search_empty.json")

	var requestedQueries []map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := make(map[string]string, len(r.URL.Query()))
		for k := range r.URL.Query() {
			q[k] = r.URL.Query().Get(k)
		}
		requestedQueries = append(requestedQueries, q)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		switch {
		case q["was"] == "nonexistent":
			_, _ = w.Write(emptyFixture)
		case q["page"] == "2":
			_, _ = w.Write(page2Fixture)
		default:
			_, _ = w.Write(page1Fixture)
		}
	}))
	defer srv.Close()

	client := arbeitsagentur.NewClient(
		arbeitsagentur.WithBaseURL(srv.URL),
		arbeitsagentur.WithHTTPClient(srv.Client()),
		arbeitsagentur.WithRateLimit(rate.Inf, 1),
	)

	// Zero-value SearchParams uses default page=1, size=25 and omits optional filter params.
	firstPage, err := client.Search(context.Background(), jobsource.SearchParams{})
	if err != nil {
		t.Fatalf("first page Search failed: %v", err)
	}
	if len(firstPage.Postings) != 2 || firstPage.TotalCount != 70 || firstPage.Page != 1 || firstPage.PageSize != 2 {
		t.Fatalf("unexpected first page result: %+v", firstPage)
	}

	q0 := requestedQueries[0]
	if q0["page"] != "1" || q0["size"] != "25" {
		t.Errorf("expected default page=1&size=25, got %v", q0)
	}
	for _, omitted := range []string{"was", "wo", "umkreis", "zeitarbeit", "veroeffentlichtseit"} {
		if _, exists := q0[omitted]; exists {
			t.Errorf("expected optional param %q to be omitted when unset, got %q", omitted, q0[omitted])
		}
	}

	// Page 2 returns second slice of postings, falling back to hauptberuf when stellenangebotsTitel is blank,
	// and formatting city-only location when PLZ is omitted.
	secondPage, err := client.Search(context.Background(), jobsource.SearchParams{Page: 2, PageSize: 2})
	if err != nil {
		t.Fatalf("second page Search failed: %v", err)
	}
	if secondPage.Page != 2 || secondPage.PageSize != 2 || secondPage.TotalCount != 70 || len(secondPage.Postings) != 2 {
		t.Fatalf("unexpected second page metadata: %+v", secondPage)
	}
	if secondPage.Postings[0].Title != "Softwareentwickler/in" {
		t.Errorf("expected hauptberuf fallback title, got %q", secondPage.Postings[0].Title)
	}
	if secondPage.Postings[0].Location != "Berlin" {
		t.Errorf("expected city-only location %q, got %q", "Berlin", secondPage.Postings[0].Location)
	}
	if secondPage.Postings[1].Location != "12163 Berlin" {
		t.Errorf("expected PLZ+city location %q, got %q", "12163 Berlin", secondPage.Postings[1].Location)
	}

	// Empty live search response (no ergebnisliste field) + explicit PublishedDaysAgo=0 sends veroeffentlichtseit=0.
	today := 0
	emptyPage, err := client.Search(context.Background(), jobsource.SearchParams{
		Query:            "nonexistent",
		PublishedDaysAgo: &today,
		Page:             1,
		PageSize:         25,
	})
	if err != nil {
		t.Fatalf("empty page Search failed: %v", err)
	}
	if len(emptyPage.Postings) != 0 || emptyPage.TotalCount != 0 || emptyPage.Page != 1 || emptyPage.PageSize != 25 {
		t.Errorf("unexpected empty page result: %+v", emptyPage)
	}
	if requestedQueries[2]["veroeffentlichtseit"] != "0" {
		t.Errorf("expected veroeffentlichtseit=0, got %v", requestedQueries[2])
	}
}

func TestClient_GetDetails_DirectAndPartnerPostings(t *testing.T) {
	directFixture := loadFixture(t, "jobdetails_direct.json")
	partnerFixture := loadFixture(t, "jobdetails_partner.json")

	var gotPaths []string
	var gotAPIKeys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPaths = append(gotPaths, r.URL.Path)
		gotAPIKeys = append(gotAPIKeys, r.Header.Get("X-API-Key"))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		switch r.URL.Path {
		case "/pc/v4/jobdetails/MTAwMDEtMTAwNDA2NDIyNS1T":
			_, _ = w.Write(directFixture)
		case "/pc/v4/jobdetails/MTM2NDQtMjY3Mjg0LVM=":
			_, _ = w.Write(partnerFixture)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := arbeitsagentur.NewClient(
		arbeitsagentur.WithBaseURL(srv.URL),
		arbeitsagentur.WithHTTPClient(srv.Client()),
		arbeitsagentur.WithRateLimit(rate.Inf, 1),
	)

	// 1. Direct BA posting: Base64("10001-1004064225-S") == "MTAwMDEtMTAwNDA2NDIyNS1T".
	// Must ignore homepage-only allianzpartnerUrl ("http://www.arbeitsagentur.de") and use canonical detail URL.
	direct, err := client.GetDetails(context.Background(), "10001-1004064225-S")
	if err != nil {
		t.Fatalf("GetDetails(direct) failed: %v", err)
	}

	wantDirectDate := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	if direct.ExternalID != "10001-1004064225-S" {
		t.Errorf("direct.ExternalID: got %q", direct.ExternalID)
	}
	if direct.Source != "arbeitsagentur" {
		t.Errorf("direct.Source: got %q", direct.Source)
	}
	if direct.Title != "Backend-Softwareentwickler Python (m/w/d)" {
		t.Errorf("direct.Title: got %q", direct.Title)
	}
	if direct.CompanyName != "Nordlicht Energie GmbH" {
		t.Errorf("direct.CompanyName: got %q", direct.CompanyName)
	}
	if direct.ExternalEmployerHash != "anonHashDirectEmployer001=" {
		t.Errorf("direct.ExternalEmployerHash: got %q", direct.ExternalEmployerHash)
	}
	if direct.Location != "10115 Berlin" {
		t.Errorf("direct.Location: want %q, got %q", "10115 Berlin", direct.Location)
	}
	wantDirectDesc := "**API-Entwicklung | Python | FastAPI | Backend | MariaDB | Tests**\n\nEntwickle mit uns die zentrale API-Plattform hinter unseren digitalen Serviceangeboten weiter.\n\n**Aufgaben**\n- Entwicklung der Geschäftslogik mit Python und FastAPI\n- Betrieb containerisierter Anwendungen auf AWS"
	if direct.Description != wantDirectDesc {
		t.Errorf("direct.Description mismatch:\nwant: %q\ngot:  %q", wantDirectDesc, direct.Description)
	}
	if direct.ExternalURL != "https://www.arbeitsagentur.de/jobsuche/jobdetail/10001-1004064225-S" {
		t.Errorf("direct.ExternalURL: want canonical detail URL, got %q", direct.ExternalURL)
	}
	if direct.PublishedAt == nil || !direct.PublishedAt.Equal(wantDirectDate) {
		t.Errorf("direct.PublishedAt: want %v, got %v", wantDirectDate, direct.PublishedAt)
	}

	// 2. Partner posting with padded Base64: Base64("13644-267284-S") == "MTM2NDQtMjY3Mjg0LVM=".
	partner, err := client.GetDetails(context.Background(), "13644-267284-S")
	if err != nil {
		t.Fatalf("GetDetails(partner) failed: %v", err)
	}
	wantPartnerDate := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	if partner.ExternalID != "13644-267284-S" || partner.CompanyName != "Example Retail Solutions GmbH" {
		t.Errorf("unexpected partner summary fields: %+v", partner.ExternalPostingSummary)
	}
	if partner.ExternalURL != "https://jobs.partner.example/jobsuche/p267284?utm_source=arbeitsagentur" {
		t.Errorf("partner.ExternalURL: got %q", partner.ExternalURL)
	}
	if partner.Location != "10178 Berlin" {
		t.Errorf("partner.Location: want %q, got %q", "10178 Berlin", partner.Location)
	}
	if partner.PublishedAt == nil || !partner.PublishedAt.Equal(wantPartnerDate) {
		t.Errorf("partner.PublishedAt: want %v, got %v", wantPartnerDate, partner.PublishedAt)
	}
	if partner.Description == "" {
		t.Errorf("expected non-empty partner description")
	}

	if len(gotPaths) != 2 || gotPaths[0] != "/pc/v4/jobdetails/MTAwMDEtMTAwNDA2NDIyNS1T" || gotPaths[1] != "/pc/v4/jobdetails/MTM2NDQtMjY3Mjg0LVM=" {
		t.Errorf("unexpected request paths: %v", gotPaths)
	}
	for i, key := range gotAPIKeys {
		if key != "jobboerse-jobsuche" {
			t.Errorf("request %d X-API-Key: want %q, got %q", i, "jobboerse-jobsuche", key)
		}
	}

	// Blank externalID returns ErrInvalidInput without making an HTTP call.
	if _, err := client.GetDetails(context.Background(), "   "); !errors.Is(err, jobsource.ErrInvalidInput) {
		t.Errorf("expected ErrInvalidInput for blank refnr, got %v", err)
	}
	if len(gotPaths) != 2 {
		t.Errorf("expected blank refnr not to trigger HTTP call; paths=%v", gotPaths)
	}
}

func TestClient_ErrorMapping(t *testing.T) {
	notFoundFixture := string(loadFixture(t, "jobdetails_not_found.json"))

	tests := []struct {
		name       string
		statusCode int
		body       string
		wantErr    error
	}{
		{
			name:       "404 maps to ErrNotFound",
			statusCode: http.StatusNotFound,
			body:       notFoundFixture,
			wantErr:    jobsource.ErrNotFound,
		},
		{
			name:       "410 Gone maps to ErrNotFound",
			statusCode: http.StatusGone,
			body:       `{"messages":[{"code":"STELLENANGEBOT_NICHT_GEFUNDEN"}]}`,
			wantErr:    jobsource.ErrNotFound,
		},
		{
			name:       "429 maps to ErrRateLimited",
			statusCode: http.StatusTooManyRequests,
			body:       `{"message":"rate limit exceeded"}`,
			wantErr:    jobsource.ErrRateLimited,
		},
		{
			name:       "503 maps to ErrUpstream",
			statusCode: http.StatusServiceUnavailable,
			body:       `service unavailable`,
			wantErr:    jobsource.ErrUpstream,
		},
		{
			name:       "500 maps to ErrUpstream",
			statusCode: http.StatusInternalServerError,
			body:       `internal error`,
			wantErr:    jobsource.ErrUpstream,
		},
		{
			name:       "malformed JSON maps to ErrInvalidResponse",
			statusCode: http.StatusOK,
			body:       `{"ergebnisliste": [broken`,
			wantErr:    jobsource.ErrInvalidResponse,
		},
	}

	ops := []struct {
		name string
		call func(c *arbeitsagentur.Client) error
	}{
		{
			name: "Search",
			call: func(c *arbeitsagentur.Client) error {
				_, err := c.Search(context.Background(), jobsource.SearchParams{Query: "Go"})
				return err
			},
		},
		{
			name: "GetDetails",
			call: func(c *arbeitsagentur.Client) error {
				_, err := c.GetDetails(context.Background(), "10001-1004064225-S")
				return err
			},
		},
	}

	for _, tc := range tests {
		for _, op := range ops {
			t.Run(op.name+"/"+tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(tc.statusCode)
					_, _ = w.Write([]byte(tc.body))
				}))
				defer srv.Close()

				client := arbeitsagentur.NewClient(
					arbeitsagentur.WithBaseURL(srv.URL),
					arbeitsagentur.WithHTTPClient(srv.Client()),
				)

				err := op.call(client)
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("expected error matching %v, got %v", tc.wantErr, err)
				}
			})
		}
	}

	// Non-retryable 4xx (e.g. 403 Forbidden) returns an error without matching transient ErrUpstream.
	t.Run("403 does not match transient ErrUpstream", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"forbidden"}`))
		}))
		defer srv.Close()

		client := arbeitsagentur.NewClient(
			arbeitsagentur.WithBaseURL(srv.URL),
			arbeitsagentur.WithHTTPClient(srv.Client()),
		)

		_, err := client.Search(context.Background(), jobsource.SearchParams{Query: "Go"})
		if err == nil {
			t.Fatal("expected error for 403 Forbidden, got nil")
		}
		if errors.Is(err, jobsource.ErrUpstream) || errors.Is(err, jobsource.ErrNotFound) || errors.Is(err, jobsource.ErrRateLimited) {
			t.Fatalf("403 Forbidden should not match transient/not-found/rate-limited sentinels, got %v", err)
		}
	})
}

func TestClient_RateLimiter_ThrottlesRequests(t *testing.T) {
	emptyFixture := loadFixture(t, "search_empty.json")
	var hits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(emptyFixture)
	}))
	defer srv.Close()

	// 20 req/s (50ms per token), burst 1 => 3 requests require 2 waits (~100ms).
	client := arbeitsagentur.NewClient(
		arbeitsagentur.WithBaseURL(srv.URL),
		arbeitsagentur.WithHTTPClient(srv.Client()),
		arbeitsagentur.WithRateLimit(rate.Limit(20), 1),
	)

	start := time.Now()
	for range 3 {
		if _, err := client.Search(context.Background(), jobsource.SearchParams{Query: "Go"}); err != nil {
			t.Fatalf("Search failed: %v", err)
		}
	}
	elapsed := time.Since(start)

	if hits.Load() != 3 {
		t.Fatalf("expected 3 requests, got %d", hits.Load())
	}
	if elapsed < 80*time.Millisecond {
		t.Errorf("expected rate limiter to throttle 3 requests to >=80ms, took %v", elapsed)
	}
}

func TestClient_RateLimiter_RespectsContextCancellation(t *testing.T) {
	emptyFixture := loadFixture(t, "search_empty.json")

	t.Run("timeout shorter than wait duration", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(emptyFixture)
		}))
		defer srv.Close()

		// 0.5 req/s (2s per token), burst 1 => 2nd request must wait ~2s unless ctx expires first.
		client := arbeitsagentur.NewClient(
			arbeitsagentur.WithBaseURL(srv.URL),
			arbeitsagentur.WithHTTPClient(srv.Client()),
			arbeitsagentur.WithRateLimit(rate.Limit(0.5), 1),
		)

		if _, err := client.Search(context.Background(), jobsource.SearchParams{Query: "Go"}); err != nil {
			t.Fatalf("first Search failed: %v", err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()

		start := time.Now()
		_, err := client.Search(ctx, jobsource.SearchParams{Query: "Go"})
		elapsed := time.Since(start)

		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded from throttled request, got %v", err)
		}
		if elapsed > 500*time.Millisecond {
			t.Errorf("expected prompt cancellation on ctx.Done(), took %v", elapsed)
		}
		if hits.Load() != 1 {
			t.Errorf("expected cancelled request not to reach server; hits=%d", hits.Load())
		}
	})

	t.Run("explicit cancel while actively waiting in limiter", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(emptyFixture)
		}))
		defer srv.Close()

		client := arbeitsagentur.NewClient(
			arbeitsagentur.WithBaseURL(srv.URL),
			arbeitsagentur.WithHTTPClient(srv.Client()),
			arbeitsagentur.WithRateLimit(rate.Limit(0.5), 1),
		)

		if _, err := client.Search(context.Background(), jobsource.SearchParams{Query: "Go"}); err != nil {
			t.Fatalf("first Search failed: %v", err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(40 * time.Millisecond)
			cancel()
		}()

		start := time.Now()
		_, err := client.Search(ctx, jobsource.SearchParams{Query: "Go"})
		elapsed := time.Since(start)

		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled while waiting in limiter, got %v", err)
		}
		if elapsed > 500*time.Millisecond {
			t.Errorf("expected prompt return after cancel, took %v", elapsed)
		}
		if hits.Load() != 1 {
			t.Errorf("expected cancelled request not to reach server; hits=%d", hits.Load())
		}
	})
}

func TestClient_ContextCancellation_InFlightRequest(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		w.WriteHeader(http.StatusRequestTimeout)
	}))
	defer srv.Close()

	client := arbeitsagentur.NewClient(
		arbeitsagentur.WithBaseURL(srv.URL),
		arbeitsagentur.WithHTTPClient(srv.Client()),
		arbeitsagentur.WithRateLimit(rate.Inf, 1),
	)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()

	_, err := client.GetDetails(ctx, "10001-1004064225-S")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled for in-flight cancelled request, got %v", err)
	}
}
