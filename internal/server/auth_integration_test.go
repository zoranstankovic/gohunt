//go:build integration

package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/db"
	"github.com/zoranstankovic/gohunt/internal/server"
)

func TestAuthLifecycleAndPostgresSessions_Integration(t *testing.T) {
	ctx := context.Background()

	pgContainer, err := postgres.Run(ctx,
		"postgres:17-alpine",
		postgres.WithDatabase("gohunt_auth_test"),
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

	store := auth.NewPostgresStore(pool)
	authSvc := auth.NewService(store, 24*time.Hour)
	e := server.New(server.Dependencies{
		Pinger:   pool,
		Auth:     authSvc,
		StaticFS: fstest.MapFS{},
	})

	// 1. Unauthenticated GET / redirects to /login
	unauthRec := httptest.NewRecorder()
	e.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, "/", nil))
	if unauthRec.Code != http.StatusSeeOther || unauthRec.Header().Get("Location") != "/login" {
		t.Fatalf("expected unauthenticated / to redirect to /login, got %d -> %q", unauthRec.Code, unauthRec.Header().Get("Location"))
	}

	// 2. Register a new User
	regPageRec := httptest.NewRecorder()
	e.ServeHTTP(regPageRec, httptest.NewRequest(http.MethodGet, "/register", nil))
	csrfToken, csrfCookie := extractCSRF(t, regPageRec)

	regForm := url.Values{
		"email":    {"zoran@example.com"},
		"password": {"very-secure-password"},
		"_csrf":    {csrfToken},
	}
	regReq := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(regForm.Encode()))
	regReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	regReq.AddCookie(csrfCookie)
	regRec := httptest.NewRecorder()
	e.ServeHTTP(regRec, regReq)

	if regRec.Code != http.StatusSeeOther || regRec.Header().Get("Location") != "/" {
		t.Fatalf("expected 303 redirect to /, got %d (body: %s)", regRec.Code, regRec.Body.String())
	}
	sessionCookie := findCookie(regRec.Result().Cookies(), server.SessionCookieName)
	if sessionCookie == nil {
		t.Fatalf("expected session cookie after registration")
	}

	// Verify password is stored as Argon2id hash and session token is stored hashed in Postgres
	var storedPasswordHash string
	if err := pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE email = $1`, "zoran@example.com").Scan(&storedPasswordHash); err != nil {
		t.Fatalf("query user password_hash: %v", err)
	}
	if !strings.HasPrefix(storedPasswordHash, "$argon2id$") {
		t.Errorf("expected argon2id password hash in Postgres, got %q", storedPasswordHash)
	}

	var storedTokenHash string
	if err := pool.QueryRow(ctx, `SELECT token_hash FROM sessions LIMIT 1`).Scan(&storedTokenHash); err != nil {
		t.Fatalf("query session token_hash: %v", err)
	}
	if storedTokenHash == sessionCookie.Value {
		t.Fatalf("raw session token must not be stored in Postgres")
	}
	if storedTokenHash != auth.HashToken(sessionCookie.Value) {
		t.Errorf("stored token_hash does not match SHA-256 of cookie token")
	}

	// 3. Duplicate registration returns 409 Conflict
	dupReq := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(regForm.Encode()))
	dupReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	dupReq.AddCookie(csrfCookie)
	dupRec := httptest.NewRecorder()
	e.ServeHTTP(dupRec, dupReq)
	if dupRec.Code != http.StatusConflict {
		t.Errorf("expected 409 Conflict for duplicate email, got %d", dupRec.Code)
	}

	// 4. Stay authenticated across reloads
	homeReq := httptest.NewRequest(http.MethodGet, "/", nil)
	homeReq.AddCookie(sessionCookie)
	homeRec := httptest.NewRecorder()
	e.ServeHTTP(homeRec, homeReq)
	if homeRec.Code != http.StatusOK || !strings.Contains(homeRec.Body.String(), "zoran@example.com") {
		t.Fatalf("expected authenticated 200 on /, got %d", homeRec.Code)
	}

	// 5. Log out revokes session
	logoutForm := url.Values{"_csrf": {csrfToken}}
	logoutReq := httptest.NewRequest(http.MethodPost, "/logout", strings.NewReader(logoutForm.Encode()))
	logoutReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	logoutReq.AddCookie(csrfCookie)
	logoutReq.AddCookie(sessionCookie)
	logoutRec := httptest.NewRecorder()
	e.ServeHTTP(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusSeeOther || logoutRec.Header().Get("Location") != "/login" {
		t.Fatalf("expected 303 to /login on logout, got %d -> %q", logoutRec.Code, logoutRec.Header().Get("Location"))
	}

	afterLogoutReq := httptest.NewRequest(http.MethodGet, "/", nil)
	afterLogoutReq.AddCookie(sessionCookie)
	afterLogoutRec := httptest.NewRecorder()
	e.ServeHTTP(afterLogoutRec, afterLogoutReq)
	if afterLogoutRec.Code != http.StatusSeeOther || afterLogoutRec.Header().Get("Location") != "/login" {
		t.Fatalf("expected redirect to /login after logout, got %d", afterLogoutRec.Code)
	}

	// 6. Log back in with email + password
	loginForm := url.Values{
		"email":    {"zoran@example.com"},
		"password": {"very-secure-password"},
		"_csrf":    {csrfToken},
	}
	loginReq := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(loginForm.Encode()))
	loginReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	loginReq.AddCookie(csrfCookie)
	loginRec := httptest.NewRecorder()
	e.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusSeeOther || loginRec.Header().Get("Location") != "/" {
		t.Fatalf("expected 303 to / on login, got %d", loginRec.Code)
	}
	newSessionCookie := findCookie(loginRec.Result().Cookies(), server.SessionCookieName)
	if newSessionCookie == nil {
		t.Fatalf("expected new session cookie after login")
	}

	// 7. Expired session cleanup removes only expired sessions
	user, err := authSvc.ValidateSession(ctx, newSessionCookie.Value)
	if err != nil {
		t.Fatalf("ValidateSession failed: %v", err)
	}
	if err := store.CreateSession(ctx, user.ID, auth.HashToken("expired-token"), time.Now().UTC().Add(-time.Hour)); err != nil {
		t.Fatalf("seed expired session: %v", err)
	}
	deleted, err := authSvc.CleanupExpiredSessions(ctx)
	if err != nil {
		t.Fatalf("CleanupExpiredSessions failed: %v", err)
	}
	if deleted != 1 {
		t.Errorf("expected 1 expired session deleted, got %d", deleted)
	}
	if _, err := authSvc.ValidateSession(ctx, newSessionCookie.Value); err != nil {
		t.Errorf("active session should remain valid after cleanup, got err: %v", err)
	}
}
