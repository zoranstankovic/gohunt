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

	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/server"
)

type fakeCompanyStore struct {
	companies map[string]company.Company
	nextID    int
}

func newFakeCompanyService() *company.Service {
	return company.NewService(&fakeCompanyStore{
		companies: make(map[string]company.Company),
	})
}

func (f *fakeCompanyStore) Create(_ context.Context, userID string, params company.CreateRecord) (company.Company, error) {
	for _, existing := range f.companies {
		if existing.UserID == userID && existing.NormalizedName == params.NormalizedName {
			return company.Company{}, company.ErrDuplicateName
		}
	}
	f.nextID++
	now := time.Now().UTC()
	c := company.Company{
		ID:                   fmt.Sprintf("company-%d", f.nextID),
		UserID:               userID,
		Name:                 params.Name,
		NormalizedName:       params.NormalizedName,
		ExternalEmployerHash: params.ExternalEmployerHash,
		ATSName:              params.ATSName,
		CareersURL:           params.CareersURL,
		WebsiteURL:           params.WebsiteURL,
		Notes:                params.Notes,
		CreatedAt:            now,
		UpdatedAt:            now,
	}
	f.companies[c.ID] = c
	return c, nil
}

func (f *fakeCompanyStore) GetByID(_ context.Context, userID, id string) (company.Company, error) {
	c, ok := f.companies[id]
	if !ok || c.UserID != userID {
		return company.Company{}, company.ErrNotFound
	}
	return c, nil
}

func (f *fakeCompanyStore) ListByUser(_ context.Context, userID string) ([]company.Company, error) {
	var out []company.Company
	for _, c := range f.companies {
		if c.UserID == userID {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeCompanyStore) SearchByUser(_ context.Context, userID, query string) ([]company.Company, error) {
	q := strings.ToLower(query)
	var out []company.Company
	for _, c := range f.companies {
		if c.UserID != userID {
			continue
		}
		if strings.Contains(strings.ToLower(c.Name), q) || strings.Contains(strings.ToLower(c.ATSName), q) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeCompanyStore) Update(_ context.Context, userID, id string, params company.UpdateRecord) (company.Company, error) {
	existing, ok := f.companies[id]
	if !ok || existing.UserID != userID {
		return company.Company{}, company.ErrNotFound
	}
	for _, other := range f.companies {
		if other.UserID == userID && other.ID != id && other.NormalizedName == params.NormalizedName {
			return company.Company{}, company.ErrDuplicateName
		}
	}
	existing.Name = params.Name
	existing.NormalizedName = params.NormalizedName
	existing.ATSName = params.ATSName
	existing.CareersURL = params.CareersURL
	existing.WebsiteURL = params.WebsiteURL
	existing.Notes = params.Notes
	existing.UpdatedAt = time.Now().UTC()
	f.companies[id] = existing
	return existing, nil
}

func (f *fakeCompanyStore) Delete(_ context.Context, userID, id string) error {
	existing, ok := f.companies[id]
	if !ok || existing.UserID != userID {
		return company.ErrNotFound
	}
	delete(f.companies, id)
	return nil
}

func (f *fakeCompanyStore) GetByExternalEmployerHash(_ context.Context, userID, hash string) (company.Company, error) {
	for _, c := range f.companies {
		if c.UserID == userID && c.ExternalEmployerHash == hash {
			return c, nil
		}
	}
	return company.Company{}, company.ErrNotFound
}

func (f *fakeCompanyStore) GetByNormalizedName(_ context.Context, userID, normalizedName string) (company.Company, error) {
	for _, c := range f.companies {
		if c.UserID == userID && c.NormalizedName == normalizedName {
			return c, nil
		}
	}
	return company.Company{}, company.ErrNotFound
}

func (f *fakeCompanyStore) SetExternalEmployerHash(_ context.Context, userID, id, hash string) (company.Company, error) {
	existing, ok := f.companies[id]
	if !ok || existing.UserID != userID {
		return company.Company{}, company.ErrNotFound
	}
	if existing.ExternalEmployerHash == "" {
		existing.ExternalEmployerHash = hash
		existing.UpdatedAt = time.Now().UTC()
		f.companies[id] = existing
	}
	return existing, nil
}

func registerUserAndCookie(t *testing.T, authSvc *auth.Service, email string) (auth.User, *http.Cookie) {
	t.Helper()
	user, sess, err := authSvc.Register(context.Background(), email, "strong-secret-password")
	if err != nil {
		t.Fatalf("register %s: %v", email, err)
	}
	return user, &http.Cookie{Name: server.SessionCookieName, Value: sess.Token}
}

func TestCompanies_ListRequiresAuthAndSupportsHTMXSearch(t *testing.T) {
	authSvc := newFakeAuthService()
	companySvc := newFakeCompanyService()
	e := server.New(server.Dependencies{
		Pinger:    stubPinger{},
		Auth:      authSvc,
		Companies: companySvc,
		StaticFS:  fstest.MapFS{},
	})

	// Unauthenticated GET /companies redirects to /login
	unauthRec := httptest.NewRecorder()
	e.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, "/companies", nil))
	if unauthRec.Code != http.StatusSeeOther || unauthRec.Header().Get("Location") != "/login" {
		t.Fatalf("expected 303 to /login for unauthenticated /companies, got %d -> %q", unauthRec.Code, unauthRec.Header().Get("Location"))
	}

	userA, cookieA := registerUserAndCookie(t, authSvc, "alice@example.com")
	userB, _ := registerUserAndCookie(t, authSvc, "bob@example.com")

	if _, err := companySvc.Create(context.Background(), userA.ID, company.Input{
		Name:       "Acme GmbH",
		ATSName:    "Greenhouse",
		CareersURL: "https://boards.greenhouse.io/acme",
	}); err != nil {
		t.Fatalf("seed acme: %v", err)
	}
	if _, err := companySvc.Create(context.Background(), userA.ID, company.Input{
		Name:    "Beta AG",
		ATSName: "Personio",
	}); err != nil {
		t.Fatalf("seed beta: %v", err)
	}
	if _, err := companySvc.Create(context.Background(), userB.ID, company.Input{
		Name:    "Secret Corp",
		ATSName: "Lever",
	}); err != nil {
		t.Fatalf("seed bob company: %v", err)
	}

	// Full page GET /companies shows only User A's Companies
	req := httptest.NewRequest(http.MethodGet, "/companies", nil)
	req.AddCookie(cookieA)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /companies, got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Acme GmbH") || !strings.Contains(body, "Beta AG") {
		t.Errorf("expected User A's companies in list page")
	}
	if strings.Contains(body, "Secret Corp") {
		t.Errorf("must not leak User B's company in User A's list page")
	}
	if !strings.Contains(body, `/static/js/htmx.min.js`) {
		t.Errorf("expected local htmx.min.js script tag in layout")
	}

	// HTMX search returns partial list (no full HTML layout) filtered by query
	searchReq := httptest.NewRequest(http.MethodGet, "/companies?q=personio", nil)
	searchReq.Header.Set("HX-Request", "true")
	searchReq.Header.Set("HX-Target", "companies-list")
	searchReq.AddCookie(cookieA)
	searchRec := httptest.NewRecorder()
	e.ServeHTTP(searchRec, searchReq)

	if searchRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on HTMX search, got %d", searchRec.Code)
	}
	partial := searchRec.Body.String()
	if strings.Contains(partial, "<!doctype html>") || strings.Contains(partial, "<!DOCTYPE html>") {
		t.Errorf("expected partial HTML swap for HTMX search, got full document")
	}
	if !strings.Contains(partial, "Beta AG") || strings.Contains(partial, "Acme GmbH") {
		t.Errorf("expected only Beta AG in filtered HTMX partial, got:\n%s", partial)
	}
	if !strings.Contains(partial, "Clear search") {
		t.Errorf("expected synchronized Clear search link inside HTMX partial")
	}
}

func TestCompanies_CreateFormValidationSuggestedATSAndHTMXSwap(t *testing.T) {
	authSvc := newFakeAuthService()
	companySvc := newFakeCompanyService()
	e := server.New(server.Dependencies{
		Pinger:    stubPinger{},
		Auth:      authSvc,
		Companies: companySvc,
		StaticFS:  fstest.MapFS{},
	})

	_, sessionCookie := registerUserAndCookie(t, authSvc, "alice@example.com")

	// GET /companies/new includes all suggested ATS options
	newReq := httptest.NewRequest(http.MethodGet, "/companies/new", nil)
	newReq.AddCookie(sessionCookie)
	newRec := httptest.NewRecorder()
	e.ServeHTTP(newRec, newReq)

	if newRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /companies/new, got %d", newRec.Code)
	}
	csrfToken, csrfCookie := extractCSRF(t, newRec)
	newBody := newRec.Body.String()
	for _, ats := range []string{"Greenhouse", "Lever", "Personio", "Workday", "Ashby", "SmartRecruiters", "BambooHR", "Teamtailor", "Recruitee"} {
		if !strings.Contains(newBody, ats) {
			t.Errorf("expected suggested ATS %q in create form", ats)
		}
	}

	// POST /companies without CSRF token is rejected
	noCSRFReq := httptest.NewRequest(http.MethodPost, "/companies", strings.NewReader(url.Values{"name": {"Acme"}}.Encode()))
	noCSRFReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	noCSRFReq.AddCookie(sessionCookie)
	noCSRFRec := httptest.NewRecorder()
	e.ServeHTTP(noCSRFRec, noCSRFReq)
	if noCSRFRec.Code != http.StatusBadRequest && noCSRFRec.Code != http.StatusForbidden {
		t.Fatalf("expected 400 or 403 when CSRF token missing on POST /companies, got %d", noCSRFRec.Code)
	}

	// POST /companies with blank name via HTMX returns 422 partial form
	invalidForm := url.Values{
		"name":        {"   "},
		"careers_url": {"https://boards.greenhouse.io/acme"},
		"_csrf":       {csrfToken},
	}
	invalidReq := httptest.NewRequest(http.MethodPost, "/companies", strings.NewReader(invalidForm.Encode()))
	invalidReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	invalidReq.Header.Set("HX-Request", "true")
	invalidReq.Header.Set("HX-Target", "company-form")
	invalidReq.AddCookie(csrfCookie)
	invalidReq.AddCookie(sessionCookie)
	invalidRec := httptest.NewRecorder()
	e.ServeHTTP(invalidRec, invalidReq)

	if invalidRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for blank Company name, got %d", invalidRec.Code)
	}
	if strings.Contains(invalidRec.Body.String(), "<!doctype html>") || strings.Contains(invalidRec.Body.String(), "<!DOCTYPE html>") {
		t.Errorf("expected partial form on HTMX validation error")
	}
	if !strings.Contains(invalidRec.Body.String(), `role="alert"`) {
		t.Errorf("expected accessible alert message in validation error response")
	}

	// Invalid careers_url flags only careers_url with aria-invalid="true", not website_url
	badURLForm := url.Values{
		"name":        {"Acme GmbH"},
		"careers_url": {"javascript:alert(1)"},
		"website_url": {"https://acme.example"},
		"_csrf":       {csrfToken},
	}
	badURLReq := httptest.NewRequest(http.MethodPost, "/companies", strings.NewReader(badURLForm.Encode()))
	badURLReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badURLReq.Header.Set("HX-Request", "true")
	badURLReq.Header.Set("HX-Target", "company-form")
	badURLReq.AddCookie(csrfCookie)
	badURLReq.AddCookie(sessionCookie)
	badURLRec := httptest.NewRecorder()
	e.ServeHTTP(badURLRec, badURLReq)

	if badURLRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for invalid careers_url, got %d", badURLRec.Code)
	}
	badURLBody := badURLRec.Body.String()
	careersIdx := strings.Index(badURLBody, `id="company-careers-url"`)
	websiteIdx := strings.Index(badURLBody, `id="company-website-url"`)
	if careersIdx == -1 || websiteIdx == -1 {
		t.Fatalf("expected both URL inputs in validation response")
	}
	if !strings.Contains(badURLBody[careersIdx:websiteIdx], `aria-invalid="true"`) {
		t.Errorf("expected careers_url input to be marked aria-invalid=true")
	}
	if !strings.Contains(badURLBody[websiteIdx:], `aria-invalid="false"`) {
		t.Errorf("expected website_url input to remain aria-invalid=false")
	}

	// POST /companies with valid data creates Company and redirects to detail page
	validForm := url.Values{
		"name":        {"Acme GmbH"},
		"ats_name":    {"Custom In-House ATS"},
		"careers_url": {"https://acme.example/careers"},
		"website_url": {"https://acme.example"},
		"notes":       {"Great Go engineering culture"},
		"_csrf":       {csrfToken},
	}
	createReq := httptest.NewRequest(http.MethodPost, "/companies", strings.NewReader(validForm.Encode()))
	createReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	createReq.AddCookie(csrfCookie)
	createReq.AddCookie(sessionCookie)
	createRec := httptest.NewRecorder()
	e.ServeHTTP(createRec, createReq)

	if createRec.Code != http.StatusSeeOther || !strings.HasPrefix(createRec.Header().Get("Location"), "/companies/") {
		t.Fatalf("expected 303 redirect to /companies/:id, got %d -> %q", createRec.Code, createRec.Header().Get("Location"))
	}

	// Duplicate Company name returns 409 Conflict
	dupReq := httptest.NewRequest(http.MethodPost, "/companies", strings.NewReader(validForm.Encode()))
	dupReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	dupReq.AddCookie(csrfCookie)
	dupReq.AddCookie(sessionCookie)
	dupRec := httptest.NewRecorder()
	e.ServeHTTP(dupRec, dupReq)

	if dupRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for duplicate Company, got %d", dupRec.Code)
	}
}

func TestCompanies_DetailEditDeleteAndIsolation(t *testing.T) {
	authSvc := newFakeAuthService()
	companySvc := newFakeCompanyService()
	e := server.New(server.Dependencies{
		Pinger:    stubPinger{},
		Auth:      authSvc,
		Companies: companySvc,
		StaticFS:  fstest.MapFS{},
	})

	userA, cookieA := registerUserAndCookie(t, authSvc, "alice@example.com")
	_, cookieB := registerUserAndCookie(t, authSvc, "bob@example.com")

	co, err := companySvc.Create(context.Background(), userA.ID, company.Input{
		Name:       "Acme GmbH",
		ATSName:    "Greenhouse",
		CareersURL: "https://boards.greenhouse.io/acme",
		WebsiteURL: "https://acme.example",
		Notes:      "Target backend role",
	})
	if err != nil {
		t.Fatalf("seed company: %v", err)
	}

	// Owner views detail page with ATS, careers link, notes, and placeholders for Job Postings and Applications
	detailReq := httptest.NewRequest(http.MethodGet, "/companies/"+co.ID, nil)
	detailReq.AddCookie(cookieA)
	detailRec := httptest.NewRecorder()
	e.ServeHTTP(detailRec, detailReq)

	if detailRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /companies/:id, got %d", detailRec.Code)
	}
	csrfToken, csrfCookie := extractCSRF(t, detailRec)
	detailBody := detailRec.Body.String()
	for _, want := range []string{
		"Acme GmbH",
		"Greenhouse",
		"https://boards.greenhouse.io/acme",
		"https://acme.example",
		"Target backend role",
		"Job Postings",
		"Applications",
	} {
		if !strings.Contains(detailBody, want) {
			t.Errorf("expected %q in Company detail page", want)
		}
	}

	// Another User gets 404 when trying to view, edit, or delete User A's Company
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/companies/" + co.ID},
		{http.MethodGet, "/companies/" + co.ID + "/edit"},
		{http.MethodPost, "/companies/" + co.ID},
		{http.MethodDelete, "/companies/" + co.ID},
		{http.MethodPost, "/companies/" + co.ID + "/delete"},
	} {
		var bodyReader *strings.Reader
		if tc.method == http.MethodPost {
			form := url.Values{"name": {"Hijacked"}, "_csrf": {csrfToken}}
			bodyReader = strings.NewReader(form.Encode())
		} else {
			bodyReader = strings.NewReader("")
		}
		req := httptest.NewRequest(tc.method, tc.path, bodyReader)
		if tc.method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if tc.method == http.MethodDelete {
			req.Header.Set("X-CSRF-Token", csrfToken)
		}
		req.AddCookie(csrfCookie)
		req.AddCookie(cookieB)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("expected 404 for User B %s %s, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// Owner loads edit form and updates the Company
	editPageReq := httptest.NewRequest(http.MethodGet, "/companies/"+co.ID+"/edit", nil)
	editPageReq.AddCookie(cookieA)
	editPageRec := httptest.NewRecorder()
	e.ServeHTTP(editPageRec, editPageReq)
	if editPageRec.Code != http.StatusOK || !strings.Contains(editPageRec.Body.String(), "Acme GmbH") {
		t.Fatalf("expected 200 on edit page with existing Company values, got %d", editPageRec.Code)
	}

	updateForm := url.Values{
		"name":        {"Acme Cloud GmbH"},
		"ats_name":    {"Ashby"},
		"careers_url": {"https://jobs.ashbyhq.com/acme"},
		"website_url": {"https://acme.cloud"},
		"notes":       {"Migrated to Ashby"},
		"_csrf":       {csrfToken},
	}
	updateReq := httptest.NewRequest(http.MethodPost, "/companies/"+co.ID, strings.NewReader(updateForm.Encode()))
	updateReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	updateReq.Header.Set("HX-Request", "true")
	updateReq.Header.Set("HX-Target", "company-form")
	updateReq.AddCookie(csrfCookie)
	updateReq.AddCookie(cookieA)
	updateRec := httptest.NewRecorder()
	e.ServeHTTP(updateRec, updateReq)

	if updateRec.Code != http.StatusOK || updateRec.Header().Get("HX-Redirect") != "/companies/"+co.ID {
		t.Fatalf("expected HTMX HX-Redirect to /companies/%s, got status %d header %q", co.ID, updateRec.Code, updateRec.Header().Get("HX-Redirect"))
	}

	// Verify updated values via detail page
	afterEditReq := httptest.NewRequest(http.MethodGet, "/companies/"+co.ID, nil)
	afterEditReq.AddCookie(cookieA)
	afterEditRec := httptest.NewRecorder()
	e.ServeHTTP(afterEditRec, afterEditReq)
	if !strings.Contains(afterEditRec.Body.String(), "Acme Cloud GmbH") || !strings.Contains(afterEditRec.Body.String(), "Ashby") {
		t.Errorf("expected updated Company name and ATS on detail page")
	}

	// HTMX list delete re-renders #companies-list (showing empty state after last Company is deleted)
	delReq := httptest.NewRequest(http.MethodDelete, "/companies/"+co.ID, nil)
	delReq.Header.Set("X-CSRF-Token", csrfToken)
	delReq.Header.Set("HX-Request", "true")
	delReq.Header.Set("HX-Target", "companies-list")
	delReq.AddCookie(csrfCookie)
	delReq.AddCookie(cookieA)
	delRec := httptest.NewRecorder()
	e.ServeHTTP(delRec, delReq)

	if delRec.Code != http.StatusOK || !strings.Contains(delRec.Body.String(), "No Companies yet") {
		t.Fatalf("expected 200 with empty-state list on HTMX delete of last Company, got %d (body: %q)", delRec.Code, delRec.Body.String())
	}

	// Confirm Company is gone (404)
	goneReq := httptest.NewRequest(http.MethodGet, "/companies/"+co.ID, nil)
	goneReq.AddCookie(cookieA)
	goneRec := httptest.NewRecorder()
	e.ServeHTTP(goneRec, goneReq)
	if goneRec.Code != http.StatusNotFound {
		t.Errorf("expected 404 after delete, got %d", goneRec.Code)
	}
}
