package company_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zoranstankovic/gohunt/internal/company"
)

type memoryStore struct {
	companies map[string]company.Company
	nextID    int
}

func newMemoryStore() *memoryStore {
	return &memoryStore{
		companies: make(map[string]company.Company),
	}
}

func (m *memoryStore) Create(_ context.Context, userID string, params company.CreateRecord) (company.Company, error) {
	for _, existing := range m.companies {
		if existing.UserID == userID && existing.NormalizedName == params.NormalizedName {
			return company.Company{}, company.ErrDuplicateName
		}
	}
	m.nextID++
	now := time.Now().UTC()
	c := company.Company{
		ID:                   fmt.Sprintf("company-%d", m.nextID),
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
	m.companies[c.ID] = c
	return c, nil
}

func (m *memoryStore) GetByID(_ context.Context, userID, id string) (company.Company, error) {
	c, ok := m.companies[id]
	if !ok || c.UserID != userID {
		return company.Company{}, company.ErrNotFound
	}
	return c, nil
}

func (m *memoryStore) ListByUser(_ context.Context, userID string) ([]company.Company, error) {
	var out []company.Company
	for _, c := range m.companies {
		if c.UserID == userID {
			out = append(out, c)
		}
	}
	return out, nil
}

func (m *memoryStore) SearchByUser(_ context.Context, userID, query string) ([]company.Company, error) {
	q := strings.ToLower(query)
	var out []company.Company
	for _, c := range m.companies {
		if c.UserID != userID {
			continue
		}
		if strings.Contains(strings.ToLower(c.Name), q) || strings.Contains(strings.ToLower(c.ATSName), q) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (m *memoryStore) Update(_ context.Context, userID, id string, params company.UpdateRecord) (company.Company, error) {
	existing, ok := m.companies[id]
	if !ok || existing.UserID != userID {
		return company.Company{}, company.ErrNotFound
	}
	for _, other := range m.companies {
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
	m.companies[id] = existing
	return existing, nil
}

func (m *memoryStore) Delete(_ context.Context, userID, id string) error {
	existing, ok := m.companies[id]
	if !ok || existing.UserID != userID {
		return company.ErrNotFound
	}
	delete(m.companies, id)
	return nil
}

func (m *memoryStore) GetByExternalEmployerHash(_ context.Context, userID, hash string) (company.Company, error) {
	for _, c := range m.companies {
		if c.UserID == userID && c.ExternalEmployerHash == hash {
			return c, nil
		}
	}
	return company.Company{}, company.ErrNotFound
}

func (m *memoryStore) GetByNormalizedName(_ context.Context, userID, normalizedName string) (company.Company, error) {
	for _, c := range m.companies {
		if c.UserID == userID && c.NormalizedName == normalizedName {
			return c, nil
		}
	}
	return company.Company{}, company.ErrNotFound
}

func (m *memoryStore) SetExternalEmployerHash(_ context.Context, userID, id, hash string) (company.Company, error) {
	existing, ok := m.companies[id]
	if !ok || existing.UserID != userID {
		return company.Company{}, company.ErrNotFound
	}
	if existing.ExternalEmployerHash == "" {
		existing.ExternalEmployerHash = hash
		existing.UpdatedAt = time.Now().UTC()
		m.companies[id] = existing
	}
	return existing, nil
}

func TestService_CreateAndGetCompany(t *testing.T) {
	svc := company.NewService(newMemoryStore())
	ctx := context.Background()

	created, err := svc.Create(ctx, "user-1", company.Input{
		Name:       "  Acme   GmbH  ",
		ATSName:    "  Greenhouse ",
		CareersURL: " https://boards.greenhouse.io/acme ",
		WebsiteURL: " https://acme.example ",
		Notes:      "  Strong Go backend team  ",
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if created.Name != "Acme   GmbH" {
		t.Errorf("expected trimmed name %q, got %q", "Acme   GmbH", created.Name)
	}
	if created.NormalizedName != "acme gmbh" {
		t.Errorf("expected normalized name %q, got %q", "acme gmbh", created.NormalizedName)
	}
	if created.ATSName != "Greenhouse" {
		t.Errorf("expected ATSName %q, got %q", "Greenhouse", created.ATSName)
	}
	if created.CareersURL != "https://boards.greenhouse.io/acme" {
		t.Errorf("expected CareersURL trimmed, got %q", created.CareersURL)
	}

	got, err := svc.Get(ctx, "user-1", created.ID)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if got.ID != created.ID || got.Name != created.Name || got.ATSName != "Greenhouse" {
		t.Errorf("retrieved Company mismatch: %+v", got)
	}
}

func TestService_CreateValidationATSAndDuplicates(t *testing.T) {
	svc := company.NewService(newMemoryStore())
	ctx := context.Background()

	if _, err := svc.Create(ctx, "user-1", company.Input{Name: "   "}); !errors.Is(err, company.ErrInvalidName) {
		t.Errorf("expected ErrInvalidName for blank name, got %v", err)
	}
	if _, err := svc.Create(ctx, "user-1", company.Input{Name: "Acme", CareersURL: "javascript:alert(1)"}); !errors.Is(err, company.ErrInvalidURL) {
		t.Errorf("expected ErrInvalidURL for javascript careers URL, got %v", err)
	}
	if _, err := svc.Create(ctx, "user-1", company.Input{Name: "Acme", WebsiteURL: "not-a-url"}); !errors.Is(err, company.ErrInvalidURL) {
		t.Errorf("expected ErrInvalidURL for invalid website URL, got %v", err)
	}

	// Custom free-text ATS and optional fields are allowed
	custom, err := svc.Create(ctx, "user-1", company.Input{
		Name:    "Acme GmbH",
		ATSName: "Custom In-House Portal",
	})
	if err != nil {
		t.Fatalf("Create with custom ATS failed: %v", err)
	}
	if custom.ATSName != "Custom In-House Portal" {
		t.Errorf("expected custom ATS preserved, got %q", custom.ATSName)
	}

	// Same User cannot create duplicate Company with different casing/spacing
	if _, err := svc.Create(ctx, "user-1", company.Input{Name: "  ACME   gmbh "}); !errors.Is(err, company.ErrDuplicateName) {
		t.Errorf("expected ErrDuplicateName for same User, got %v", err)
	}

	// Another User can create a Company with the same name
	otherUserCo, err := svc.Create(ctx, "user-2", company.Input{Name: "Acme GmbH"})
	if err != nil {
		t.Fatalf("different User should be able to create same Company name: %v", err)
	}
	if otherUserCo.ATSName != "" {
		t.Errorf("expected empty optional ATS, got %q", otherUserCo.ATSName)
	}
}

func TestService_ListAndSearchScopedByUser(t *testing.T) {
	svc := company.NewService(newMemoryStore())
	ctx := context.Background()

	if _, err := svc.Create(ctx, "user-1", company.Input{Name: "Acme GmbH", ATSName: "Greenhouse"}); err != nil {
		t.Fatalf("seed user-1 company 1: %v", err)
	}
	if _, err := svc.Create(ctx, "user-1", company.Input{Name: "Beta AG", ATSName: "Personio"}); err != nil {
		t.Fatalf("seed user-1 company 2: %v", err)
	}
	if _, err := svc.Create(ctx, "user-2", company.Input{Name: "Acme Labs", ATSName: "Greenhouse"}); err != nil {
		t.Fatalf("seed user-2 company: %v", err)
	}

	all, err := svc.List(ctx, "user-1", "   ")
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("expected 2 companies for user-1, got %d", len(all))
	}

	byName, err := svc.List(ctx, "user-1", "  acme ")
	if err != nil {
		t.Fatalf("List search by name failed: %v", err)
	}
	if len(byName) != 1 || byName[0].Name != "Acme GmbH" {
		t.Errorf("expected only Acme GmbH for user-1, got %+v", byName)
	}

	byATS, err := svc.List(ctx, "user-1", "personio")
	if err != nil {
		t.Fatalf("List search by ATS failed: %v", err)
	}
	if len(byATS) != 1 || byATS[0].Name != "Beta AG" {
		t.Errorf("expected only Beta AG matching Personio, got %+v", byATS)
	}
}

func TestService_UpdateDeleteAndUserIsolation(t *testing.T) {
	svc := company.NewService(newMemoryStore())
	ctx := context.Background()

	acme, err := svc.Create(ctx, "user-1", company.Input{
		Name:       "Acme GmbH",
		ATSName:    "Greenhouse",
		CareersURL: "https://boards.greenhouse.io/acme",
	})
	if err != nil {
		t.Fatalf("seed acme: %v", err)
	}
	beta, err := svc.Create(ctx, "user-1", company.Input{Name: "Beta AG"})
	if err != nil {
		t.Fatalf("seed beta: %v", err)
	}

	// Update with invalid name or URL fails
	if _, err := svc.Update(ctx, "user-1", acme.ID, company.Input{Name: "  "}); !errors.Is(err, company.ErrInvalidName) {
		t.Errorf("expected ErrInvalidName on blank update, got %v", err)
	}
	if _, err := svc.Update(ctx, "user-1", acme.ID, company.Input{Name: "Acme GmbH", CareersURL: "ftp://example.com"}); !errors.Is(err, company.ErrInvalidURL) {
		t.Errorf("expected ErrInvalidURL on invalid URL update, got %v", err)
	}
	// Renaming to another owned Company's normalized name fails with ErrDuplicateName
	if _, err := svc.Update(ctx, "user-1", acme.ID, company.Input{Name: "beta  ag"}); !errors.Is(err, company.ErrDuplicateName) {
		t.Errorf("expected ErrDuplicateName on rename collision, got %v", err)
	}

	// Valid update succeeds
	updated, err := svc.Update(ctx, "user-1", acme.ID, company.Input{
		Name:       "Acme Cloud GmbH",
		ATSName:    "Ashby",
		CareersURL: "https://jobs.ashbyhq.com/acme",
		WebsiteURL: "https://acme.cloud",
		Notes:      "Switched to Ashby",
	})
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if updated.Name != "Acme Cloud GmbH" || updated.NormalizedName != "acme cloud gmbh" || updated.ATSName != "Ashby" {
		t.Errorf("unexpected updated Company: %+v", updated)
	}

	// Another User cannot Get, Update, or Delete user-1's Company
	if _, err := svc.Get(ctx, "user-2", acme.ID); !errors.Is(err, company.ErrNotFound) {
		t.Errorf("expected ErrNotFound when user-2 gets user-1 Company, got %v", err)
	}
	if _, err := svc.Update(ctx, "user-2", acme.ID, company.Input{Name: "Hijacked"}); !errors.Is(err, company.ErrNotFound) {
		t.Errorf("expected ErrNotFound when user-2 updates user-1 Company, got %v", err)
	}
	if err := svc.Delete(ctx, "user-2", acme.ID); !errors.Is(err, company.ErrNotFound) {
		t.Errorf("expected ErrNotFound when user-2 deletes user-1 Company, got %v", err)
	}

	// Owner can delete their own Company
	if err := svc.Delete(ctx, "user-1", beta.ID); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if _, err := svc.Get(ctx, "user-1", beta.ID); !errors.Is(err, company.ErrNotFound) {
		t.Errorf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestService_ResolveOrCreateAutoMatchesHashThenNameAndIsolatesUsers(t *testing.T) {
	svc := company.NewService(newMemoryStore())
	ctx := context.Background()

	// 1. Creates a new Company when neither hash nor normalized name exists
	created, err := svc.ResolveOrCreate(ctx, "user-1", "  Nordlicht   Energie GmbH ", "hash-nordlicht-1")
	if err != nil {
		t.Fatalf("ResolveOrCreate (create) failed: %v", err)
	}
	if created.Name != "Nordlicht   Energie GmbH" || created.NormalizedName != "nordlicht energie gmbh" || created.ExternalEmployerHash != "hash-nordlicht-1" {
		t.Fatalf("unexpected created Company: %+v", created)
	}

	// 2. Matches by external_employer_hash first even when the incoming display name changed
	byHash, err := svc.ResolveOrCreate(ctx, "user-1", "Nordlicht Energy Group", "hash-nordlicht-1")
	if err != nil {
		t.Fatalf("ResolveOrCreate (by hash) failed: %v", err)
	}
	if byHash.ID != created.ID {
		t.Errorf("expected match by external_employer_hash to return %s, got %s", created.ID, byHash.ID)
	}

	// 3. Matches manually-created Company by normalized_name and backfills external_employer_hash
	manualCo, err := svc.Create(ctx, "user-1", company.Input{Name: "Example Retail Solutions GmbH"})
	if err != nil {
		t.Fatalf("seed manual company: %v", err)
	}
	byName, err := svc.ResolveOrCreate(ctx, "user-1", "  example  retail solutions gmbh ", "hash-retail-2")
	if err != nil {
		t.Fatalf("ResolveOrCreate (by name) failed: %v", err)
	}
	if byName.ID != manualCo.ID {
		t.Errorf("expected match by normalized_name to return %s, got %s", manualCo.ID, byName.ID)
	}
	if byName.ExternalEmployerHash != "hash-retail-2" {
		t.Errorf("expected external_employer_hash backfilled to %q, got %q", "hash-retail-2", byName.ExternalEmployerHash)
	}

	// 4. Per-User isolation: user-2 with same hash/name gets their own Company record
	otherUserCo, err := svc.ResolveOrCreate(ctx, "user-2", "Nordlicht Energie GmbH", "hash-nordlicht-1")
	if err != nil {
		t.Fatalf("ResolveOrCreate (other user) failed: %v", err)
	}
	if otherUserCo.ID == created.ID || otherUserCo.UserID != "user-2" {
		t.Errorf("expected distinct Company for user-2, got %+v", otherUserCo)
	}

	// 5. Blank name when unmatched returns ErrInvalidName
	if _, err := svc.ResolveOrCreate(ctx, "user-1", "   ", "unknown-hash"); !errors.Is(err, company.ErrInvalidName) {
		t.Errorf("expected ErrInvalidName when unmatched and name is blank, got %v", err)
	}
}
