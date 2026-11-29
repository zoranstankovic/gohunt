package server_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/savedsearch"
	"github.com/zoranstankovic/gohunt/internal/server"
	workersync "github.com/zoranstankovic/gohunt/internal/sync"
)

type fakeSavedSearchStore struct {
	items  map[string]savedsearch.SavedSearch
	order  []string
	nextID int
}

func newFakeSavedSearchStore() *fakeSavedSearchStore {
	return &fakeSavedSearchStore{
		items: make(map[string]savedsearch.SavedSearch),
	}
}

func (f *fakeSavedSearchStore) Create(_ context.Context, userID string, rec savedsearch.CreateRecord) (savedsearch.SavedSearch, error) {
	f.nextID++
	now := time.Now().UTC()
	var nextSync *time.Time
	if rec.NextSyncAt != nil {
		t := rec.NextSyncAt.UTC()
		nextSync = &t
	}
	s := savedsearch.SavedSearch{
		ID:                  fmt.Sprintf("ss-%d", f.nextID),
		UserID:              userID,
		Name:                rec.Name,
		Source:              rec.Source,
		QueryWas:            rec.QueryWas,
		QueryWo:             rec.QueryWo,
		RadiusKm:            rec.RadiusKm,
		IncludeTempAgency:   rec.IncludeTempAgency,
		SyncIntervalMinutes: rec.SyncIntervalMinutes,
		Enabled:             rec.Enabled,
		NextSyncAt:          nextSync,
		CreatedAt:           now,
		UpdatedAt:           now,
	}
	f.items[s.ID] = s
	f.order = append([]string{s.ID}, f.order...)
	return s, nil
}

func (f *fakeSavedSearchStore) GetByID(_ context.Context, userID, id string) (savedsearch.SavedSearch, error) {
	s, ok := f.items[id]
	if !ok || s.UserID != userID {
		return savedsearch.SavedSearch{}, savedsearch.ErrNotFound
	}
	return s, nil
}

func (f *fakeSavedSearchStore) ListByUser(_ context.Context, userID string) ([]savedsearch.SavedSearch, error) {
	var out []savedsearch.SavedSearch
	for _, id := range f.order {
		if s, ok := f.items[id]; ok && s.UserID == userID {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeSavedSearchStore) Update(_ context.Context, userID, id string, rec savedsearch.UpdateRecord) (savedsearch.SavedSearch, error) {
	s, ok := f.items[id]
	if !ok || s.UserID != userID {
		return savedsearch.SavedSearch{}, savedsearch.ErrNotFound
	}
	s.Name = rec.Name
	s.QueryWas = rec.QueryWas
	s.QueryWo = rec.QueryWo
	s.RadiusKm = rec.RadiusKm
	s.IncludeTempAgency = rec.IncludeTempAgency
	s.SyncIntervalMinutes = rec.SyncIntervalMinutes
	s.Enabled = rec.Enabled
	if !s.Enabled {
		s.NextSyncAt = nil
	} else if s.NextSyncAt == nil {
		now := time.Now().UTC()
		s.NextSyncAt = &now
	}
	f.items[id] = s
	return s, nil
}

func (f *fakeSavedSearchStore) ToggleEnabled(_ context.Context, userID, id string) (savedsearch.SavedSearch, error) {
	s, ok := f.items[id]
	if !ok || s.UserID != userID {
		return savedsearch.SavedSearch{}, savedsearch.ErrNotFound
	}
	s.Enabled = !s.Enabled
	if s.Enabled {
		now := time.Now().UTC()
		s.NextSyncAt = &now
	} else {
		s.NextSyncAt = nil
	}
	f.items[id] = s
	return s, nil
}

func (f *fakeSavedSearchStore) Delete(_ context.Context, userID, id string) error {
	s, ok := f.items[id]
	if !ok || s.UserID != userID {
		return savedsearch.ErrNotFound
	}
	delete(f.items, id)
	return nil
}

type fakeSyncer struct {
	syncNowFn func(ctx context.Context, userID, searchID string) (workersync.Summary, error)
}

func (f *fakeSyncer) SyncNow(ctx context.Context, userID, searchID string) (workersync.Summary, error) {
	if f.syncNowFn != nil {
		return f.syncNowFn(ctx, userID, searchID)
	}
	return workersync.Summary{}, nil
}

func newTestServerWithSavedSearches(t *testing.T, syncer server.SavedSearchSyncer) (http.Handler, *auth.Service, *savedsearch.Service, *fakeSavedSearchStore) {
	t.Helper()
	authSvc := newFakeAuthService()
	ssStore := newFakeSavedSearchStore()
	ssSvc := savedsearch.NewService(ssStore)
	e := server.New(server.Dependencies{
		Auth:          authSvc,
		SavedSearches: ssSvc,
		Syncer:        syncer,
		StaticFS:      fstest.MapFS{},
	})
	return e, authSvc, ssSvc, ssStore
}

func postSavedSearchForm(e http.Handler, path string, form url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func TestSavedSearches_RequiresAuthentication(t *testing.T) {
	e, _, _, _ := newTestServerWithSavedSearches(t, &fakeSyncer{})

	req := httptest.NewRequest(http.MethodGet, "/saved-searches", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("expected redirect to /login for unauthenticated user, got %d -> %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestSavedSearches_CRUDToggleSyncNowAndIsolation(t *testing.T) {
	now := time.Date(2026, 11, 29, 14, 0, 0, 0, time.UTC)
	var store *fakeSavedSearchStore
	var nextSyncErr error
	syncer := &fakeSyncer{
		syncNowFn: func(ctx context.Context, userID, searchID string) (workersync.Summary, error) {
			s, err := store.GetByID(ctx, userID, searchID)
			if err != nil {
				return workersync.Summary{}, err
			}
			if nextSyncErr != nil {
				if errors.Is(nextSyncErr, workersync.ErrSyncInProgress) {
					return workersync.Summary{}, workersync.ErrSyncInProgress
				}
				s.LastError = nextSyncErr.Error()
				store.items[s.ID] = s
				return workersync.Summary{Search: s, Recorded: true, Err: nextSyncErr}, nextSyncErr
			}
			nextAt := now.Add(time.Duration(s.SyncIntervalMinutes) * time.Minute)
			s.LastSyncedAt = &now
			s.NextSyncAt = &nextAt
			s.LastError = ""
			store.items[s.ID] = s
			return workersync.Summary{
				Search:   s,
				Recorded: true,
				Found:    3,
				Imported: 2,
				Skipped:  1,
			}, nil
		},
	}

	e, authSvc, _, ssStore := newTestServerWithSavedSearches(t, syncer)
	store = ssStore

	_, aliceSession, _ := authSvc.Register(context.Background(), "alice@example.com", "secret-pass-1")
	aliceCookie := &http.Cookie{Name: server.SessionCookieName, Value: aliceSession.Token}

	_, bobSession, _ := authSvc.Register(context.Background(), "bob@example.com", "secret-pass-2")
	bobCookie := &http.Cookie{Name: server.SessionCookieName, Value: bobSession.Token}

	// Fetch CSRF token from /saved-searches/new
	newReq := httptest.NewRequest(http.MethodGet, "/saved-searches/new", nil)
	newReq.AddCookie(aliceCookie)
	newRec := httptest.NewRecorder()
	e.ServeHTTP(newRec, newReq)
	if newRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /saved-searches/new, got %d", newRec.Code)
	}
	csrfToken, csrfCookie := extractCSRF(t, newRec)

	// 1. Validation error (missing criteria) returns 422
	invalidRec := postSavedSearchForm(e, "/saved-searches", url.Values{
		"name":                  {"Empty Criteria"},
		"sync_interval_minutes": {"60"},
		"_csrf":                 {csrfToken},
	}, csrfCookie, aliceCookie)
	if invalidRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for missing criteria, got %d", invalidRec.Code)
	}

	// 2. Create Saved Search succeeds and redirects to /saved-searches
	createRec := postSavedSearchForm(e, "/saved-searches", url.Values{
		"name":                  {"Go Backend Berlin"},
		"query_was":             {"Go Backend"},
		"query_wo":              {"Berlin"},
		"radius_km":             {"25"},
		"exclude_temp":          {"true"},
		"sync_interval_minutes": {"180"},
		"enabled":               {"true"},
		"_csrf":                 {csrfToken},
	}, csrfCookie, aliceCookie)
	if createRec.Code != http.StatusSeeOther || createRec.Header().Get("Location") != "/saved-searches" {
		t.Fatalf("expected 303 -> /saved-searches, got %d -> %q (body: %s)", createRec.Code, createRec.Header().Get("Location"), createRec.Body.String())
	}

	// 3. List renders the newly created Saved Search
	listReq := httptest.NewRequest(http.MethodGet, "/saved-searches", nil)
	listReq.AddCookie(aliceCookie)
	listRec := httptest.NewRecorder()
	e.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "Go Backend Berlin") {
		t.Fatalf("expected Saved Search on list page, got status %d", listRec.Code)
	}

	// 4. Edit & Update Saved Search
	editReq := httptest.NewRequest(http.MethodGet, "/saved-searches/ss-1/edit", nil)
	editReq.AddCookie(aliceCookie)
	editRec := httptest.NewRecorder()
	e.ServeHTTP(editRec, editReq)
	if editRec.Code != http.StatusOK || !strings.Contains(editRec.Body.String(), "Go Backend Berlin") {
		t.Fatalf("expected 200 on edit page, got %d", editRec.Code)
	}

	updateRec := postSavedSearchForm(e, "/saved-searches/ss-1", url.Values{
		"name":                  {"Senior Go Berlin"},
		"query_was":             {"Senior Go"},
		"query_wo":              {"Berlin"},
		"radius_km":             {"50"},
		"sync_interval_minutes": {"360"},
		"enabled":               {"true"},
		"_csrf":                 {csrfToken},
	}, csrfCookie, aliceCookie)
	if updateRec.Code != http.StatusSeeOther || updateRec.Header().Get("Location") != "/saved-searches" {
		t.Fatalf("expected 303 on update, got %d", updateRec.Code)
	}

	// 5. HTMX Toggle disables and returns updated card partial
	toggleReq := httptest.NewRequest(http.MethodPost, "/saved-searches/ss-1/toggle", strings.NewReader(url.Values{
		"_csrf": {csrfToken},
	}.Encode()))
	toggleReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	toggleReq.Header.Set("HX-Request", "true")
	toggleReq.AddCookie(csrfCookie)
	toggleReq.AddCookie(aliceCookie)
	toggleRec := httptest.NewRecorder()
	e.ServeHTTP(toggleRec, toggleReq)
	if toggleRec.Code != http.StatusOK || !strings.Contains(toggleRec.Body.String(), "Paused") {
		t.Fatalf("expected 200 with Paused badge on HTMX toggle, got %d (body: %s)", toggleRec.Code, toggleRec.Body.String())
	}

	// 6. HTMX "Sync now" triggers sync and updates card partial with import count
	syncReq := httptest.NewRequest(http.MethodPost, "/saved-searches/ss-1/sync", strings.NewReader(url.Values{
		"_csrf": {csrfToken},
	}.Encode()))
	syncReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	syncReq.Header.Set("HX-Request", "true")
	syncReq.AddCookie(csrfCookie)
	syncReq.AddCookie(aliceCookie)
	syncRec := httptest.NewRecorder()
	e.ServeHTTP(syncRec, syncReq)
	if syncRec.Code != http.StatusOK || !strings.Contains(syncRec.Body.String(), "Imported 2 new") {
		t.Fatalf("expected 200 with import summary on HTMX Sync now, got %d (body: %s)", syncRec.Code, syncRec.Body.String())
	}

	// 7. HTMX "Sync now" when already in progress returns 409 with message
	nextSyncErr = workersync.ErrSyncInProgress
	busyReq := httptest.NewRequest(http.MethodPost, "/saved-searches/ss-1/sync", strings.NewReader(url.Values{
		"_csrf": {csrfToken},
	}.Encode()))
	busyReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	busyReq.Header.Set("HX-Request", "true")
	busyReq.AddCookie(csrfCookie)
	busyReq.AddCookie(aliceCookie)
	busyRec := httptest.NewRecorder()
	e.ServeHTTP(busyRec, busyReq)
	if busyRec.Code != http.StatusConflict || !strings.Contains(busyRec.Body.String(), "already running") {
		t.Fatalf("expected 409 Conflict when sync already in progress, got %d (body: %s)", busyRec.Code, busyRec.Body.String())
	}
	// 7b. HTMX "Sync now" when upstream fails renders card with Last sync error
	nextSyncErr = errors.New("upstream 503 unavailable")
	errSyncReq := httptest.NewRequest(http.MethodPost, "/saved-searches/ss-1/sync", strings.NewReader(url.Values{
		"_csrf": {csrfToken},
	}.Encode()))
	errSyncReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	errSyncReq.Header.Set("HX-Request", "true")
	errSyncReq.AddCookie(csrfCookie)
	errSyncReq.AddCookie(aliceCookie)
	errSyncRec := httptest.NewRecorder()
	e.ServeHTTP(errSyncRec, errSyncReq)
	if errSyncRec.Code != http.StatusOK || !strings.Contains(errSyncRec.Body.String(), "upstream 503 unavailable") {
		t.Fatalf("expected 200 with Last sync error on HTMX Sync now failure, got %d (body: %s)", errSyncRec.Code, errSyncRec.Body.String())
	}
	nextSyncErr = nil

	// 8. Per-User isolation: Bob gets 404 on Alice's Saved Search sync, toggle, edit, and delete
	bobCSRFReq := httptest.NewRequest(http.MethodGet, "/saved-searches", nil)
	bobCSRFReq.AddCookie(bobCookie)
	bobCSRFRec := httptest.NewRecorder()
	e.ServeHTTP(bobCSRFRec, bobCSRFReq)
	bobCSRF, bobCSRFCookie := extractCSRF(t, bobCSRFRec)

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/saved-searches/ss-1/edit"},
		{http.MethodPost, "/saved-searches/ss-1/toggle"},
		{http.MethodPost, "/saved-searches/ss-1/sync"},
		{http.MethodDelete, "/saved-searches/ss-1"},
	} {
		var req *http.Request
		switch tc.method {
		case http.MethodGet:
			req = httptest.NewRequest(tc.method, tc.path, nil)
		case http.MethodDelete:
			req = httptest.NewRequest(tc.method, tc.path, nil)
			req.Header.Set("X-CSRF-Token", bobCSRF)
			req.AddCookie(bobCSRFCookie)
		default:
			req = httptest.NewRequest(tc.method, tc.path, strings.NewReader(url.Values{"_csrf": {bobCSRF}}.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.AddCookie(bobCSRFCookie)
		}
		req.AddCookie(bobCookie)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("expected 404 when Bob accesses %s %s, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// 9. Alice deletes her Saved Search via HTMX
	delReq := httptest.NewRequest(http.MethodDelete, "/saved-searches/ss-1", nil)
	delReq.Header.Set("HX-Request", "true")
	delReq.Header.Set("HX-Target", "saved-searches-list")
	delReq.Header.Set("X-CSRF-Token", csrfToken)
	delReq.AddCookie(csrfCookie)
	delReq.AddCookie(aliceCookie)
	delRec := httptest.NewRecorder()
	e.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK || !strings.Contains(delRec.Body.String(), "No Saved Searches yet") {
		t.Fatalf("expected 200 with empty list after HTMX delete, got %d (body: %s)", delRec.Code, delRec.Body.String())
	}
}
