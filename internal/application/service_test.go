package application_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zoranstankovic/gohunt/internal/application"
	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/jobposting"
)

type fakeCompanyResolver struct {
	companies map[string]company.Company
	nextID    int
}

func newFakeCompanyResolver() *fakeCompanyResolver {
	return &fakeCompanyResolver{companies: make(map[string]company.Company)}
}

func (f *fakeCompanyResolver) seed(userID, name string) company.Company {
	f.nextID++
	co := company.Company{
		ID:             fmt.Sprintf("co-%d", f.nextID),
		UserID:         userID,
		Name:           name,
		NormalizedName: company.NormalizeName(name),
	}
	f.companies[co.ID] = co
	return co
}

func (f *fakeCompanyResolver) Get(_ context.Context, userID, id string) (company.Company, error) {
	co, ok := f.companies[id]
	if !ok || co.UserID != userID {
		return company.Company{}, company.ErrNotFound
	}
	return co, nil
}

func (f *fakeCompanyResolver) ResolveOrCreate(_ context.Context, userID, name, _ string) (company.Company, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return company.Company{}, company.ErrInvalidName
	}
	norm := company.NormalizeName(trimmed)
	for _, co := range f.companies {
		if co.UserID == userID && co.NormalizedName == norm {
			return co, nil
		}
	}
	return f.seed(userID, trimmed), nil
}

type fakeJobPostingResolver struct {
	postings map[string]jobposting.JobPosting
}

func newFakeJobPostingResolver() *fakeJobPostingResolver {
	return &fakeJobPostingResolver{postings: make(map[string]jobposting.JobPosting)}
}

func (f *fakeJobPostingResolver) seed(p jobposting.JobPosting) jobposting.JobPosting {
	f.postings[p.ID] = p
	return p
}

func (f *fakeJobPostingResolver) Get(_ context.Context, userID, id string) (jobposting.JobPosting, error) {
	p, ok := f.postings[id]
	if !ok || p.UserID != userID {
		return jobposting.JobPosting{}, jobposting.ErrNotFound
	}
	return p, nil
}

type fakeApplicationStore struct {
	apps     map[string]application.Application
	history  map[string][]application.StatusHistoryEntry
	postings *fakeJobPostingResolver
	nextID   int
	nextHist int
}

func newFakeApplicationStore(postings *fakeJobPostingResolver) *fakeApplicationStore {
	return &fakeApplicationStore{
		apps:     make(map[string]application.Application),
		history:  make(map[string][]application.StatusHistoryEntry),
		postings: postings,
	}
}

func (f *fakeApplicationStore) Create(_ context.Context, userID string, rec application.CreateRecord) (application.Application, error) {
	if rec.JobPostingID != "" {
		for _, existing := range f.apps {
			if existing.UserID == userID && existing.JobPostingID == rec.JobPostingID {
				return application.Application{}, application.ErrDuplicateJobPosting
			}
		}
	}
	f.nextID++
	now := time.Now().UTC()
	app := application.Application{
		ID:           fmt.Sprintf("app-%d", f.nextID),
		UserID:       userID,
		CompanyID:    rec.CompanyID,
		CompanyName:  rec.CompanyName,
		JobPostingID: rec.JobPostingID,
		RoleTitle:    rec.RoleTitle,
		Stage:        rec.Stage,
		AppliedAt:    rec.AppliedAt,
		NextStepAt:   rec.NextStepAt,
		Notes:        rec.Notes,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	f.apps[app.ID] = app

	f.nextHist++
	f.history[app.ID] = []application.StatusHistoryEntry{
		{
			ID:            fmt.Sprintf("hist-%d", f.nextHist),
			ApplicationID: app.ID,
			FromStage:     "",
			ToStage:       rec.Stage,
			Note:          rec.StatusNote,
			ChangedAt:     now,
		},
	}

	if rec.JobPostingID != "" && rec.PromotePostingTriage && f.postings != nil {
		if p, ok := f.postings.postings[rec.JobPostingID]; ok && p.UserID == userID && p.TriageStatus == jobposting.StatusNew {
			p.TriageStatus = jobposting.StatusSaved
			f.postings.postings[rec.JobPostingID] = p
		}
	}

	return app, nil
}

func (f *fakeApplicationStore) GetByID(_ context.Context, userID, id string) (application.Detail, error) {
	app, ok := f.apps[id]
	if !ok || app.UserID != userID {
		return application.Detail{}, application.ErrNotFound
	}
	var linked *application.LinkedJobPosting
	if app.JobPostingID != "" && f.postings != nil {
		if p, ok := f.postings.postings[app.JobPostingID]; ok && p.UserID == userID {
			linked = &application.LinkedJobPosting{
				ID:          p.ID,
				Title:       p.Title,
				Location:    p.Location,
				Description: p.Description,
				ExternalURL: p.ExternalURL,
				Source:      p.Source,
				PublishedAt: p.PublishedAt,
			}
		}
	}
	hist := append([]application.StatusHistoryEntry(nil), f.history[id]...)
	return application.Detail{
		Application: app,
		JobPosting:  linked,
		History:     hist,
	}, nil
}

func (f *fakeApplicationStore) GetByJobPostingID(_ context.Context, userID, jobPostingID string) (application.Application, error) {
	for _, app := range f.apps {
		if app.UserID == userID && app.JobPostingID == jobPostingID {
			return app, nil
		}
	}
	return application.Application{}, application.ErrNotFound
}

func (f *fakeApplicationStore) ListFiltered(_ context.Context, userID string, filter application.ListFilter) ([]application.Application, error) {
	q := strings.ToLower(filter.Query)
	out := make([]application.Application, 0)
	for _, app := range f.apps {
		if app.UserID != userID {
			continue
		}
		if filter.Stage != "" && app.Stage != filter.Stage {
			continue
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(app.RoleTitle), q) &&
				!strings.Contains(strings.ToLower(app.CompanyName), q) &&
				!strings.Contains(strings.ToLower(app.Notes), q) {
				continue
			}
		}
		out = append(out, app)
	}
	return out, nil
}

func (f *fakeApplicationStore) CountByStage(_ context.Context, userID, query string) (application.StageCounts, error) {
	q := strings.ToLower(query)
	var counts application.StageCounts
	for _, app := range f.apps {
		if app.UserID != userID {
			continue
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(app.RoleTitle), q) &&
				!strings.Contains(strings.ToLower(app.CompanyName), q) &&
				!strings.Contains(strings.ToLower(app.Notes), q) {
				continue
			}
		}
		counts.Total++
		switch app.Stage {
		case application.StageWishlist:
			counts.Wishlist++
		case application.StageApplied:
			counts.Applied++
		case application.StageInterviewing:
			counts.Interviewing++
		case application.StageOffer:
			counts.Offer++
		case application.StageRejected:
			counts.Rejected++
		case application.StageWithdrawn:
			counts.Withdrawn++
		case application.StageGhosted:
			counts.Ghosted++
		}
	}
	return counts, nil
}

func (f *fakeApplicationStore) ListByCompany(_ context.Context, userID, companyID string) ([]application.Application, error) {
	out := make([]application.Application, 0)
	for _, app := range f.apps {
		if app.UserID == userID && app.CompanyID == companyID {
			out = append(out, app)
		}
	}
	return out, nil
}

func (f *fakeApplicationStore) TransitionStage(_ context.Context, userID, id string, toStage application.Stage, note string) (application.Application, application.StatusHistoryEntry, error) {
	app, ok := f.apps[id]
	if !ok || app.UserID != userID {
		return application.Application{}, application.StatusHistoryEntry{}, application.ErrNotFound
	}
	if app.Stage == toStage {
		return app, application.StatusHistoryEntry{}, nil
	}
	fromStage := app.Stage
	now := time.Now().UTC()
	app.Stage = toStage
	app.UpdatedAt = now
	f.apps[id] = app

	f.nextHist++
	entry := application.StatusHistoryEntry{
		ID:            fmt.Sprintf("hist-%d", f.nextHist),
		ApplicationID: app.ID,
		FromStage:     fromStage,
		ToStage:       toStage,
		Note:          note,
		ChangedAt:     now,
	}
	f.history[id] = append(f.history[id], entry)
	return app, entry, nil
}

func (f *fakeApplicationStore) UpdateDetails(_ context.Context, userID, id string, input application.UpdateDetailsInput) (application.Application, error) {
	app, ok := f.apps[id]
	if !ok || app.UserID != userID {
		return application.Application{}, application.ErrNotFound
	}
	app.AppliedAt = input.AppliedAt
	app.NextStepAt = input.NextStepAt
	app.Notes = input.Notes
	app.UpdatedAt = time.Now().UTC()
	f.apps[id] = app
	return app, nil
}

func TestParseStage_AcceptsAllSevenCanonicalStagesAndRejectsUnknown(t *testing.T) {
	cases := []struct {
		raw       string
		wantStage application.Stage
		wantLabel string
	}{
		{"wishlist", application.StageWishlist, "Wishlist"},
		{"  Applied ", application.StageApplied, "Applied"},
		{"INTERVIEWING", application.StageInterviewing, "Interviewing"},
		{"offer", application.StageOffer, "Offer"},
		{"Rejected", application.StageRejected, "Rejected"},
		{"withdrawn", application.StageWithdrawn, "Withdrawn"},
		{"ghosted", application.StageGhosted, "Ghosted"},
	}

	if len(application.AllStages) != 7 {
		t.Fatalf("expected 7 canonical Application Stages, got %d", len(application.AllStages))
	}

	for _, tc := range cases {
		got, err := application.ParseStage(tc.raw)
		if err != nil {
			t.Fatalf("ParseStage(%q) unexpected error: %v", tc.raw, err)
		}
		if got != tc.wantStage {
			t.Errorf("ParseStage(%q) = %q, want %q", tc.raw, got, tc.wantStage)
		}
		if !got.Valid() {
			t.Errorf("expected %q to be Valid()", got)
		}
		if got.Label() != tc.wantLabel {
			t.Errorf("Stage(%q).Label() = %q, want %q", got, got.Label(), tc.wantLabel)
		}
	}

	for _, invalid := range []string{"", "   ", "screening", "hired", "pending"} {
		_, err := application.ParseStage(invalid)
		if !errors.Is(err, application.ErrInvalidStage) {
			t.Errorf("ParseStage(%q) error = %v, want ErrInvalidStage", invalid, err)
		}
	}
}

func TestService_CreateUnsolicitedApplication(t *testing.T) {
	ctx := context.Background()
	companies := newFakeCompanyResolver()
	postings := newFakeJobPostingResolver()
	store := newFakeApplicationStore(postings)
	svc := application.NewService(store, companies, postings)

	acme := companies.seed("user-1", "Acme GmbH")
	nextStep := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)

	// Unsolicited application for existing Company defaults to Wishlist and records initial Status History.
	created, err := svc.Create(ctx, "user-1", application.CreateInput{
		CompanyID:  acme.ID,
		RoleTitle:  "  Staff Go Engineer  ",
		NextStepAt: &nextStep,
		Notes:      "  Reached out to CTO directly  ",
	})
	if err != nil {
		t.Fatalf("Create unsolicited failed: %v", err)
	}
	if created.CompanyID != acme.ID || created.CompanyName != "Acme GmbH" {
		t.Errorf("unexpected Company link: %+v", created)
	}
	if created.JobPostingID != "" {
		t.Errorf("expected empty JobPostingID for unsolicited application, got %q", created.JobPostingID)
	}
	if created.RoleTitle != "Staff Go Engineer" {
		t.Errorf("expected trimmed RoleTitle, got %q", created.RoleTitle)
	}
	if created.Stage != application.StageWishlist {
		t.Errorf("expected default StageWishlist, got %q", created.Stage)
	}
	if created.AppliedAt != nil {
		t.Errorf("expected nil AppliedAt for Wishlist, got %v", created.AppliedAt)
	}
	if created.Notes != "Reached out to CTO directly" {
		t.Errorf("expected trimmed Notes, got %q", created.Notes)
	}

	detail, err := svc.Get(ctx, "user-1", created.ID)
	if err != nil {
		t.Fatalf("Get created application failed: %v", err)
	}
	if detail.JobPosting != nil {
		t.Errorf("expected nil linked JobPosting for unsolicited application, got %+v", detail.JobPosting)
	}
	if len(detail.History) != 1 || detail.History[0].FromStage != "" || detail.History[0].ToStage != application.StageWishlist {
		t.Errorf("expected 1 initial Status History entry (nil -> wishlist), got %+v", detail.History)
	}

	// Unsolicited application creating a new Company in Applied stage.
	appliedAt := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	second, err := svc.Create(ctx, "user-1", application.CreateInput{
		NewCompanyName: "Zephyr Cloud AG",
		RoleTitle:      "Platform Architect",
		Stage:          application.StageApplied,
		AppliedAt:      &appliedAt,
	})
	if err != nil {
		t.Fatalf("Create unsolicited with new Company failed: %v", err)
	}
	if second.CompanyName != "Zephyr Cloud AG" || second.Stage != application.StageApplied || second.AppliedAt == nil || !second.AppliedAt.Equal(appliedAt) {
		t.Errorf("expected new Company + Applied stage + AppliedAt, got %+v", second)
	}

	// Validation errors: missing RoleTitle, missing Company, invalid Stage, other user's Company.
	otherCo := companies.seed("user-2", "Secret Corp")
	if _, err := svc.Create(ctx, "user-1", application.CreateInput{CompanyID: acme.ID, RoleTitle: "   "}); !errors.Is(err, application.ErrInvalidRoleTitle) {
		t.Errorf("expected ErrInvalidRoleTitle, got %v", err)
	}
	if _, err := svc.Create(ctx, "user-1", application.CreateInput{RoleTitle: "Backend Engineer"}); !errors.Is(err, application.ErrInvalidCompany) {
		t.Errorf("expected ErrInvalidCompany when no Company provided, got %v", err)
	}
	if _, err := svc.Create(ctx, "user-1", application.CreateInput{CompanyID: otherCo.ID, RoleTitle: "Backend Engineer"}); !errors.Is(err, application.ErrInvalidCompany) {
		t.Errorf("expected ErrInvalidCompany for other user's Company, got %v", err)
	}
	if _, err := svc.Create(ctx, "user-1", application.CreateInput{CompanyID: acme.ID, RoleTitle: "Backend Engineer", Stage: "bogus"}); !errors.Is(err, application.ErrInvalidStage) {
		t.Errorf("expected ErrInvalidStage, got %v", err)
	}
}

func TestService_CreateFromJobPosting(t *testing.T) {
	ctx := context.Background()
	companies := newFakeCompanyResolver()
	postings := newFakeJobPostingResolver()
	store := newFakeApplicationStore(postings)
	svc := application.NewService(store, companies, postings)

	acme := companies.seed("user-1", "Acme GmbH")
	newPosting := postings.seed(jobposting.JobPosting{
		ID:           "jp-1",
		UserID:       "user-1",
		CompanyID:    acme.ID,
		CompanyName:  acme.Name,
		Title:        "Senior Go Backend Engineer",
		Description:  "Full preserved description for Senior Go Backend Engineer.",
		TriageStatus: jobposting.StatusNew,
	})
	dismissedPosting := postings.seed(jobposting.JobPosting{
		ID:           "jp-2",
		UserID:       "user-1",
		CompanyID:    acme.ID,
		CompanyName:  acme.Name,
		Title:        "Legacy PHP Maintainer",
		Description:  "Legacy description.",
		TriageStatus: jobposting.StatusDismissed,
	})
	otherUserPosting := postings.seed(jobposting.JobPosting{
		ID:           "jp-other",
		UserID:       "user-2",
		CompanyID:    "co-other",
		CompanyName:  "Other Co",
		Title:        "Secret Role",
		TriageStatus: jobposting.StatusNew,
	})

	// Creating from a New Job Posting defaults RoleTitle & Company from the posting and promotes triage to Saved.
	created, err := svc.Create(ctx, "user-1", application.CreateInput{
		JobPostingID: newPosting.ID,
		Stage:        application.StageApplied,
	})
	if err != nil {
		t.Fatalf("Create from Job Posting failed: %v", err)
	}
	if created.CompanyID != acme.ID || created.JobPostingID != newPosting.ID || created.RoleTitle != "Senior Go Backend Engineer" {
		t.Errorf("expected Company and Title pre-filled from Job Posting, got %+v", created)
	}
	updatedPosting, _ := postings.Get(ctx, "user-1", newPosting.ID)
	if updatedPosting.TriageStatus != jobposting.StatusSaved {
		t.Errorf("expected New Job Posting triage to be promoted to Saved, got %q", updatedPosting.TriageStatus)
	}

	detail, err := svc.Get(ctx, "user-1", created.ID)
	if err != nil {
		t.Fatalf("Get created application failed: %v", err)
	}
	if detail.JobPosting == nil || detail.JobPosting.Description != "Full preserved description for Senior Go Backend Engineer." {
		t.Errorf("expected preserved Job Posting description in Detail, got %+v", detail.JobPosting)
	}

	// Duplicate Application for the same Job Posting is rejected.
	if _, err := svc.Create(ctx, "user-1", application.CreateInput{
		JobPostingID: newPosting.ID,
	}); !errors.Is(err, application.ErrDuplicateJobPosting) {
		t.Errorf("expected ErrDuplicateJobPosting for duplicate posting application, got %v", err)
	}

	// Creating from a Dismissed Job Posting allows custom RoleTitle and does NOT alter Dismissed triage status.
	customRole, err := svc.Create(ctx, "user-1", application.CreateInput{
		JobPostingID: dismissedPosting.ID,
		RoleTitle:    "Reconsidered Role",
	})
	if err != nil {
		t.Fatalf("Create from dismissed posting failed: %v", err)
	}
	if customRole.RoleTitle != "Reconsidered Role" {
		t.Errorf("expected overridden RoleTitle, got %q", customRole.RoleTitle)
	}
	stillDismissed, _ := postings.Get(ctx, "user-1", dismissedPosting.ID)
	if stillDismissed.TriageStatus != jobposting.StatusDismissed {
		t.Errorf("expected Dismissed Job Posting to stay Dismissed, got %q", stillDismissed.TriageStatus)
	}

	// Other user's Job Posting or unknown Job Posting returns ErrInvalidJobPosting.
	if _, err := svc.Create(ctx, "user-1", application.CreateInput{JobPostingID: otherUserPosting.ID}); !errors.Is(err, application.ErrInvalidJobPosting) {
		t.Errorf("expected ErrInvalidJobPosting for other user's posting, got %v", err)
	}
	if _, err := svc.Create(ctx, "user-1", application.CreateInput{JobPostingID: "missing-jp"}); !errors.Is(err, application.ErrInvalidJobPosting) {
		t.Errorf("expected ErrInvalidJobPosting for missing posting, got %v", err)
	}
}

func TestService_TransitionStageAllowsFreeTransitionsAndRecordsHistory(t *testing.T) {
	ctx := context.Background()
	companies := newFakeCompanyResolver()
	postings := newFakeJobPostingResolver()
	store := newFakeApplicationStore(postings)
	svc := application.NewService(store, companies, postings)

	acme := companies.seed("user-1", "Acme GmbH")
	app, err := svc.Create(ctx, "user-1", application.CreateInput{
		CompanyID: acme.ID,
		RoleTitle: "Backend Engineer",
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	// Free transitions: Wishlist -> Offer -> Applied -> Ghosted -> Interviewing
	transitions := []struct {
		to   application.Stage
		note string
	}{
		{application.StageOffer, "  Fast-track verbal offer  "},
		{application.StageApplied, "Formal application submitted for HR paperwork"},
		{application.StageGhosted, ""},
		{application.StageInterviewing, "Recruiter followed up after 3 weeks"},
	}

	prevStage := application.StageWishlist
	for _, tr := range transitions {
		updated, entry, err := svc.TransitionStage(ctx, "user-1", app.ID, tr.to, tr.note)
		if err != nil {
			t.Fatalf("TransitionStage(%s -> %s) failed: %v", prevStage, tr.to, err)
		}
		if updated.Stage != tr.to {
			t.Errorf("expected stage %q, got %q", tr.to, updated.Stage)
		}
		if entry.FromStage != prevStage || entry.ToStage != tr.to || entry.Note != strings.TrimSpace(tr.note) {
			t.Errorf("unexpected StatusHistoryEntry: got %+v, want from=%q to=%q note=%q", entry, prevStage, tr.to, strings.TrimSpace(tr.note))
		}
		prevStage = tr.to
	}

	// Submitting the current stage again is a no-op and does not append a spurious Status History row.
	sameApp, sameEntry, err := svc.TransitionStage(ctx, "user-1", app.ID, application.StageInterviewing, "Duplicate click")
	if err != nil {
		t.Fatalf("same-stage TransitionStage failed: %v", err)
	}
	if sameApp.Stage != application.StageInterviewing || sameEntry.ID != "" {
		t.Errorf("expected no-op on same-stage transition, got app=%+v entry=%+v", sameApp, sameEntry)
	}

	detail, err := svc.Get(ctx, "user-1", app.ID)
	if err != nil {
		t.Fatalf("Get after transitions failed: %v", err)
	}
	if len(detail.History) != 5 {
		t.Fatalf("expected 5 chronological Status History entries (1 initial + 4 transitions), got %d", len(detail.History))
	}
	wantToStages := []application.Stage{
		application.StageWishlist,
		application.StageOffer,
		application.StageApplied,
		application.StageGhosted,
		application.StageInterviewing,
	}
	for i, want := range wantToStages {
		if detail.History[i].ToStage != want {
			t.Errorf("history[%d].ToStage = %q, want %q", i, detail.History[i].ToStage, want)
		}
	}

	// Invalid stage and wrong user are rejected.
	if _, _, err := svc.TransitionStage(ctx, "user-1", app.ID, "invalid", ""); !errors.Is(err, application.ErrInvalidStage) {
		t.Errorf("expected ErrInvalidStage, got %v", err)
	}
	if _, _, err := svc.TransitionStage(ctx, "user-2", app.ID, application.StageRejected, ""); !errors.Is(err, application.ErrNotFound) {
		t.Errorf("expected ErrNotFound for other user, got %v", err)
	}
}

func TestService_UpdateDetailsListAndCompanyQueries(t *testing.T) {
	ctx := context.Background()
	companies := newFakeCompanyResolver()
	postings := newFakeJobPostingResolver()
	store := newFakeApplicationStore(postings)
	svc := application.NewService(store, companies, postings)

	acme := companies.seed("user-1", "Acme GmbH")
	beta := companies.seed("user-1", "Beta Systems")
	jp := postings.seed(jobposting.JobPosting{
		ID:          "jp-10",
		UserID:      "user-1",
		CompanyID:   acme.ID,
		CompanyName: acme.Name,
		Title:       "Go Systems Engineer",
	})

	app1, err := svc.Create(ctx, "user-1", application.CreateInput{
		JobPostingID: jp.ID,
		Stage:        application.StageApplied,
	})
	if err != nil {
		t.Fatalf("create app1: %v", err)
	}
	app2, err := svc.Create(ctx, "user-1", application.CreateInput{
		CompanyID: acme.ID,
		RoleTitle: "Platform Lead",
		Stage:     application.StageInterviewing,
		Notes:     "Second round system design",
	})
	if err != nil {
		t.Fatalf("create app2: %v", err)
	}
	if _, err := svc.Create(ctx, "user-1", application.CreateInput{
		CompanyID: beta.ID,
		RoleTitle: "Staff SRE",
		Stage:     application.StageWishlist,
	}); err != nil {
		t.Fatalf("create app3: %v", err)
	}

	// UpdateDetails updates AppliedAt, NextStepAt, and trimmed Notes.
	appliedAt := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	nextStepAt := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	updated, err := svc.UpdateDetails(ctx, "user-1", app1.ID, application.UpdateDetailsInput{
		AppliedAt:  &appliedAt,
		NextStepAt: &nextStepAt,
		Notes:      "  Prep distributed systems questions  ",
	})
	if err != nil {
		t.Fatalf("UpdateDetails failed: %v", err)
	}
	if updated.AppliedAt == nil || !updated.AppliedAt.Equal(appliedAt) {
		t.Errorf("expected AppliedAt %v, got %v", appliedAt, updated.AppliedAt)
	}
	if updated.NextStepAt == nil || !updated.NextStepAt.Equal(nextStepAt) {
		t.Errorf("expected NextStepAt %v, got %v", nextStepAt, updated.NextStepAt)
	}
	if updated.Notes != "Prep distributed systems questions" {
		t.Errorf("expected trimmed Notes, got %q", updated.Notes)
	}

	// List without stage returns all Applications + full StageCounts.
	allRes, err := svc.List(ctx, "user-1", application.ListFilter{})
	if err != nil {
		t.Fatalf("List all failed: %v", err)
	}
	if len(allRes.Applications) != 3 || allRes.Counts.Total != 3 || allRes.Counts.Applied != 1 || allRes.Counts.Interviewing != 1 || allRes.Counts.Wishlist != 1 {
		t.Errorf("unexpected List all result: %+v", allRes)
	}

	// List filtered by stage and query returns matching Applications while Counts reflect query across all stages.
	filtered, err := svc.List(ctx, "user-1", application.ListFilter{
		Stage: application.StageInterviewing,
		Query: "  Acme  ",
	})
	if err != nil {
		t.Fatalf("List filtered failed: %v", err)
	}
	if len(filtered.Applications) != 1 || filtered.Applications[0].ID != app2.ID {
		t.Errorf("expected only app2, got %+v", filtered.Applications)
	}
	if filtered.Counts.Total != 2 || filtered.Counts.Applied != 1 || filtered.Counts.Interviewing != 1 {
		t.Errorf("expected query-scoped counts {Total:2, Applied:1, Interviewing:1}, got %+v", filtered.Counts)
	}

	// Invalid stage filter returns ErrInvalidStage.
	if _, err := svc.List(ctx, "user-1", application.ListFilter{Stage: "unknown"}); !errors.Is(err, application.ErrInvalidStage) {
		t.Errorf("expected ErrInvalidStage for invalid stage filter, got %v", err)
	}

	// ListByCompany returns only Applications for that Company.
	acmeApps, err := svc.ListByCompany(ctx, "user-1", acme.ID)
	if err != nil {
		t.Fatalf("ListByCompany failed: %v", err)
	}
	if len(acmeApps) != 2 {
		t.Errorf("expected 2 Applications for Acme, got %d", len(acmeApps))
	}

	// GetByJobPosting resolves the linked Application and returns ErrNotFound if none exists.
	byJP, err := svc.GetByJobPosting(ctx, "user-1", jp.ID)
	if err != nil || byJP.ID != app1.ID {
		t.Errorf("expected GetByJobPosting to return %s, got %+v (err=%v)", app1.ID, byJP, err)
	}
	if _, err := svc.GetByJobPosting(ctx, "user-1", "no-such-posting"); !errors.Is(err, application.ErrNotFound) {
		t.Errorf("expected ErrNotFound for unlinked Job Posting, got %v", err)
	}
}
