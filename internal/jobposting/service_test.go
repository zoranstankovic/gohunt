package jobposting_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/jobposting"
	"github.com/zoranstankovic/gohunt/internal/jobsource"
)

type memoryCompanyStore struct {
	companies map[string]company.Company
	nextID    int
}

func newMemoryCompanyService() *company.Service {
	return company.NewService(&memoryCompanyStore{
		companies: make(map[string]company.Company),
	})
}

func (m *memoryCompanyStore) Create(_ context.Context, userID string, params company.CreateRecord) (company.Company, error) {
	for _, existing := range m.companies {
		if existing.UserID == userID && existing.NormalizedName == params.NormalizedName {
			return company.Company{}, company.ErrDuplicateName
		}
	}
	m.nextID++
	now := time.Now().UTC()
	c := company.Company{
		ID:                   fmt.Sprintf("co-%d", m.nextID),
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

func (m *memoryCompanyStore) GetByID(_ context.Context, userID, id string) (company.Company, error) {
	c, ok := m.companies[id]
	if !ok || c.UserID != userID {
		return company.Company{}, company.ErrNotFound
	}
	return c, nil
}

func (m *memoryCompanyStore) GetByExternalEmployerHash(_ context.Context, userID, hash string) (company.Company, error) {
	for _, c := range m.companies {
		if c.UserID == userID && c.ExternalEmployerHash == hash {
			return c, nil
		}
	}
	return company.Company{}, company.ErrNotFound
}

func (m *memoryCompanyStore) GetByNormalizedName(_ context.Context, userID, normalizedName string) (company.Company, error) {
	for _, c := range m.companies {
		if c.UserID == userID && c.NormalizedName == normalizedName {
			return c, nil
		}
	}
	return company.Company{}, company.ErrNotFound
}

func (m *memoryCompanyStore) SetExternalEmployerHash(_ context.Context, userID, id, hash string) (company.Company, error) {
	c, ok := m.companies[id]
	if !ok || c.UserID != userID {
		return company.Company{}, company.ErrNotFound
	}
	if c.ExternalEmployerHash == "" {
		c.ExternalEmployerHash = hash
		m.companies[id] = c
	}
	return c, nil
}

func (m *memoryCompanyStore) ListByUser(_ context.Context, userID string) ([]company.Company, error) {
	var out []company.Company
	for _, c := range m.companies {
		if c.UserID == userID {
			out = append(out, c)
		}
	}
	return out, nil
}

func (m *memoryCompanyStore) SearchByUser(_ context.Context, userID, query string) ([]company.Company, error) {
	q := strings.ToLower(query)
	var out []company.Company
	for _, c := range m.companies {
		if c.UserID == userID && strings.Contains(strings.ToLower(c.Name), q) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (m *memoryCompanyStore) Update(_ context.Context, userID, id string, params company.UpdateRecord) (company.Company, error) {
	c, ok := m.companies[id]
	if !ok || c.UserID != userID {
		return company.Company{}, company.ErrNotFound
	}
	c.Name = params.Name
	c.NormalizedName = params.NormalizedName
	m.companies[id] = c
	return c, nil
}

func (m *memoryCompanyStore) Delete(_ context.Context, userID, id string) error {
	c, ok := m.companies[id]
	if !ok || c.UserID != userID {
		return company.ErrNotFound
	}
	delete(m.companies, id)
	return nil
}

type memoryPostingStore struct {
	postings map[string]jobposting.JobPosting
	order    []string
	nextID   int
}

func newMemoryPostingStore() *memoryPostingStore {
	return &memoryPostingStore{
		postings: make(map[string]jobposting.JobPosting),
	}
}

func (m *memoryPostingStore) Import(_ context.Context, userID string, rec jobposting.ImportRecord) (jobposting.JobPosting, bool, error) {
	for _, existing := range m.postings {
		if existing.UserID == userID && existing.Source == rec.Source && existing.ExternalID == rec.ExternalID {
			return existing, false, nil
		}
	}
	m.nextID++
	now := time.Now().UTC()
	p := jobposting.JobPosting{
		ID:           fmt.Sprintf("jp-%d", m.nextID),
		UserID:       userID,
		CompanyID:    rec.CompanyID,
		CompanyName:  rec.CompanyName,
		Source:       rec.Source,
		ExternalID:   rec.ExternalID,
		Title:        rec.Title,
		Location:     rec.Location,
		Description:  rec.Description,
		ExternalURL:  rec.ExternalURL,
		TriageStatus: jobposting.StatusNew,
		PublishedAt:  rec.PublishedAt,
		ImportedAt:   now,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	m.postings[p.ID] = p
	m.order = append([]string{p.ID}, m.order...)
	return p, true, nil
}

func (m *memoryPostingStore) CreateManual(_ context.Context, userID string, rec jobposting.ManualRecord) (jobposting.JobPosting, error) {
	m.nextID++
	now := time.Now().UTC()
	p := jobposting.JobPosting{
		ID:           fmt.Sprintf("jp-%d", m.nextID),
		UserID:       userID,
		CompanyID:    rec.CompanyID,
		CompanyName:  rec.CompanyName,
		Source:       jobposting.SourceManual,
		Title:        rec.Title,
		Location:     rec.Location,
		Description:  rec.Description,
		ExternalURL:  rec.ExternalURL,
		TriageStatus: jobposting.StatusNew,
		PublishedAt:  rec.PublishedAt,
		ImportedAt:   now,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	m.postings[p.ID] = p
	m.order = append([]string{p.ID}, m.order...)
	return p, nil
}

func (m *memoryPostingStore) GetByID(_ context.Context, userID, id string) (jobposting.JobPosting, error) {
	p, ok := m.postings[id]
	if !ok || p.UserID != userID {
		return jobposting.JobPosting{}, jobposting.ErrNotFound
	}
	return p, nil
}

func (m *memoryPostingStore) GetByExternalID(_ context.Context, userID, source, externalID string) (jobposting.JobPosting, error) {
	for _, p := range m.postings {
		if p.UserID == userID && p.Source == source && p.ExternalID == externalID {
			return p, nil
		}
	}
	return jobposting.JobPosting{}, jobposting.ErrNotFound
}

func (m *memoryPostingStore) ListByUser(_ context.Context, userID string) ([]jobposting.JobPosting, error) {
	var out []jobposting.JobPosting
	for _, id := range m.order {
		if p := m.postings[id]; p.UserID == userID {
			out = append(out, p)
		}
	}
	return out, nil
}

func (m *memoryPostingStore) ListByCompany(_ context.Context, userID, companyID string) ([]jobposting.JobPosting, error) {
	var out []jobposting.JobPosting
	for _, id := range m.order {
		if p := m.postings[id]; p.UserID == userID && p.CompanyID == companyID {
			out = append(out, p)
		}
	}
	return out, nil
}

func matchesPostingFilter(p jobposting.JobPosting, userID, companyID, query string) bool {
	if p.UserID != userID {
		return false
	}
	if companyID != "" && p.CompanyID != companyID {
		return false
	}
	if query != "" {
		q := strings.ToLower(query)
		if !strings.Contains(strings.ToLower(p.Title), q) &&
			!strings.Contains(strings.ToLower(p.CompanyName), q) &&
			!strings.Contains(strings.ToLower(p.Location), q) &&
			!strings.Contains(strings.ToLower(p.Description), q) {
			return false
		}
	}
	return true
}

func (m *memoryPostingStore) ListFiltered(_ context.Context, userID string, filter jobposting.ListFilter) ([]jobposting.JobPosting, error) {
	var matched []jobposting.JobPosting
	for _, id := range m.order {
		p := m.postings[id]
		if p.TriageStatus != filter.Status {
			continue
		}
		if matchesPostingFilter(p, userID, filter.CompanyID, filter.Query) {
			matched = append(matched, p)
		}
	}
	start := (filter.Page - 1) * filter.PageSize
	if start < 0 {
		start = 0
	}
	if start >= len(matched) {
		return []jobposting.JobPosting{}, nil
	}
	end := start + filter.PageSize
	if end > len(matched) {
		end = len(matched)
	}
	return matched[start:end], nil
}

func (m *memoryPostingStore) CountByTriageStatus(_ context.Context, userID, companyID, query string) (jobposting.TriageCounts, error) {
	var counts jobposting.TriageCounts
	for _, id := range m.order {
		p := m.postings[id]
		if !matchesPostingFilter(p, userID, companyID, query) {
			continue
		}
		switch p.TriageStatus {
		case jobposting.StatusSaved:
			counts.Saved++
		case jobposting.StatusDismissed:
			counts.Dismissed++
		default:
			counts.New++
		}
	}
	return counts, nil
}

func (m *memoryPostingStore) ListImportedExternalIDs(_ context.Context, userID, source string, externalIDs []string) (map[string]string, error) {
	want := make(map[string]struct{}, len(externalIDs))
	for _, id := range externalIDs {
		want[id] = struct{}{}
	}
	out := make(map[string]string)
	for _, p := range m.postings {
		if p.UserID == userID && p.Source == source {
			if _, ok := want[p.ExternalID]; ok {
				out[p.ExternalID] = p.ID
			}
		}
	}
	return out, nil
}

func (m *memoryPostingStore) UpdateTriageStatus(_ context.Context, userID, id string, status jobposting.TriageStatus) (jobposting.JobPosting, error) {
	p, ok := m.postings[id]
	if !ok || p.UserID != userID {
		return jobposting.JobPosting{}, jobposting.ErrNotFound
	}
	p.TriageStatus = status
	p.UpdatedAt = time.Now().UTC()
	m.postings[id] = p
	return p, nil
}

type stubJobSource struct {
	name          string
	searchResult  jobsource.SearchResult
	searchErr     error
	detailsByID   map[string]jobsource.ExternalPostingDetail
	detailErrByID map[string]error
	detailCalls   int
}

func (s *stubJobSource) Name() string {
	if s.name == "" {
		return "arbeitsagentur"
	}
	return s.name
}

func (s *stubJobSource) Search(_ context.Context, _ jobsource.SearchParams) (jobsource.SearchResult, error) {
	if s.searchErr != nil {
		return jobsource.SearchResult{}, s.searchErr
	}
	return s.searchResult, nil
}

func (s *stubJobSource) GetDetails(_ context.Context, externalID string) (jobsource.ExternalPostingDetail, error) {
	s.detailCalls++
	if err := s.detailErrByID[externalID]; err != nil {
		return jobsource.ExternalPostingDetail{}, err
	}
	detail, ok := s.detailsByID[externalID]
	if !ok {
		return jobsource.ExternalPostingDetail{}, jobsource.ErrNotFound
	}
	return detail, nil
}

func TestService_ImportExternalFetchesFullDescriptionAutoLinksCompanyAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	companySvc := newMemoryCompanyService()
	postingStore := newMemoryPostingStore()
	published := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)

	source := &stubJobSource{
		detailsByID: map[string]jobsource.ExternalPostingDetail{
			"10001-1004064225-S": {
				ExternalPostingSummary: jobsource.ExternalPostingSummary{
					ExternalID:           "10001-1004064225-S",
					Source:               "arbeitsagentur",
					Title:                "Backend-Softwareentwickler Python (m/w/d)",
					CompanyName:          "Nordlicht Energie GmbH",
					ExternalEmployerHash: "hash-nordlicht",
					Location:             "10115 Berlin",
					ExternalURL:          "https://www.arbeitsagentur.de/jobsuche/jobdetail/10001-1004064225-S",
					PublishedAt:          &published,
				},
				Description: "Full preserved description snapshot for Python API platform.",
			},
		},
	}

	svc := jobposting.NewService(postingStore, companySvc, source)

	// First import fetches details, creates Company, and stores Job Posting with full description
	first, err := svc.ImportExternal(ctx, "user-1", "10001-1004064225-S")
	if err != nil {
		t.Fatalf("first ImportExternal failed: %v", err)
	}
	if !first.Created {
		t.Errorf("expected first import Created=true")
	}
	if first.Posting.Title != "Backend-Softwareentwickler Python (m/w/d)" {
		t.Errorf("unexpected title: %q", first.Posting.Title)
	}
	if first.Posting.Description != "Full preserved description snapshot for Python API platform." {
		t.Errorf("expected preserved full description, got %q", first.Posting.Description)
	}
	if first.Posting.CompanyName != "Nordlicht Energie GmbH" || first.Posting.CompanyID == "" {
		t.Errorf("expected linked Company, got id=%q name=%q", first.Posting.CompanyID, first.Posting.CompanyName)
	}
	if first.Posting.TriageStatus != jobposting.StatusNew {
		t.Errorf("expected triage_status=new, got %q", first.Posting.TriageStatus)
	}

	// Re-importing the same posting is idempotent and preserves the existing record
	second, err := svc.ImportExternal(ctx, "user-1", "10001-1004064225-S")
	if err != nil {
		t.Fatalf("second ImportExternal failed: %v", err)
	}
	if second.Created {
		t.Errorf("expected second import Created=false")
	}
	if second.Posting.ID != first.Posting.ID {
		t.Errorf("expected same JobPosting ID %s on re-import, got %s", first.Posting.ID, second.Posting.ID)
	}

	// Linked Company lists the imported Job Posting
	linked, err := svc.ListByCompany(ctx, "user-1", first.Posting.CompanyID)
	if err != nil {
		t.Fatalf("ListByCompany failed: %v", err)
	}
	if len(linked) != 1 || linked[0].ID != first.Posting.ID {
		t.Errorf("expected 1 linked JobPosting for Company, got %+v", linked)
	}

	// Another User cannot read user-1's Job Posting
	if _, err := svc.Get(ctx, "user-2", first.Posting.ID); !errors.Is(err, jobposting.ErrNotFound) {
		t.Errorf("expected ErrNotFound when user-2 reads user-1 JobPosting, got %v", err)
	}
}

func TestService_SearchExternalAnnotatesAlreadyImportedPerUser(t *testing.T) {
	ctx := context.Background()
	companySvc := newMemoryCompanyService()
	postingStore := newMemoryPostingStore()

	source := &stubJobSource{
		searchResult: jobsource.SearchResult{
			Postings: []jobsource.ExternalPostingSummary{
				{
					ExternalID:  "ref-1",
					Source:      "arbeitsagentur",
					Title:       "Go Backend Engineer",
					CompanyName: "Acme GmbH",
					Location:    "Berlin",
				},
				{
					ExternalID:  "ref-2",
					Source:      "arbeitsagentur",
					Title:       "Platform Engineer",
					CompanyName: "Beta AG",
					Location:    "Munich",
				},
			},
			TotalCount: 2,
			Page:       1,
			PageSize:   25,
		},
		detailsByID: map[string]jobsource.ExternalPostingDetail{
			"ref-1": {
				ExternalPostingSummary: jobsource.ExternalPostingSummary{
					ExternalID:  "ref-1",
					Source:      "arbeitsagentur",
					Title:       "Go Backend Engineer",
					CompanyName: "Acme GmbH",
					Location:    "Berlin",
				},
				Description: "Build Go services",
			},
		},
	}

	svc := jobposting.NewService(postingStore, companySvc, source)

	imported, err := svc.ImportExternal(ctx, "user-1", "ref-1")
	if err != nil {
		t.Fatalf("seed import failed: %v", err)
	}

	// User 1 sees ref-1 as AlreadyImported and ref-2 as not imported
	res1, err := svc.SearchExternal(ctx, "user-1", jobsource.SearchParams{Query: "Go"})
	if err != nil {
		t.Fatalf("SearchExternal for user-1 failed: %v", err)
	}
	if res1.TotalCount != 2 || len(res1.Items) != 2 {
		t.Fatalf("expected 2 items, got total=%d len=%d", res1.TotalCount, len(res1.Items))
	}
	if !res1.Items[0].AlreadyImported || res1.Items[0].ImportedPostingID != imported.Posting.ID {
		t.Errorf("expected ref-1 marked AlreadyImported with id %s, got %+v", imported.Posting.ID, res1.Items[0])
	}
	if res1.Items[1].AlreadyImported || res1.Items[1].ImportedPostingID != "" {
		t.Errorf("expected ref-2 not imported, got %+v", res1.Items[1])
	}

	// User 2 sees neither item as imported (per-User isolation)
	res2, err := svc.SearchExternal(ctx, "user-2", jobsource.SearchParams{Query: "Go"})
	if err != nil {
		t.Fatalf("SearchExternal for user-2 failed: %v", err)
	}
	if res2.Items[0].AlreadyImported {
		t.Errorf("user-2 must not see user-1's imported status for ref-1")
	}

	// Upstream errors propagate cleanly
	source.searchErr = jobsource.ErrRateLimited
	if _, err := svc.SearchExternal(ctx, "user-1", jobsource.SearchParams{Query: "Go"}); !errors.Is(err, jobsource.ErrRateLimited) {
		t.Errorf("expected ErrRateLimited propagated, got %v", err)
	}
}

func TestService_CreateManualValidatesLinksExistingOrNewCompanyAndIsolatesUsers(t *testing.T) {
	ctx := context.Background()
	companySvc := newMemoryCompanyService()
	postingStore := newMemoryPostingStore()
	svc := jobposting.NewService(postingStore, companySvc, nil)

	acme, err := companySvc.Create(ctx, "user-1", company.Input{Name: "Acme GmbH"})
	if err != nil {
		t.Fatalf("seed acme: %v", err)
	}
	bobCo, err := companySvc.Create(ctx, "user-2", company.Input{Name: "Bob Secret Co"})
	if err != nil {
		t.Fatalf("seed bobCo: %v", err)
	}

	// Validation checks
	if _, err := svc.CreateManual(ctx, "user-1", jobposting.ManualInput{CompanyID: acme.ID, Title: "   "}); !errors.Is(err, jobposting.ErrInvalidTitle) {
		t.Errorf("expected ErrInvalidTitle for blank title, got %v", err)
	}
	if _, err := svc.CreateManual(ctx, "user-1", jobposting.ManualInput{Title: "Go Developer"}); !errors.Is(err, jobposting.ErrInvalidCompany) {
		t.Errorf("expected ErrInvalidCompany when neither CompanyID nor NewCompanyName given, got %v", err)
	}
	if _, err := svc.CreateManual(ctx, "user-1", jobposting.ManualInput{CompanyID: bobCo.ID, Title: "Go Developer"}); !errors.Is(err, jobposting.ErrInvalidCompany) {
		t.Errorf("expected ErrInvalidCompany when linking to another User's Company, got %v", err)
	}
	if _, err := svc.CreateManual(ctx, "user-1", jobposting.ManualInput{CompanyID: acme.ID, Title: "Go Developer", ExternalURL: "javascript:alert(1)"}); !errors.Is(err, jobposting.ErrInvalidURL) {
		t.Errorf("expected ErrInvalidURL for non-http URL, got %v", err)
	}

	// Manual posting linked to existing Company
	p1, err := svc.CreateManual(ctx, "user-1", jobposting.ManualInput{
		CompanyID:   acme.ID,
		Title:       "Senior Go Engineer",
		Location:    "Berlin (Hybrid)",
		Description: "Full manual description text from company careers page.",
		ExternalURL: "https://boards.greenhouse.io/acme/jobs/123",
	})
	if err != nil {
		t.Fatalf("CreateManual (existing company) failed: %v", err)
	}
	if p1.Source != jobposting.SourceManual || p1.ExternalID != "" || p1.CompanyID != acme.ID || p1.CompanyName != "Acme GmbH" {
		t.Errorf("unexpected manual posting: %+v", p1)
	}
	if p1.Description != "Full manual description text from company careers page." {
		t.Errorf("expected preserved full description, got %q", p1.Description)
	}

	// Manual posting creating a brand-new Company inline
	p2, err := svc.CreateManual(ctx, "user-1", jobposting.ManualInput{
		NewCompanyName: "Zephyr Cloud AG",
		Title:          "Staff Backend Engineer",
		Description:    "Build distributed storage.",
	})
	if err != nil {
		t.Fatalf("CreateManual (new company) failed: %v", err)
	}
	if p2.CompanyName != "Zephyr Cloud AG" || p2.CompanyID == "" || p2.CompanyID == acme.ID {
		t.Errorf("expected newly created Company linked, got id=%q name=%q", p2.CompanyID, p2.CompanyName)
	}

	// ListByUser returns both postings for user-1 and none for user-2
	user1List, err := svc.ListByUser(ctx, "user-1")
	if err != nil {
		t.Fatalf("ListByUser user-1 failed: %v", err)
	}
	if len(user1List) != 2 {
		t.Fatalf("expected 2 postings for user-1, got %d", len(user1List))
	}

	user2List, err := svc.ListByUser(ctx, "user-2")
	if err != nil {
		t.Fatalf("ListByUser user-2 failed: %v", err)
	}
	if len(user2List) != 0 {
		t.Errorf("expected 0 postings for user-2, got %d", len(user2List))
	}
}

func TestService_UpdateTriageStatusValidatesTransitionsAndIsolatesUsers(t *testing.T) {
	ctx := context.Background()
	companySvc := newMemoryCompanyService()
	postingStore := newMemoryPostingStore()
	svc := jobposting.NewService(postingStore, companySvc, nil)

	posting, err := svc.CreateManual(ctx, "user-1", jobposting.ManualInput{
		NewCompanyName: "Acme GmbH",
		Title:          "Backend Go Developer",
		Description:    "Build Go services.",
	})
	if err != nil {
		t.Fatalf("seed posting: %v", err)
	}

	// Rejects invalid TriageStatus
	if _, err := svc.UpdateTriageStatus(ctx, "user-1", posting.ID, jobposting.TriageStatus("archived")); !errors.Is(err, jobposting.ErrInvalidTriageStatus) {
		t.Errorf("expected ErrInvalidTriageStatus for unknown status, got %v", err)
	}

	// Transitions New -> Saved -> Dismissed -> New (Restore to Inbox)
	saved, err := svc.UpdateTriageStatus(ctx, "user-1", posting.ID, jobposting.StatusSaved)
	if err != nil {
		t.Fatalf("transition to Saved failed: %v", err)
	}
	if saved.TriageStatus != jobposting.StatusSaved {
		t.Errorf("expected TriageStatus=saved, got %q", saved.TriageStatus)
	}

	dismissed, err := svc.UpdateTriageStatus(ctx, "user-1", posting.ID, jobposting.StatusDismissed)
	if err != nil {
		t.Fatalf("transition to Dismissed failed: %v", err)
	}
	if dismissed.TriageStatus != jobposting.StatusDismissed {
		t.Errorf("expected TriageStatus=dismissed, got %q", dismissed.TriageStatus)
	}

	restored, err := svc.UpdateTriageStatus(ctx, "user-1", posting.ID, jobposting.StatusNew)
	if err != nil {
		t.Fatalf("restore to New failed: %v", err)
	}
	if restored.TriageStatus != jobposting.StatusNew {
		t.Errorf("expected TriageStatus=new after restore, got %q", restored.TriageStatus)
	}

	// Cross-User isolation: user-2 cannot update user-1's Job Posting
	if _, err := svc.UpdateTriageStatus(ctx, "user-2", posting.ID, jobposting.StatusDismissed); !errors.Is(err, jobposting.ErrNotFound) {
		t.Errorf("expected ErrNotFound when user-2 updates user-1's posting, got %v", err)
	}

	// Verify posting remained New after user-2's rejected attempt
	got, err := svc.Get(ctx, "user-1", posting.ID)
	if err != nil {
		t.Fatalf("Get after cross-user attempt: %v", err)
	}
	if got.TriageStatus != jobposting.StatusNew {
		t.Errorf("expected user-1 posting to remain new, got %q", got.TriageStatus)
	}
}

func TestService_ListInboxDefaultsToNewFiltersCountsPaginatesAndIsolatesUsers(t *testing.T) {
	ctx := context.Background()
	companySvc := newMemoryCompanyService()
	postingStore := newMemoryPostingStore()
	svc := jobposting.NewService(postingStore, companySvc, nil)

	acme, err := companySvc.Create(ctx, "user-1", company.Input{Name: "Acme GmbH"})
	if err != nil {
		t.Fatalf("seed acme: %v", err)
	}
	beta, err := companySvc.Create(ctx, "user-1", company.Input{Name: "Beta Cloud AG"})
	if err != nil {
		t.Fatalf("seed beta: %v", err)
	}

	p1, err := svc.CreateManual(ctx, "user-1", jobposting.ManualInput{
		CompanyID:   acme.ID,
		Title:       "Go Backend Engineer",
		Location:    "Berlin",
		Description: "Build Postgres and HTMX web applications.",
	})
	if err != nil {
		t.Fatalf("seed p1: %v", err)
	}
	p2, err := svc.CreateManual(ctx, "user-1", jobposting.ManualInput{
		CompanyID:   acme.ID,
		Title:       "Platform Engineer",
		Location:    "Munich",
		Description: "Kubernetes and Go infrastructure.",
	})
	if err != nil {
		t.Fatalf("seed p2: %v", err)
	}
	p3, err := svc.CreateManual(ctx, "user-1", jobposting.ManualInput{
		CompanyID:   beta.ID,
		Title:       "Frontend Developer",
		Location:    "Hamburg",
		Description: "TypeScript and CSS design systems.",
	})
	if err != nil {
		t.Fatalf("seed p3: %v", err)
	}
	p4, err := svc.CreateManual(ctx, "user-1", jobposting.ManualInput{
		CompanyID:   beta.ID,
		Title:       "Data Engineer",
		Location:    "Berlin",
		Description: "SQL pipelines in Postgres.",
	})
	if err != nil {
		t.Fatalf("seed p4: %v", err)
	}

	// Move p2 -> Saved, p3 -> Dismissed; p1 and p4 remain New
	if _, err := svc.UpdateTriageStatus(ctx, "user-1", p2.ID, jobposting.StatusSaved); err != nil {
		t.Fatalf("save p2: %v", err)
	}
	if _, err := svc.UpdateTriageStatus(ctx, "user-1", p3.ID, jobposting.StatusDismissed); err != nil {
		t.Fatalf("dismiss p3: %v", err)
	}

	// Empty status defaults to New and returns live counts across all Triage Statuses
	inboxNew, err := svc.ListInbox(ctx, "user-1", jobposting.ListFilter{})
	if err != nil {
		t.Fatalf("ListInbox default failed: %v", err)
	}
	if inboxNew.Status != jobposting.StatusNew {
		t.Errorf("expected default Status=new, got %q", inboxNew.Status)
	}
	if inboxNew.Counts.New != 2 || inboxNew.Counts.Saved != 1 || inboxNew.Counts.Dismissed != 1 {
		t.Errorf("expected counts {2,1,1}, got %+v", inboxNew.Counts)
	}
	if len(inboxNew.Postings) != 2 || inboxNew.TotalCount != 2 || inboxNew.TotalPages != 1 || inboxNew.Page != 1 {
		t.Errorf("unexpected default New page: len=%d total=%d pages=%d page=%d", len(inboxNew.Postings), inboxNew.TotalCount, inboxNew.TotalPages, inboxNew.Page)
	}
	if inboxNew.Postings[0].ID != p4.ID || inboxNew.Postings[1].ID != p1.ID {
		t.Errorf("expected newest-first [p4, p1], got [%s, %s]", inboxNew.Postings[0].ID, inboxNew.Postings[1].ID)
	}

	// Invalid status returns ErrInvalidTriageStatus
	if _, err := svc.ListInbox(ctx, "user-1", jobposting.ListFilter{Status: "invalid"}); !errors.Is(err, jobposting.ErrInvalidTriageStatus) {
		t.Errorf("expected ErrInvalidTriageStatus, got %v", err)
	}

	// Filter by Saved tab
	inboxSaved, err := svc.ListInbox(ctx, "user-1", jobposting.ListFilter{Status: jobposting.StatusSaved})
	if err != nil {
		t.Fatalf("ListInbox Saved failed: %v", err)
	}
	if len(inboxSaved.Postings) != 1 || inboxSaved.Postings[0].ID != p2.ID {
		t.Errorf("expected [p2] under Saved, got %+v", inboxSaved.Postings)
	}

	// Filter by Dismissed tab
	inboxDismissed, err := svc.ListInbox(ctx, "user-1", jobposting.ListFilter{Status: jobposting.StatusDismissed})
	if err != nil {
		t.Fatalf("ListInbox Dismissed failed: %v", err)
	}
	if len(inboxDismissed.Postings) != 1 || inboxDismissed.Postings[0].ID != p3.ID {
		t.Errorf("expected [p3] under Dismissed, got %+v", inboxDismissed.Postings)
	}

	// Filter by CompanyID + keyword search (matches description/title)
	filtered, err := svc.ListInbox(ctx, "user-1", jobposting.ListFilter{
		Status:    jobposting.StatusNew,
		CompanyID: acme.ID,
		Query:     "postgres",
	})
	if err != nil {
		t.Fatalf("ListInbox filtered failed: %v", err)
	}
	if len(filtered.Postings) != 1 || filtered.Postings[0].ID != p1.ID {
		t.Errorf("expected [p1] for acme+postgres, got %+v", filtered.Postings)
	}
	if filtered.Counts.New != 1 || filtered.Counts.Saved != 0 || filtered.Counts.Dismissed != 0 {
		t.Errorf("expected filtered counts {1,0,0}, got %+v", filtered.Counts)
	}

	// Pagination across 2 New postings with PageSize=1
	page1, err := svc.ListInbox(ctx, "user-1", jobposting.ListFilter{Status: jobposting.StatusNew, Page: 1, PageSize: 1})
	if err != nil {
		t.Fatalf("ListInbox page 1 failed: %v", err)
	}
	if len(page1.Postings) != 1 || page1.Postings[0].ID != p4.ID || page1.TotalPages != 2 || page1.TotalCount != 2 {
		t.Errorf("unexpected page 1: %+v", page1)
	}
	page2, err := svc.ListInbox(ctx, "user-1", jobposting.ListFilter{Status: jobposting.StatusNew, Page: 2, PageSize: 1})
	if err != nil {
		t.Fatalf("ListInbox page 2 failed: %v", err)
	}
	if len(page2.Postings) != 1 || page2.Postings[0].ID != p1.ID || page2.Page != 2 {
		t.Errorf("unexpected page 2: %+v", page2)
	}

	// Per-User isolation: user-2 sees zero postings and zero counts
	user2Inbox, err := svc.ListInbox(ctx, "user-2", jobposting.ListFilter{})
	if err != nil {
		t.Fatalf("ListInbox user-2 failed: %v", err)
	}
	if len(user2Inbox.Postings) != 0 || user2Inbox.Counts.New != 0 || user2Inbox.Counts.Saved != 0 || user2Inbox.Counts.Dismissed != 0 {
		t.Errorf("expected empty inbox for user-2, got %+v", user2Inbox)
	}
}
