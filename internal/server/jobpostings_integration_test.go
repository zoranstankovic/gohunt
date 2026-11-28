//go:build integration

package server_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"golang.org/x/time/rate"

	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/db"
	"github.com/zoranstankovic/gohunt/internal/jobposting"
	"github.com/zoranstankovic/gohunt/internal/jobsource/arbeitsagentur"
	"github.com/zoranstankovic/gohunt/internal/server"
)

func TestJobPostings_LiveSearchImportDeduplicationAutoMatchAndManual_Integration(t *testing.T) {
	ctx := context.Background()

	pgContainer, err := postgres.Run(ctx,
		"postgres:17-alpine",
		postgres.WithDatabase("gohunt_jobpostings_test"),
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

	// Mock Agentur für Arbeit API over httptest.NewServer
	refDirect1 := "10001-1004064225-S"
	refDirect2 := "10001-2000000002-S"
	refRetail := "13644-267284-S"

	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/pc/v6/jobs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ergebnisliste": []map[string]any{
					{
						"referenznummer":              refDirect1,
						"stellenangebotsTitel":        "Backend-Softwareentwickler Python (m/w/d)",
						"firma":                       "Nordlicht Energie GmbH",
						"arbeitgeberKundennummerHash": "anonHashDirectEmployer001=",
						"stellenlokationen":           []map[string]any{{"adresse": map[string]any{"plz": "10115", "ort": "Berlin"}}},
						"veroeffentlichungszeitraum":  map[string]any{"von": "2026-11-24"},
					},
					{
						"referenznummer":              refDirect2,
						"stellenangebotsTitel":        "Platform Engineer Go (m/w/d)",
						"firma":                       "Nordlicht Energy Group",
						"arbeitgeberKundennummerHash": "anonHashDirectEmployer001=",
						"stellenlokationen":           []map[string]any{{"adresse": map[string]any{"plz": "10115", "ort": "Berlin"}}},
						"veroeffentlichungszeitraum":  map[string]any{"von": "2026-11-25"},
					},
					{
						"referenznummer":              refRetail,
						"stellenangebotsTitel":        "Java Softwareentwickler (m/w/d)",
						"firma":                       "  example   retail solutions gmbh ",
						"arbeitgeberKundennummerHash": "anonHashRetail002=",
						"stellenlokationen":           []map[string]any{{"adresse": map[string]any{"plz": "10178", "ort": "Berlin"}}},
						"veroeffentlichungszeitraum":  map[string]any{"von": "2026-11-26"},
						"externeURL":                  "https://jobs.partner.example/p267284",
					},
				},
				"maxErgebnisse": 3,
				"page":          1,
				"size":          25,
			})
		case strings.HasPrefix(r.URL.Path, "/pc/v4/jobdetails/"):
			encoded := strings.TrimPrefix(r.URL.Path, "/pc/v4/jobdetails/")
			rawID, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				http.Error(w, "bad refnr", http.StatusBadRequest)
				return
			}
			switch string(rawID) {
			case refDirect1:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"referenznummer":              refDirect1,
					"stellenangebotsTitel":        "Backend-Softwareentwickler Python (m/w/d)",
					"stellenangebotsBeschreibung": "Full preserved Python FastAPI backend snapshot.",
					"firma":                       "Nordlicht Energie GmbH",
					"arbeitgeberKundennummerHash": "anonHashDirectEmployer001=",
					"stellenlokationen":           []map[string]any{{"adresse": map[string]any{"plz": "10115", "ort": "Berlin"}}},
					"veroeffentlichungszeitraum":  map[string]any{"von": "2026-11-24"},
				})
			case refDirect2:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"referenznummer":              refDirect2,
					"stellenangebotsTitel":        "Platform Engineer Go (m/w/d)",
					"stellenangebotsBeschreibung": "Full preserved Go platform engineering snapshot.",
					"firma":                       "Nordlicht Energy Group",
					"arbeitgeberKundennummerHash": "anonHashDirectEmployer001=",
					"stellenlokationen":           []map[string]any{{"adresse": map[string]any{"plz": "10115", "ort": "Berlin"}}},
					"veroeffentlichungszeitraum":  map[string]any{"von": "2026-11-25"},
				})
			case refRetail:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"referenznummer":              refRetail,
					"stellenangebotsTitel":        "Java Softwareentwickler (m/w/d)",
					"stellenangebotsBeschreibung": "Full preserved Java retail platform snapshot.",
					"firma":                       "  example   retail solutions gmbh ",
					"arbeitgeberKundennummerHash": "anonHashRetail002=",
					"stellenlokationen":           []map[string]any{{"adresse": map[string]any{"plz": "10178", "ort": "Berlin"}}},
					"veroeffentlichungszeitraum":  map[string]any{"von": "2026-11-26"},
					"externeURL":                  "https://jobs.partner.example/p267284",
				})
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAPI.Close()

	authSvc := auth.NewService(auth.NewPostgresStore(pool), 24*time.Hour)
	companySvc := company.NewService(company.NewPostgresStore(pool))
	aaClient := arbeitsagentur.NewClient(
		arbeitsagentur.WithBaseURL(mockAPI.URL),
		arbeitsagentur.WithRateLimit(rate.Inf, 1),
	)
	postingStore := jobposting.NewPostgresStore(pool)
	postingSvc := jobposting.NewService(postingStore, companySvc, aaClient)

	e := server.New(server.Dependencies{
		Pinger:      pool,
		Auth:        authSvc,
		Companies:   companySvc,
		JobPostings: postingSvc,
		StaticFS:    fstest.MapFS{},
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

	// Pre-create a manual Company for Alice to test normalized_name auto-matching & hash backfill
	preExistingRetail, err := companySvc.Create(ctx, alice.ID, company.Input{
		Name:    "Example Retail Solutions GmbH",
		ATSName: "Personio",
	})
	if err != nil {
		t.Fatalf("seed retail company: %v", err)
	}

	// Fetch CSRF token from /search
	searchPageReq := httptest.NewRequest(http.MethodGet, "/search", nil)
	searchPageReq.AddCookie(aliceCookie)
	searchPageRec := httptest.NewRecorder()
	e.ServeHTTP(searchPageRec, searchPageReq)
	if searchPageRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /search, got %d", searchPageRec.Code)
	}
	csrfToken, csrfCookie := extractCSRF(t, searchPageRec)

	// 1. Live Search via HTMX returns Agentur für Arbeit results
	liveReq := httptest.NewRequest(http.MethodGet, "/search?q=Softwareentwickler&location=Berlin&submitted=1", nil)
	liveReq.Header.Set("HX-Request", "true")
	liveReq.Header.Set("HX-Target", "search-results")
	liveReq.AddCookie(aliceCookie)
	liveRec := httptest.NewRecorder()
	e.ServeHTTP(liveRec, liveReq)
	if liveRec.Code != http.StatusOK || !strings.Contains(liveRec.Body.String(), "Backend-Softwareentwickler Python (m/w/d)") {
		t.Fatalf("expected Live Search HTMX results, got status %d", liveRec.Code)
	}

	// 2. Import refDirect1 via HTTP (HTMX) -> creates Nordlicht Energie GmbH & stores full description
	import1Req := httptest.NewRequest(http.MethodPost, "/search/import", strings.NewReader(url.Values{
		"external_id": {refDirect1},
		"_csrf":       {csrfToken},
	}.Encode()))
	import1Req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	import1Req.Header.Set("HX-Request", "true")
	import1Req.AddCookie(csrfCookie)
	import1Req.AddCookie(aliceCookie)
	import1Rec := httptest.NewRecorder()
	e.ServeHTTP(import1Rec, import1Req)
	if import1Rec.Code != http.StatusOK || !strings.Contains(import1Rec.Body.String(), "Imported") {
		t.Fatalf("expected 200 with Imported badge on first import, got %d (body: %s)", import1Rec.Code, import1Rec.Body.String())
	}

	// 3. Re-importing refDirect1 via service AND directly against Postgres store is idempotent (no duplicate row)
	firstStored, err := postingStore.GetByExternalID(ctx, alice.ID, arbeitsagentur.SourceName, refDirect1)
	if err != nil {
		t.Fatalf("GetByExternalID failed: %v", err)
	}
	reimportRes, err := postingSvc.ImportExternal(ctx, alice.ID, refDirect1)
	if err != nil {
		t.Fatalf("re-import via service failed: %v", err)
	}
	if reimportRes.Created || reimportRes.Posting.ID != firstStored.ID {
		t.Errorf("expected idempotent service re-import returning %s (Created=false), got %s (Created=%v)", firstStored.ID, reimportRes.Posting.ID, reimportRes.Created)
	}
	// Directly exercise Postgres ON CONFLICT (user_id, source, external_id) WHERE external_id IS NOT NULL DO NOTHING
	dupStoreRow, created, err := postingStore.Import(ctx, alice.ID, jobposting.ImportRecord{
		CompanyID:   firstStored.CompanyID,
		CompanyName: firstStored.CompanyName,
		Source:      arbeitsagentur.SourceName,
		ExternalID:  refDirect1,
		Title:       "Mutated Title Should Not Overwrite",
		Description: "Mutated Description Should Not Overwrite",
	})
	if err != nil {
		t.Fatalf("direct PostgresStore.Import duplicate failed: %v", err)
	}
	if created || dupStoreRow.ID != firstStored.ID || dupStoreRow.Description != "Full preserved Python FastAPI backend snapshot." {
		t.Errorf("expected Postgres unique constraint deduplication preserving snapshot, got created=%v id=%s desc=%q", created, dupStoreRow.ID, dupStoreRow.Description)
	}

	// 4. Company auto-matching by external_employer_hash first (even though firma changed to "Nordlicht Energy Group")
	import2Res, err := postingSvc.ImportExternal(ctx, alice.ID, refDirect2)
	if err != nil {
		t.Fatalf("import refDirect2 failed: %v", err)
	}
	if import2Res.Posting.CompanyID != firstStored.CompanyID {
		t.Errorf("expected refDirect2 to auto-match Company %s by external_employer_hash, got %s", firstStored.CompanyID, import2Res.Posting.CompanyID)
	}

	// 5. Company auto-matching by normalized_name fallback + external_employer_hash backfill
	importRetailRes, err := postingSvc.ImportExternal(ctx, alice.ID, refRetail)
	if err != nil {
		t.Fatalf("import refRetail failed: %v", err)
	}
	if importRetailRes.Posting.CompanyID != preExistingRetail.ID {
		t.Errorf("expected refRetail to auto-match existing Company %s by normalized_name, got %s", preExistingRetail.ID, importRetailRes.Posting.CompanyID)
	}
	updatedRetailCo, err := companySvc.Get(ctx, alice.ID, preExistingRetail.ID)
	if err != nil {
		t.Fatalf("get updated retail company: %v", err)
	}
	if updatedRetailCo.ExternalEmployerHash != "anonHashRetail002=" {
		t.Errorf("expected external_employer_hash backfilled in Postgres, got %q", updatedRetailCo.ExternalEmployerHash)
	}

	// Confirm Alice still has only 2 Companies total (Example Retail Solutions + Nordlicht Energie)
	aliceCompanies, err := companySvc.List(ctx, alice.ID, "")
	if err != nil {
		t.Fatalf("list alice companies: %v", err)
	}
	if len(aliceCompanies) != 2 {
		t.Errorf("expected 2 total Companies after auto-matching, got %d", len(aliceCompanies))
	}

	// 6. Manual Job Posting creation: one linked to existing Company + one creating a new Company
	// Proves partial unique index allows multiple manual rows with external_id IS NULL.
	manual1Rec := submitForm(e, http.MethodPost, "/postings", url.Values{
		"company_id":   {preExistingRetail.ID},
		"title":        {"Staff Go Architect"},
		"location":     {"Berlin (Remote)"},
		"external_url": {"https://retail.example/careers/staff-go"},
		"published_at": {"2026-11-27"},
		"description":  {"Preserved manual description for Staff Go Architect."},
		"_csrf":        {csrfToken},
	}, csrfCookie, aliceCookie)
	if manual1Rec.Code != http.StatusSeeOther || !strings.HasPrefix(manual1Rec.Header().Get("Location"), "/postings/") {
		t.Fatalf("expected 303 on manual posting 1, got %d -> %q (body: %s)", manual1Rec.Code, manual1Rec.Header().Get("Location"), manual1Rec.Body.String())
	}
	manual1Path := manual1Rec.Header().Get("Location")

	manual2Rec := submitForm(e, http.MethodPost, "/postings", url.Values{
		"new_company_name": {"Zephyr Cloud AG"},
		"title":            {"Principal Distributed Systems Engineer"},
		"description":      {"Preserved manual description for Zephyr Cloud AG."},
		"_csrf":            {csrfToken},
	}, csrfCookie, aliceCookie)
	if manual2Rec.Code != http.StatusSeeOther || !strings.HasPrefix(manual2Rec.Header().Get("Location"), "/postings/") {
		t.Fatalf("expected 303 on manual posting 2, got %d -> %q (body: %s)", manual2Rec.Code, manual2Rec.Header().Get("Location"), manual2Rec.Body.String())
	}

	// 7. Job Posting detail page displays preserved full description text
	detailReq := httptest.NewRequest(http.MethodGet, manual1Path, nil)
	detailReq.AddCookie(aliceCookie)
	detailRec := httptest.NewRecorder()
	e.ServeHTTP(detailRec, detailReq)
	if detailRec.Code != http.StatusOK || !strings.Contains(detailRec.Body.String(), "Preserved manual description for Staff Go Architect.") {
		t.Fatalf("expected preserved description on %s, got status %d", manual1Path, detailRec.Code)
	}

	// 8. Company detail page lists all linked Job Postings (both imported postings for Nordlicht)
	nordlichtReq := httptest.NewRequest(http.MethodGet, "/companies/"+firstStored.CompanyID, nil)
	nordlichtReq.AddCookie(aliceCookie)
	nordlichtRec := httptest.NewRecorder()
	e.ServeHTTP(nordlichtRec, nordlichtReq)
	if nordlichtRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on Nordlicht detail page, got %d", nordlichtRec.Code)
	}
	nordlichtBody := nordlichtRec.Body.String()
	for _, want := range []string{"Backend-Softwareentwickler Python (m/w/d)", "Platform Engineer Go (m/w/d)"} {
		if !strings.Contains(nordlichtBody, want) {
			t.Errorf("expected %q listed on Nordlicht Company detail page", want)
		}
	}

	// 9. Per-User isolation: Bob can import the same external_id independently, and cannot view Alice's posting
	bobImportRes, err := postingSvc.ImportExternal(ctx, bob.ID, refDirect1)
	if err != nil {
		t.Fatalf("Bob importing same external_id should succeed: %v", err)
	}
	if !bobImportRes.Created || bobImportRes.Posting.ID == firstStored.ID {
		t.Errorf("expected Bob to get a distinct JobPosting row, got %+v", bobImportRes)
	}

	bobViewAliceReq := httptest.NewRequest(http.MethodGet, manual1Path, nil)
	bobViewAliceReq.AddCookie(bobCookie)
	bobViewAliceRec := httptest.NewRecorder()
	e.ServeHTTP(bobViewAliceRec, bobViewAliceReq)
	if bobViewAliceRec.Code != http.StatusNotFound {
		t.Errorf("expected 404 when Bob views Alice's Job Posting, got %d", bobViewAliceRec.Code)
	}
}
