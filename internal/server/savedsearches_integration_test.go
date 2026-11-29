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
	"sync/atomic"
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
	"github.com/zoranstankovic/gohunt/internal/savedsearch"
	"github.com/zoranstankovic/gohunt/internal/server"
	workersync "github.com/zoranstankovic/gohunt/internal/sync"
)

func TestSavedSearches_BackgroundSyncDeduplicationSyncNowAndErrors_Integration(t *testing.T) {
	ctx := context.Background()

	pgContainer, err := postgres.Run(ctx,
		"postgres:17-alpine",
		postgres.WithDatabase("gohunt_savedsearches_test"),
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

	// Mock Agentur für Arbeit API with dynamic phase switching
	const (
		refDismissed = "10001-7000000001-S"
		refSaved     = "10001-7000000002-S"
		refFresh     = "10001-7000000003-S"
	)

	var phase atomic.Int32 // 0: initial 2 postings, 1: includes refFresh too, 2: upstream 503
	var detailsCallsForDismissed atomic.Int32
	var detailsCallsForSaved atomic.Int32

	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if phase.Load() == 2 {
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/pc/v6/jobs":
			items := []map[string]any{
				{
					"referenznummer":              refDismissed,
					"stellenangebotsTitel":        "Backend Go Engineer (Dismissed Candidate)",
					"firma":                       "Alpha Cloud GmbH",
					"arbeitgeberKundennummerHash": "hashAlpha01=",
					"stellenlokationen":           []map[string]any{{"adresse": map[string]any{"plz": "10115", "ort": "Berlin"}}},
					"veroeffentlichungszeitraum":  map[string]any{"von": "2026-11-28"},
				},
				{
					"referenznummer":              refSaved,
					"stellenangebotsTitel":        "Staff Go Engineer (Saved Candidate)",
					"firma":                       "Beta Systems AG",
					"arbeitgeberKundennummerHash": "hashBeta02=",
					"stellenlokationen":           []map[string]any{{"adresse": map[string]any{"plz": "10117", "ort": "Berlin"}}},
					"veroeffentlichungszeitraum":  map[string]any{"von": "2026-11-28"},
				},
			}
			if phase.Load() == 1 {
				items = append(items, map[string]any{
					"referenznummer":              refFresh,
					"stellenangebotsTitel":        "Principal Platform Engineer Go",
					"firma":                       "Gamma Tech GmbH",
					"arbeitgeberKundennummerHash": "hashGamma03=",
					"stellenlokationen":           []map[string]any{{"adresse": map[string]any{"plz": "10178", "ort": "Berlin"}}},
					"veroeffentlichungszeitraum":  map[string]any{"von": "2026-11-29"},
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ergebnisliste": items,
				"maxErgebnisse": len(items),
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
			case refDismissed:
				detailsCallsForDismissed.Add(1)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"referenznummer":              refDismissed,
					"stellenangebotsTitel":        "Backend Go Engineer (Dismissed Candidate)",
					"stellenangebotsBeschreibung": "Full description for dismissed role.",
					"firma":                       "Alpha Cloud GmbH",
					"arbeitgeberKundennummerHash": "hashAlpha01=",
					"stellenlokationen":           []map[string]any{{"adresse": map[string]any{"plz": "10115", "ort": "Berlin"}}},
				})
			case refSaved:
				detailsCallsForSaved.Add(1)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"referenznummer":              refSaved,
					"stellenangebotsTitel":        "Staff Go Engineer (Saved Candidate)",
					"stellenangebotsBeschreibung": "Full description for saved role.",
					"firma":                       "Beta Systems AG",
					"arbeitgeberKundennummerHash": "hashBeta02=",
					"stellenlokationen":           []map[string]any{{"adresse": map[string]any{"plz": "10117", "ort": "Berlin"}}},
				})
			case refFresh:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"referenznummer":              refFresh,
					"stellenangebotsTitel":        "Principal Platform Engineer Go",
					"stellenangebotsBeschreibung": "Full description for freshly discovered role.",
					"firma":                       "Gamma Tech GmbH",
					"arbeitgeberKundennummerHash": "hashGamma03=",
					"stellenlokationen":           []map[string]any{{"adresse": map[string]any{"plz": "10178", "ort": "Berlin"}}},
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
	savedSearchStore := savedsearch.NewPostgresStore(pool)
	savedSearchSvc := savedsearch.NewService(savedSearchStore)
	worker := workersync.NewWorker(
		savedSearchStore,
		postingSvc,
		workersync.WithPollInterval(25*time.Millisecond),
	)

	e := server.New(server.Dependencies{
		Pinger:        pool,
		Auth:          authSvc,
		Companies:     companySvc,
		JobPostings:   postingSvc,
		SavedSearches: savedSearchSvc,
		Syncer:        worker,
		StaticFS:      fstest.MapFS{},
	})

	alice, aliceSession, err := authSvc.Register(ctx, "alice-ss@example.com", "alice-secret-pass")
	if err != nil {
		t.Fatalf("register alice: %v", err)
	}
	aliceCookie := &http.Cookie{Name: server.SessionCookieName, Value: aliceSession.Token}

	_, bobSession, err := authSvc.Register(ctx, "bob-ss@example.com", "bob-secret-pass")
	if err != nil {
		t.Fatalf("register bob: %v", err)
	}
	bobCookie := &http.Cookie{Name: server.SessionCookieName, Value: bobSession.Token}

	// Fetch CSRF token
	newPageReq := httptest.NewRequest(http.MethodGet, "/saved-searches/new", nil)
	newPageReq.AddCookie(aliceCookie)
	newPageRec := httptest.NewRecorder()
	e.ServeHTTP(newPageRec, newPageReq)
	if newPageRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /saved-searches/new, got %d", newPageRec.Code)
	}
	csrfToken, csrfCookie := extractCSRF(t, newPageRec)

	// 1. Alice creates an enabled Saved Search via HTTP
	createRec := submitForm(e, http.MethodPost, "/saved-searches", url.Values{
		"name":                  {"Go Roles Berlin"},
		"query_was":             {"Go"},
		"query_wo":              {"Berlin"},
		"radius_km":             {"25"},
		"exclude_temp":          {"true"},
		"sync_interval_minutes": {"60"},
		"enabled":               {"true"},
		"_csrf":                 {csrfToken},
	}, csrfCookie, aliceCookie)
	if createRec.Code != http.StatusSeeOther || createRec.Header().Get("Location") != "/saved-searches" {
		t.Fatalf("expected 303 on create, got %d -> %q", createRec.Code, createRec.Header().Get("Location"))
	}

	searches, err := savedSearchSvc.List(ctx, alice.ID)
	if err != nil || len(searches) != 1 {
		t.Fatalf("expected 1 saved search for alice, got %d (err=%v)", len(searches), err)
	}
	searchID := searches[0].ID

	// 2. Start background worker and verify it automatically syncs the due Saved Search
	workerCtx, cancelWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		worker.Run(workerCtx)
	}()

	deadline := time.Now().Add(5 * time.Second)
	var synced savedsearch.SavedSearch
	for time.Now().Before(deadline) {
		synced, err = savedSearchSvc.Get(ctx, alice.ID, searchID)
		if err == nil && synced.LastSyncedAt != nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if synced.LastSyncedAt == nil {
		cancelWorker()
		<-workerDone
		t.Fatal("timed out waiting for background worker to sync due Saved Search")
	}
	if synced.NextSyncAt == nil || !synced.NextSyncAt.After(*synced.LastSyncedAt) {
		t.Errorf("expected NextSyncAt after LastSyncedAt, got last=%v next=%v", synced.LastSyncedAt, synced.NextSyncAt)
	}
	if synced.LastError != "" {
		t.Errorf("expected empty LastError after clean sync, got %q", synced.LastError)
	}

	// Shut down background worker cleanly and verify it exits promptly
	cancelWorker()
	select {
	case <-workerDone:
	case <-time.After(3 * time.Second):
		t.Fatal("background worker did not shut down cleanly")
	}

	// Verify both postings were imported with Triage Status = New
	postings, err := postingSvc.ListByUser(ctx, alice.ID)
	if err != nil || len(postings) != 2 {
		t.Fatalf("expected 2 imported job postings, got %d (err=%v)", len(postings), err)
	}
	for _, p := range postings {
		if p.TriageStatus != jobposting.StatusNew {
			t.Errorf("expected imported posting %s to have TriageStatus=new, got %q", p.ExternalID, p.TriageStatus)
		}
	}

	// 3. Mark refDismissed as 'dismissed' and refSaved as 'saved', add refFresh to API, and click "Sync now" via HTMX
	if _, err := pool.Exec(ctx, `UPDATE job_postings SET triage_status = 'dismissed' WHERE user_id = $1 AND external_id = $2`, alice.ID, refDismissed); err != nil {
		t.Fatalf("mark posting dismissed: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE job_postings SET triage_status = 'saved' WHERE user_id = $1 AND external_id = $2`, alice.ID, refSaved); err != nil {
		t.Fatalf("mark posting saved: %v", err)
	}

	phase.Store(1)
	syncNowReq := httptest.NewRequest(http.MethodPost, "/saved-searches/"+searchID+"/sync", strings.NewReader(url.Values{
		"_csrf": {csrfToken},
	}.Encode()))
	syncNowReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	syncNowReq.Header.Set("HX-Request", "true")
	syncNowReq.AddCookie(csrfCookie)
	syncNowReq.AddCookie(aliceCookie)
	syncNowRec := httptest.NewRecorder()
	e.ServeHTTP(syncNowRec, syncNowReq)
	if syncNowRec.Code != http.StatusOK || !strings.Contains(syncNowRec.Body.String(), "Imported 1 new") {
		t.Fatalf("expected 200 with 'Imported 1 new' on HTMX Sync now, got %d (body: %s)", syncNowRec.Code, syncNowRec.Body.String())
	}

	// Verify dismissed and saved postings kept their status and were never re-fetched or duplicated
	dismissedRow, err := postingStore.GetByExternalID(ctx, alice.ID, arbeitsagentur.SourceName, refDismissed)
	if err != nil || dismissedRow.TriageStatus != jobposting.StatusDismissed {
		t.Errorf("expected dismissed posting to remain dismissed, got %+v (err=%v)", dismissedRow, err)
	}
	savedRow, err := postingStore.GetByExternalID(ctx, alice.ID, arbeitsagentur.SourceName, refSaved)
	if err != nil || savedRow.TriageStatus != jobposting.StatusSaved {
		t.Errorf("expected saved posting to remain saved, got %+v (err=%v)", savedRow, err)
	}
	freshRow, err := postingStore.GetByExternalID(ctx, alice.ID, arbeitsagentur.SourceName, refFresh)
	if err != nil || freshRow.TriageStatus != jobposting.StatusNew {
		t.Errorf("expected fresh posting imported as new, got %+v (err=%v)", freshRow, err)
	}
	if detailsCallsForDismissed.Load() != 1 || detailsCallsForSaved.Load() != 1 {
		t.Errorf("expected GetDetails never re-called for already-imported postings, got dismissed=%d saved=%d",
			detailsCallsForDismissed.Load(), detailsCallsForSaved.Load())
	}

	// 4. Upstream error during "Sync now" records last_error in Postgres and renders it via HTMX
	beforeErr, err := savedSearchSvc.Get(ctx, alice.ID, searchID)
	if err != nil {
		t.Fatalf("get saved search before error: %v", err)
	}
	phase.Store(2)
	errSyncReq := httptest.NewRequest(http.MethodPost, "/saved-searches/"+searchID+"/sync", strings.NewReader(url.Values{
		"_csrf": {csrfToken},
	}.Encode()))
	errSyncReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	errSyncReq.Header.Set("HX-Request", "true")
	errSyncReq.AddCookie(csrfCookie)
	errSyncReq.AddCookie(aliceCookie)
	errSyncRec := httptest.NewRecorder()
	e.ServeHTTP(errSyncRec, errSyncReq)
	if errSyncRec.Code != http.StatusOK || !strings.Contains(errSyncRec.Body.String(), "Last sync error:") {
		t.Fatalf("expected 200 with recorded error banner, got %d (body: %s)", errSyncRec.Code, errSyncRec.Body.String())
	}

	afterErr, err := savedSearchSvc.Get(ctx, alice.ID, searchID)
	if err != nil {
		t.Fatalf("get saved search after error: %v", err)
	}
	if afterErr.LastError == "" {
		t.Error("expected LastError persisted in Postgres after upstream 503")
	}
	if afterErr.LastSyncedAt == nil || !afterErr.LastSyncedAt.Equal(*beforeErr.LastSyncedAt) {
		t.Errorf("expected previous LastSyncedAt %v preserved on upstream failure, got %v", beforeErr.LastSyncedAt, afterErr.LastSyncedAt)
	}

	// 5. Per-User isolation: Bob gets 404 on Alice's Saved Search
	bobReq := httptest.NewRequest(http.MethodGet, "/saved-searches/"+searchID+"/edit", nil)
	bobReq.AddCookie(bobCookie)
	bobRec := httptest.NewRecorder()
	e.ServeHTTP(bobRec, bobReq)
	if bobRec.Code != http.StatusNotFound {
		t.Errorf("expected 404 when Bob accesses Alice's Saved Search, got %d", bobRec.Code)
	}

	// 6. Toggle and Delete Alice's Saved Search
	toggleReq := httptest.NewRequest(http.MethodPost, "/saved-searches/"+searchID+"/toggle", strings.NewReader(url.Values{
		"_csrf": {csrfToken},
	}.Encode()))
	toggleReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	toggleReq.Header.Set("HX-Request", "true")
	toggleReq.AddCookie(csrfCookie)
	toggleReq.AddCookie(aliceCookie)
	toggleRec := httptest.NewRecorder()
	e.ServeHTTP(toggleRec, toggleReq)
	if toggleRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on toggle, got %d", toggleRec.Code)
	}
	paused, err := savedSearchSvc.Get(ctx, alice.ID, searchID)
	if err != nil || paused.Enabled || paused.NextSyncAt != nil {
		t.Errorf("expected paused Saved Search with nil NextSyncAt, got enabled=%v next=%v err=%v", paused.Enabled, paused.NextSyncAt, err)
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/saved-searches/"+searchID, nil)
	delReq.Header.Set("HX-Request", "true")
	delReq.Header.Set("HX-Target", "saved-searches-list")
	delReq.Header.Set("X-CSRF-Token", csrfToken)
	delReq.AddCookie(csrfCookie)
	delReq.AddCookie(aliceCookie)
	delRec := httptest.NewRecorder()
	e.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK || !strings.Contains(delRec.Body.String(), "No Saved Searches yet") {
		t.Fatalf("expected 200 with empty list after delete, got %d", delRec.Code)
	}
}
