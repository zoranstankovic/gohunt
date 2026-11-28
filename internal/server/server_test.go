package server_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/server"
)

type stubPinger struct {
	err error
}

func (s stubPinger) Ping(_ context.Context) error {
	return s.err
}

type fakeAuthStore struct {
	usersByEmail map[string]auth.StoredUser
	usersByID    map[string]auth.StoredUser
	sessions     map[string]auth.SessionRecord
	nextID       int
}

func newFakeAuthService() *auth.Service {
	store := &fakeAuthStore{
		usersByEmail: make(map[string]auth.StoredUser),
		usersByID:    make(map[string]auth.StoredUser),
		sessions:     make(map[string]auth.SessionRecord),
	}
	return auth.NewService(store, time.Hour)
}

func (f *fakeAuthStore) CreateUser(_ context.Context, email, passwordHash string) (auth.StoredUser, error) {
	if _, exists := f.usersByEmail[email]; exists {
		return auth.StoredUser{}, auth.ErrEmailTaken
	}
	f.nextID++
	u := auth.StoredUser{
		User: auth.User{
			ID:        fmt.Sprintf("user-%d", f.nextID),
			Email:     email,
			CreatedAt: time.Now().UTC(),
		},
		PasswordHash: passwordHash,
	}
	f.usersByEmail[email] = u
	f.usersByID[u.ID] = u
	return u, nil
}

func (f *fakeAuthStore) GetUserByEmail(_ context.Context, email string) (auth.StoredUser, error) {
	u, ok := f.usersByEmail[email]
	if !ok {
		return auth.StoredUser{}, auth.ErrUserNotFound
	}
	return u, nil
}

func (f *fakeAuthStore) CreateSession(_ context.Context, userID, tokenHash string, expiresAt time.Time) error {
	u, ok := f.usersByID[userID]
	if !ok {
		return auth.ErrUserNotFound
	}
	f.sessions[tokenHash] = auth.SessionRecord{
		User:      u.User,
		TokenHash: tokenHash,
		ExpiresAt: expiresAt,
	}
	return nil
}

func (f *fakeAuthStore) GetSessionWithUserByTokenHash(_ context.Context, tokenHash string) (auth.SessionRecord, error) {
	rec, ok := f.sessions[tokenHash]
	if !ok || !rec.ExpiresAt.After(time.Now().UTC()) {
		return auth.SessionRecord{}, auth.ErrSessionNotFound
	}
	return rec, nil
}

func (f *fakeAuthStore) DeleteSessionByTokenHash(_ context.Context, tokenHash string) error {
	delete(f.sessions, tokenHash)
	return nil
}

func (f *fakeAuthStore) DeleteExpiredSessions(_ context.Context) (int64, error) {
	return 0, nil
}

var csrfInputPattern = regexp.MustCompile(`name="_csrf"[^>]*value="([^"]+)"`)

func extractCSRF(t *testing.T, rec *httptest.ResponseRecorder) (string, *http.Cookie) {
	t.Helper()
	var csrfCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "csrf" {
			csrfCookie = c
			break
		}
	}
	if csrfCookie == nil {
		t.Fatalf("expected csrf cookie in response")
	}
	m := csrfInputPattern.FindStringSubmatch(rec.Body.String())
	if len(m) != 2 {
		t.Fatalf("expected hidden _csrf input in HTML body, got:\n%s", rec.Body.String())
	}
	return m[1], csrfCookie
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestHealthz_OK(t *testing.T) {
	e := server.New(server.Dependencies{
		Pinger:   stubPinger{},
		Auth:     newFakeAuthService(),
		StaticFS: fstest.MapFS{},
	})

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d (body: %s)", rec.Code, rec.Body.String())
	}
}

func TestHealthz_DBUnavailable(t *testing.T) {
	e := server.New(server.Dependencies{
		Pinger:   stubPinger{err: errors.New("connection refused")},
		Auth:     newFakeAuthService(),
		StaticFS: fstest.MapFS{},
	})

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status 503, got %d (body: %s)", rec.Code, rec.Body.String())
	}
}

func TestStatic_ServesStylesheet(t *testing.T) {
	staticFS := fstest.MapFS{
		"css/output.css": &fstest.MapFile{Data: []byte("body { margin: 0; }")},
	}
	e := server.New(server.Dependencies{
		Pinger:   stubPinger{},
		Auth:     newFakeAuthService(),
		StaticFS: staticFS,
	})

	req := httptest.NewRequest(http.MethodGet, "/static/css/output.css", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "margin: 0") {
		t.Errorf("unexpected CSS body: %q", rec.Body.String())
	}
}

func TestProtectedHome_RedirectsUnauthenticatedToLogin(t *testing.T) {
	e := server.New(server.Dependencies{
		Pinger:   stubPinger{},
		Auth:     newFakeAuthService(),
		StaticFS: fstest.MapFS{},
	})

	// Standard browser request
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect to /login, got %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("expected Location /login, got %q", loc)
	}

	// HTMX request
	htmxReq := httptest.NewRequest(http.MethodGet, "/", nil)
	htmxReq.Header.Set("HX-Request", "true")
	htmxRec := httptest.NewRecorder()
	e.ServeHTTP(htmxRec, htmxReq)

	if got := htmxRec.Header().Get("HX-Redirect"); got != "/login" {
		t.Errorf("expected HX-Redirect /login for HTMX request, got %q (status %d)", got, htmxRec.Code)
	}
}

func TestRegister_CreatesUserSetsCookieAndAllowsAuthenticatedHome(t *testing.T) {
	e := server.New(server.Dependencies{
		Pinger:   stubPinger{},
		Auth:     newFakeAuthService(),
		StaticFS: fstest.MapFS{},
	})

	// GET /register
	getReq := httptest.NewRequest(http.MethodGet, "/register", nil)
	getRec := httptest.NewRecorder()
	e.ServeHTTP(getRec, getReq)

	if getRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /register, got %d", getRec.Code)
	}
	csrfToken, csrfCookie := extractCSRF(t, getRec)

	// POST /register
	form := url.Values{
		"email":    {"alice@example.com"},
		"password": {"super-secret-password"},
		"_csrf":    {csrfToken},
	}
	postReq := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(form.Encode()))
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postReq.AddCookie(csrfCookie)
	postRec := httptest.NewRecorder()
	e.ServeHTTP(postRec, postReq)

	if postRec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 after register, got %d (body: %s)", postRec.Code, postRec.Body.String())
	}
	if loc := postRec.Header().Get("Location"); loc != "/" {
		t.Errorf("expected redirect to /, got %q", loc)
	}

	sessionCookie := findCookie(postRec.Result().Cookies(), server.SessionCookieName)
	if sessionCookie == nil {
		t.Fatalf("expected %s cookie after register", server.SessionCookieName)
	}
	if !sessionCookie.HttpOnly {
		t.Errorf("expected session cookie to be HttpOnly")
	}
	if sessionCookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("expected session cookie SameSite=Lax, got %v", sessionCookie.SameSite)
	}

	// Authenticated GET /
	homeReq := httptest.NewRequest(http.MethodGet, "/", nil)
	homeReq.AddCookie(sessionCookie)
	homeRec := httptest.NewRecorder()
	e.ServeHTTP(homeRec, homeReq)

	if homeRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on authenticated GET /, got %d", homeRec.Code)
	}
	body := homeRec.Body.String()
	if !strings.Contains(body, `/static/css/output.css`) {
		t.Errorf("expected Tailwind stylesheet link in response body")
	}
	if !strings.Contains(body, "alice@example.com") {
		t.Errorf("expected authenticated user email in response body")
	}
}

func TestLoginAndLogout_FullHTTPCycle(t *testing.T) {
	authSvc := newFakeAuthService()
	if _, _, err := authSvc.Register(context.Background(), "bob@example.com", "my-secret-pass"); err != nil {
		t.Fatalf("seed user failed: %v", err)
	}

	e := server.New(server.Dependencies{
		Pinger:   stubPinger{},
		Auth:     authSvc,
		StaticFS: fstest.MapFS{},
	})

	// GET /login
	loginPageReq := httptest.NewRequest(http.MethodGet, "/login", nil)
	loginPageRec := httptest.NewRecorder()
	e.ServeHTTP(loginPageRec, loginPageReq)
	csrfToken, csrfCookie := extractCSRF(t, loginPageRec)

	// POST /login
	form := url.Values{
		"email":    {"bob@example.com"},
		"password": {"my-secret-pass"},
		"_csrf":    {csrfToken},
	}
	loginReq := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	loginReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	loginReq.AddCookie(csrfCookie)
	loginRec := httptest.NewRecorder()
	e.ServeHTTP(loginRec, loginReq)

	if loginRec.Code != http.StatusSeeOther || loginRec.Header().Get("Location") != "/" {
		t.Fatalf("expected 303 to /, got %d -> %q", loginRec.Code, loginRec.Header().Get("Location"))
	}
	sessionCookie := findCookie(loginRec.Result().Cookies(), server.SessionCookieName)
	if sessionCookie == nil {
		t.Fatalf("expected session cookie after login")
	}

	// POST /logout via HTMX header token
	logoutReq := httptest.NewRequest(http.MethodPost, "/logout", nil)
	logoutReq.Header.Set("X-CSRF-Token", csrfToken)
	logoutReq.Header.Set("HX-Request", "true")
	logoutReq.AddCookie(csrfCookie)
	logoutReq.AddCookie(sessionCookie)
	logoutRec := httptest.NewRecorder()
	e.ServeHTTP(logoutRec, logoutReq)

	if logoutRec.Header().Get("HX-Redirect") != "/login" {
		t.Fatalf("expected HX-Redirect /login after logout, got %q (status %d)", logoutRec.Header().Get("HX-Redirect"), logoutRec.Code)
	}

	// Reusing old session cookie must now redirect to /login
	afterReq := httptest.NewRequest(http.MethodGet, "/", nil)
	afterReq.AddCookie(sessionCookie)
	afterRec := httptest.NewRecorder()
	e.ServeHTTP(afterRec, afterReq)

	if afterRec.Code != http.StatusSeeOther || afterRec.Header().Get("Location") != "/login" {
		t.Fatalf("expected revoked session to redirect to /login, got %d", afterRec.Code)
	}
}

func TestCSRF_RejectsPostWithoutValidToken(t *testing.T) {
	e := server.New(server.Dependencies{
		Pinger:   stubPinger{},
		Auth:     newFakeAuthService(),
		StaticFS: fstest.MapFS{},
	})

	// Missing token
	form := url.Values{
		"email":    {"eve@example.com"},
		"password": {"super-secret-password"},
	}
	req := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest && rec.Code != http.StatusForbidden {
		t.Fatalf("expected 400 or 403 when CSRF token is missing, got %d", rec.Code)
	}

	// Mismatched/invalid token with valid cookie
	getRec := httptest.NewRecorder()
	e.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/register", nil))
	_, csrfCookie := extractCSRF(t, getRec)

	badForm := url.Values{
		"email":    {"eve@example.com"},
		"password": {"super-secret-password"},
		"_csrf":    {"invalid-token-value"},
	}
	badReq := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(badForm.Encode()))
	badReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badReq.AddCookie(csrfCookie)
	badRec := httptest.NewRecorder()
	e.ServeHTTP(badRec, badReq)

	if badRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when CSRF token is invalid, got %d", badRec.Code)
	}
}
