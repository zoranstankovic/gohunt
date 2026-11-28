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
	fixture := loadFixture(t, "search_success.json")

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
		Query:             "Go Backend",
		Location:          "Berlin",
		RadiusKm:          25,
		IncludeTempAgency: &includeTemp,
		PublishedDaysAgo:  &publishedDays,
		Page:              2,
		PageSize:          10,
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
		"was":                 "Go Backend",
		"wo":                  "Berlin",
		"umkreis":             "25",
		"zeitarbeit":          "false",
		"veroeffentlichtseit": "14",
		"page":                "2",
		"size":                "10",
	}
	for k, want := range expectedQuery {
		if gotQuery[k] != want {
			t.Errorf("query param %q: want %q, got %q", k, want, gotQuery[k])
		}
	}

	if res.TotalCount != 42 || res.Page != 2 || res.PageSize != 10 {
		t.Fatalf("unexpected pagination metadata: %+v", res)
	}
	if len(res.Postings) != 2 {
		t.Fatalf("expected 2 postings, got %d", len(res.Postings))
	}

	first := res.Postings[0]
	wantDate1 := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	if first.ExternalID != "10000-1198161769-S" {
		t.Errorf("first.ExternalID: got %q", first.ExternalID)
	}
	if first.Source != "arbeitsagentur" {
		t.Errorf("first.Source: got %q", first.Source)
	}
	if first.Title != "Senior Go Backend Engineer (m/w/d)" {
		t.Errorf("first.Title: got %q", first.Title)
	}
	if first.CompanyName != "Acme Cloud GmbH" {
		t.Errorf("first.CompanyName: got %q", first.CompanyName)
	}
	if first.ExternalEmployerHash != "emp-hash-acme-001" {
		t.Errorf("first.ExternalEmployerHash: got %q", first.ExternalEmployerHash)
	}
	if first.Location != "10115 Berlin" {
		t.Errorf("first.Location: want %q, got %q", "10115 Berlin", first.Location)
	}
	if first.ExternalURL != "https://careers.acme.example/jobs/go-backend" {
		t.Errorf("first.ExternalURL: got %q", first.ExternalURL)
	}
	if first.PublishedAt == nil || !first.PublishedAt.Equal(wantDate1) {
		t.Errorf("first.PublishedAt: want %v, got %v", wantDate1, first.PublishedAt)
	}

	// Second posting falls back to beruf when titel is blank, and builds canonical URL when externeUrl is empty.
	second := res.Postings[1]
	wantDate2 := time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC)
	if second.Title != "Fachinformatiker/in - Anwendungsentwicklung" {
		t.Errorf("second.Title fallback: got %q", second.Title)
	}
	if second.Location != "München" {
		t.Errorf("second.Location: want %q, got %q", "München", second.Location)
	}
	if second.ExternalURL != "https://www.arbeitsagentur.de/jobsuche/jobdetail/10001-1002716922-S" {
		t.Errorf("second.ExternalURL fallback: got %q", second.ExternalURL)
	}
	if second.PublishedAt == nil || !second.PublishedAt.Equal(wantDate2) {
		t.Errorf("second.PublishedAt: want %v, got %v", wantDate2, second.PublishedAt)
	}
}

func TestClient_Search_PaginationAndDefaults(t *testing.T) {
	page1Fixture := loadFixture(t, "search_success.json")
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
		if q["page"] == "3" {
			_, _ = w.Write(emptyFixture)
			return
		}
		_, _ = w.Write(page1Fixture)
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
	if len(firstPage.Postings) != 2 || firstPage.TotalCount != 42 || firstPage.Page != 2 || firstPage.PageSize != 10 {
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

	// Requesting a later empty page where response omits page/size preserves requested page=3, size=25,
	// and explicitly passing PublishedDaysAgo=0 sends veroeffentlichtseit=0.
	today := 0
	emptyPage, err := client.Search(context.Background(), jobsource.SearchParams{
		PublishedDaysAgo: &today,
		Page:             3,
		PageSize:         25,
	})
	if err != nil {
		t.Fatalf("empty page Search failed: %v", err)
	}
	if len(emptyPage.Postings) != 0 {
		t.Errorf("expected 0 postings on empty page, got %d", len(emptyPage.Postings))
	}
	if emptyPage.Page != 3 || emptyPage.PageSize != 25 || emptyPage.TotalCount != 0 {
		t.Errorf("expected preserved page=3, size=25, total=0, got %+v", emptyPage)
	}
	if requestedQueries[1]["page"] != "3" || requestedQueries[1]["size"] != "25" || requestedQueries[1]["veroeffentlichtseit"] != "0" {
		t.Errorf("expected page=3&size=25&veroeffentlichtseit=0, got %v", requestedQueries[1])
	}
}

func TestClient_GetDetails_EncodesRefNrAndMapsDetail(t *testing.T) {
	fixture := loadFixture(t, "jobdetails_success.json")

	var gotPath, gotAPIKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("X-API-Key")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(fixture)
	}))
	defer srv.Close()

	client := arbeitsagentur.NewClient(
		arbeitsagentur.WithBaseURL(srv.URL),
		arbeitsagentur.WithHTTPClient(srv.Client()),
	)

	// Known-good Base64 of "10000-1198161769-S" is "MTAwMDAtMTE5ODE2MTc2OS1T".
	detail, err := client.GetDetails(context.Background(), "10000-1198161769-S")
	if err != nil {
		t.Fatalf("GetDetails failed: %v", err)
	}

	if gotPath != "/pc/v4/jobdetails/MTAwMDAtMTE5ODE2MTc2OS1T" {
		t.Errorf("expected path %q, got %q", "/pc/v4/jobdetails/MTAwMDAtMTE5ODE2MTc2OS1T", gotPath)
	}
	if gotAPIKey != "jobboerse-jobsuche" {
		t.Errorf("expected X-API-Key %q, got %q", "jobboerse-jobsuche", gotAPIKey)
	}

	wantDate := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	if detail.ExternalID != "10000-1198161769-S" {
		t.Errorf("ExternalID: got %q", detail.ExternalID)
	}
	if detail.Source != "arbeitsagentur" {
		t.Errorf("Source: got %q", detail.Source)
	}
	if detail.Title != "Senior Go Backend Engineer (m/w/d)" {
		t.Errorf("Title: got %q", detail.Title)
	}
	if detail.CompanyName != "Acme Cloud GmbH" {
		t.Errorf("CompanyName: got %q", detail.CompanyName)
	}
	if detail.ExternalEmployerHash != "emp-hash-acme-001" {
		t.Errorf("ExternalEmployerHash: got %q", detail.ExternalEmployerHash)
	}
	if detail.Location != "10115 Berlin" {
		t.Errorf("Location: got %q", detail.Location)
	}
	wantDesc := "Wir suchen eine/n erfahrene/n Go Backend Engineer für unsere Cloud-Plattform.\n\nAufgaben:\n- Entwicklung skalierbarer Services in Go\n- Betrieb von PostgreSQL-Datenbanken"
	if detail.Description != wantDesc {
		t.Errorf("Description mismatch:\nwant: %q\ngot:  %q", wantDesc, detail.Description)
	}
	if detail.ExternalURL != "https://careers.acme.example/jobs/go-backend" {
		t.Errorf("ExternalURL: got %q", detail.ExternalURL)
	}
	if detail.PublishedAt == nil || !detail.PublishedAt.Equal(wantDate) {
		t.Errorf("PublishedAt: want %v, got %v", wantDate, detail.PublishedAt)
	}

	// Blank externalID returns ErrInvalidInput without making an HTTP call.
	if _, err := client.GetDetails(context.Background(), "   "); !errors.Is(err, jobsource.ErrInvalidInput) {
		t.Errorf("expected ErrInvalidInput for blank refnr, got %v", err)
	}
}

func TestClient_GetDetails_SupportsStellenbeschreibungField(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{
			"referenznummer": "10001-1002716922-S",
			"titel": "Backend Developer",
			"stellenbeschreibung": "Full description from stellenbeschreibung field.",
			"arbeitgeber": "Beta Systems AG",
			"arbeitsorte": [{"plz": "80331", "ort": "München"}]
		}`))
	}))
	defer srv.Close()

	client := arbeitsagentur.NewClient(
		arbeitsagentur.WithBaseURL(srv.URL),
		arbeitsagentur.WithHTTPClient(srv.Client()),
	)

	detail, err := client.GetDetails(context.Background(), "10001-1002716922-S")
	if err != nil {
		t.Fatalf("GetDetails failed: %v", err)
	}
	if detail.Description != "Full description from stellenbeschreibung field." {
		t.Errorf("unexpected Description: %q", detail.Description)
	}
	if detail.Location != "80331 München" {
		t.Errorf("unexpected flat arbeitsorte Location: %q", detail.Location)
	}
}

func TestClient_ErrorMapping(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		body       string
		wantErr    error
	}{
		{
			name:       "404 maps to ErrNotFound",
			statusCode: http.StatusNotFound,
			body:       `{"message":"not found"}`,
			wantErr:    jobsource.ErrNotFound,
		},
		{
			name:       "410 Gone maps to ErrNotFound",
			statusCode: http.StatusGone,
			body:       `{"message":"expired"}`,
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
			body:       `{"stellenangebote": [broken`,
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
				_, err := c.GetDetails(context.Background(), "10000-1198161769-S")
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

	_, err := client.GetDetails(ctx, "10000-1198161769-S")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled for in-flight cancelled request, got %v", err)
	}
}
