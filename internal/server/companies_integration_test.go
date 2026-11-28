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
	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/db"
	"github.com/zoranstankovic/gohunt/internal/server"
)

func TestCompaniesCRUDAndCrossUserIsolation_Integration(t *testing.T) {
	ctx := context.Background()

	pgContainer, err := postgres.Run(ctx,
		"postgres:17-alpine",
		postgres.WithDatabase("gohunt_companies_test"),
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

	authSvc := auth.NewService(auth.NewPostgresStore(pool), 24*time.Hour)
	companySvc := company.NewService(company.NewPostgresStore(pool))
	e := server.New(server.Dependencies{
		Pinger:    pool,
		Auth:      authSvc,
		Companies: companySvc,
		StaticFS:  fstest.MapFS{},
	})

	// Register two distinct Users
	_, aliceSession, err := authSvc.Register(ctx, "alice@example.com", "alice-secret-pass")
	if err != nil {
		t.Fatalf("register alice: %v", err)
	}
	aliceCookie := &http.Cookie{Name: server.SessionCookieName, Value: aliceSession.Token}

	_, bobSession, err := authSvc.Register(ctx, "bob@example.com", "bob-secret-pass")
	if err != nil {
		t.Fatalf("register bob: %v", err)
	}
	bobCookie := &http.Cookie{Name: server.SessionCookieName, Value: bobSession.Token}

	// Fetch CSRF token via GET /companies/new
	newReq := httptest.NewRequest(http.MethodGet, "/companies/new", nil)
	newReq.AddCookie(aliceCookie)
	newRec := httptest.NewRecorder()
	e.ServeHTTP(newRec, newReq)
	if newRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /companies/new, got %d", newRec.Code)
	}
	csrfToken, csrfCookie := extractCSRF(t, newRec)

	// 1. Alice creates a Company with a suggested ATS
	createAcmeForm := url.Values{
		"name":        {"  Acme   GmbH "},
		"ats_name":    {"Greenhouse"},
		"careers_url": {"https://boards.greenhouse.io/acme"},
		"website_url": {"https://acme.example"},
		"notes":       {"Backend Go roles"},
		"_csrf":       {csrfToken},
	}
	createRec := submitForm(e, http.MethodPost, "/companies", createAcmeForm, csrfCookie, aliceCookie)
	if createRec.Code != http.StatusSeeOther || !strings.HasPrefix(createRec.Header().Get("Location"), "/companies/") {
		t.Fatalf("expected 303 to /companies/:id, got %d -> %q (body: %s)", createRec.Code, createRec.Header().Get("Location"), createRec.Body.String())
	}
	acmePath := createRec.Header().Get("Location")
	acmeID := strings.TrimPrefix(acmePath, "/companies/")

	// 2. Duplicate normalized name for Alice returns 409 Conflict (Postgres unique constraint)
	dupForm := url.Values{
		"name":  {"acme gmbh"},
		"_csrf": {csrfToken},
	}
	dupRec := submitForm(e, http.MethodPost, "/companies", dupForm, csrfCookie, aliceCookie)
	if dupRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on duplicate Company for same User, got %d", dupRec.Code)
	}

	// 3. Alice creates a second Company with custom free-text ATS and optional URLs omitted
	createCustomForm := url.Values{
		"name":     {"Zephyr Systems"},
		"ats_name": {"Custom Internal Portal"},
		"_csrf":    {csrfToken},
	}
	createCustomRec := submitForm(e, http.MethodPost, "/companies", createCustomForm, csrfCookie, aliceCookie)
	if createCustomRec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 for custom ATS Company, got %d", createCustomRec.Code)
	}
	zephyrPath := createCustomRec.Header().Get("Location")

	// 4. Bob CAN create a Company with the exact same name ("Acme GmbH") — proves per-User unique scope
	bobCreateRec := submitForm(e, http.MethodPost, "/companies", url.Values{
		"name":     {"Acme GmbH"},
		"ats_name": {"Lever"},
		"_csrf":    {csrfToken},
	}, csrfCookie, bobCookie)
	if bobCreateRec.Code != http.StatusSeeOther {
		t.Fatalf("expected Bob to be allowed same Company name as Alice, got %d (body: %s)", bobCreateRec.Code, bobCreateRec.Body.String())
	}

	// 5. Search & List for Alice returns only Alice's matching Companies (and escapes LIKE wildcards)
	searchReq := httptest.NewRequest(http.MethodGet, "/companies?q=internal", nil)
	searchReq.Header.Set("HX-Request", "true")
	searchReq.Header.Set("HX-Target", "companies-list")
	searchReq.AddCookie(aliceCookie)
	searchRec := httptest.NewRecorder()
	e.ServeHTTP(searchRec, searchReq)
	if searchRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on search, got %d", searchRec.Code)
	}
	if !strings.Contains(searchRec.Body.String(), "Zephyr Systems") || strings.Contains(searchRec.Body.String(), "Acme") {
		t.Errorf("expected only Zephyr Systems in search by custom ATS, got:\n%s", searchRec.Body.String())
	}

	wildcardReq := httptest.NewRequest(http.MethodGet, "/companies?q=%25", nil)
	wildcardReq.Header.Set("HX-Request", "true")
	wildcardReq.Header.Set("HX-Target", "companies-list")
	wildcardReq.AddCookie(aliceCookie)
	wildcardRec := httptest.NewRecorder()
	e.ServeHTTP(wildcardRec, wildcardReq)
	if strings.Contains(wildcardRec.Body.String(), "Acme") || strings.Contains(wildcardRec.Body.String(), "Zephyr") || !strings.Contains(wildcardRec.Body.String(), "No Companies match") {
		t.Errorf("literal percent search must not match all rows as SQL wildcard, got:\n%s", wildcardRec.Body.String())
	}

	// 6. Invalid UUID returns 404 Not Found cleanly
	badIDReq := httptest.NewRequest(http.MethodGet, "/companies/not-a-valid-uuid", nil)
	badIDReq.AddCookie(aliceCookie)
	badIDRec := httptest.NewRecorder()
	e.ServeHTTP(badIDRec, badIDReq)
	if badIDRec.Code != http.StatusNotFound {
		t.Errorf("expected 404 for malformed Company UUID, got %d", badIDRec.Code)
	}

	// 7. Cross-User isolation: Bob CANNOT list, search, view, edit, or delete Alice's Companies
	bobListCheckReq := httptest.NewRequest(http.MethodGet, "/companies", nil)
	bobListCheckReq.Header.Set("HX-Request", "true")
	bobListCheckReq.Header.Set("HX-Target", "companies-list")
	bobListCheckReq.AddCookie(bobCookie)
	bobListCheckRec := httptest.NewRecorder()
	e.ServeHTTP(bobListCheckRec, bobListCheckReq)
	if bobListCheckRec.Code != http.StatusOK || strings.Contains(bobListCheckRec.Body.String(), "Zephyr Systems") || strings.Contains(bobListCheckRec.Body.String(), "Greenhouse") {
		t.Errorf("Bob's /companies list must not include Alice's Companies")
	}

	bobSearchAliceReq := httptest.NewRequest(http.MethodGet, "/companies?q=Zephyr", nil)
	bobSearchAliceReq.Header.Set("HX-Request", "true")
	bobSearchAliceReq.Header.Set("HX-Target", "companies-list")
	bobSearchAliceReq.AddCookie(bobCookie)
	bobSearchAliceRec := httptest.NewRecorder()
	e.ServeHTTP(bobSearchAliceRec, bobSearchAliceReq)
	if bobSearchAliceRec.Code != http.StatusOK || strings.Contains(bobSearchAliceRec.Body.String(), "Zephyr Systems") {
		t.Errorf("Bob's /companies search must not return Alice's Companies")
	}

	bobViewReq := httptest.NewRequest(http.MethodGet, acmePath, nil)
	bobViewReq.AddCookie(bobCookie)
	bobViewRec := httptest.NewRecorder()
	e.ServeHTTP(bobViewRec, bobViewReq)
	if bobViewRec.Code != http.StatusNotFound {
		t.Errorf("expected 404 when Bob views Alice's Company, got %d", bobViewRec.Code)
	}

	bobEditFormReq := httptest.NewRequest(http.MethodGet, acmePath+"/edit", nil)
	bobEditFormReq.AddCookie(bobCookie)
	bobEditFormRec := httptest.NewRecorder()
	e.ServeHTTP(bobEditFormRec, bobEditFormReq)
	if bobEditFormRec.Code != http.StatusNotFound {
		t.Errorf("expected 404 when Bob loads edit form for Alice's Company, got %d", bobEditFormRec.Code)
	}

	bobEditRec := submitForm(e, http.MethodPost, acmePath, url.Values{
		"name":     {"Hijacked Name"},
		"ats_name": {"Workday"},
		"_csrf":    {csrfToken},
	}, csrfCookie, bobCookie)
	if bobEditRec.Code != http.StatusNotFound {
		t.Errorf("expected 404 when Bob tries to edit Alice's Company, got %d", bobEditRec.Code)
	}

	bobDelReq := httptest.NewRequest(http.MethodDelete, acmePath, nil)
	bobDelReq.Header.Set("X-CSRF-Token", csrfToken)
	bobDelReq.AddCookie(csrfCookie)
	bobDelReq.AddCookie(bobCookie)
	bobDelRec := httptest.NewRecorder()
	e.ServeHTTP(bobDelRec, bobDelReq)
	if bobDelRec.Code != http.StatusNotFound {
		t.Errorf("expected 404 when Bob tries to delete Alice's Company, got %d", bobDelRec.Code)
	}

	bobPostDelRec := submitForm(e, http.MethodPost, acmePath+"/delete", url.Values{"_csrf": {csrfToken}}, csrfCookie, bobCookie)
	if bobPostDelRec.Code != http.StatusNotFound {
		t.Errorf("expected 404 when Bob tries POST delete on Alice's Company, got %d", bobPostDelRec.Code)
	}

	// Confirm Alice's Company is completely unchanged after Bob's attempts
	aliceDetailReq := httptest.NewRequest(http.MethodGet, acmePath, nil)
	aliceDetailReq.AddCookie(aliceCookie)
	aliceDetailRec := httptest.NewRecorder()
	e.ServeHTTP(aliceDetailRec, aliceDetailReq)
	if aliceDetailRec.Code != http.StatusOK || !strings.Contains(aliceDetailRec.Body.String(), "Greenhouse") || strings.Contains(aliceDetailRec.Body.String(), "Hijacked") {
		t.Fatalf("Alice's Company should remain intact after Bob's unauthorized attempts (status %d)", aliceDetailRec.Code)
	}

	// 8. Alice edits her own Company and changes persist in Postgres
	editRec := submitForm(e, http.MethodPost, acmePath, url.Values{
		"name":        {"Acme Cloud GmbH"},
		"ats_name":    {"Personio"},
		"careers_url": {"https://acme.jobs.personio.de"},
		"website_url": {"https://acme.cloud"},
		"notes":       {"Updated notes"},
		"_csrf":       {csrfToken},
	}, csrfCookie, aliceCookie)
	if editRec.Code != http.StatusSeeOther || editRec.Header().Get("Location") != acmePath {
		t.Fatalf("expected 303 to %s on update, got %d -> %q", acmePath, editRec.Code, editRec.Header().Get("Location"))
	}

	updatedDetailReq := httptest.NewRequest(http.MethodGet, acmePath, nil)
	updatedDetailReq.AddCookie(aliceCookie)
	updatedDetailRec := httptest.NewRecorder()
	e.ServeHTTP(updatedDetailRec, updatedDetailReq)
	for _, want := range []string{"Acme Cloud GmbH", "Personio", "https://acme.jobs.personio.de", "Updated notes"} {
		if !strings.Contains(updatedDetailRec.Body.String(), want) {
			t.Errorf("expected %q in updated Company detail page", want)
		}
	}

	// 9. Alice deletes both of her Companies (via POST /delete and HTMX DELETE)
	postDelRec := submitForm(e, http.MethodPost, acmePath+"/delete", url.Values{"_csrf": {csrfToken}}, csrfCookie, aliceCookie)
	if postDelRec.Code != http.StatusSeeOther || postDelRec.Header().Get("Location") != "/companies" {
		t.Fatalf("expected 303 to /companies on POST delete, got %d -> %q", postDelRec.Code, postDelRec.Header().Get("Location"))
	}

	afterDelReq := httptest.NewRequest(http.MethodGet, acmePath, nil)
	afterDelReq.AddCookie(aliceCookie)
	afterDelRec := httptest.NewRecorder()
	e.ServeHTTP(afterDelRec, afterDelReq)
	if afterDelRec.Code != http.StatusNotFound {
		t.Errorf("expected 404 after Alice deleted %s, got %d", acmeID, afterDelRec.Code)
	}

	htmxDelReq := httptest.NewRequest(http.MethodDelete, zephyrPath, nil)
	htmxDelReq.Header.Set("X-CSRF-Token", csrfToken)
	htmxDelReq.Header.Set("HX-Request", "true")
	htmxDelReq.Header.Set("HX-Target", "companies-list")
	htmxDelReq.AddCookie(csrfCookie)
	htmxDelReq.AddCookie(aliceCookie)
	htmxDelRec := httptest.NewRecorder()
	e.ServeHTTP(htmxDelRec, htmxDelReq)
	if htmxDelRec.Code != http.StatusOK || !strings.Contains(htmxDelRec.Body.String(), "No Companies yet") {
		t.Fatalf("expected 200 with empty-state list on HTMX delete of Alice's last Company, got %d", htmxDelRec.Code)
	}

	// Bob's Company must still exist in Postgres
	bobListReq := httptest.NewRequest(http.MethodGet, "/companies", nil)
	bobListReq.AddCookie(bobCookie)
	bobListRec := httptest.NewRecorder()
	e.ServeHTTP(bobListRec, bobListReq)
	if bobListRec.Code != http.StatusOK || !strings.Contains(bobListRec.Body.String(), "Acme GmbH") {
		t.Errorf("Bob's Company must remain unaffected when Alice deletes hers")
	}
}

func submitForm(e http.Handler, method, path string, form url.Values, csrfCookie, sessionCookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(csrfCookie)
	req.AddCookie(sessionCookie)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}
