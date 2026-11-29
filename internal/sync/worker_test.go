package sync_test

import (
	"context"
	"errors"
	gosync "sync"
	"testing"
	"time"

	"github.com/zoranstankovic/gohunt/internal/jobposting"
	"github.com/zoranstankovic/gohunt/internal/jobsource"
	"github.com/zoranstankovic/gohunt/internal/savedsearch"
	workersync "github.com/zoranstankovic/gohunt/internal/sync"
)

type fakeSearchStore struct {
	mu       gosync.Mutex
	searches map[string]savedsearch.SavedSearch
}

func newFakeSearchStore(items ...savedsearch.SavedSearch) *fakeSearchStore {
	m := make(map[string]savedsearch.SavedSearch, len(items))
	for _, s := range items {
		m[s.ID] = s
	}
	return &fakeSearchStore{searches: m}
}

func (f *fakeSearchStore) GetByID(_ context.Context, userID, id string) (savedsearch.SavedSearch, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.searches[id]
	if !ok || s.UserID != userID {
		return savedsearch.SavedSearch{}, savedsearch.ErrNotFound
	}
	return s, nil
}

func (f *fakeSearchStore) ClaimDue(_ context.Context, now time.Time, limit int, leaseUntil time.Time) ([]savedsearch.SavedSearch, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var due []savedsearch.SavedSearch
	for id, s := range f.searches {
		if !s.Enabled {
			continue
		}
		if s.NextSyncAt != nil && s.NextSyncAt.After(now) {
			continue
		}
		lease := leaseUntil.UTC()
		s.NextSyncAt = &lease
		f.searches[id] = s
		due = append(due, s)
		if len(due) >= limit {
			break
		}
	}
	return due, nil
}

func (f *fakeSearchStore) RecordSyncResult(_ context.Context, userID, id string, rec savedsearch.SyncResultRecord) (savedsearch.SavedSearch, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.searches[id]
	if !ok || s.UserID != userID {
		return savedsearch.SavedSearch{}, savedsearch.ErrNotFound
	}
	if rec.LastSyncedAt != nil {
		t := rec.LastSyncedAt.UTC()
		s.LastSyncedAt = &t
	}
	if s.Enabled {
		next := rec.NextSyncAt.UTC()
		s.NextSyncAt = &next
	} else {
		s.NextSyncAt = nil
	}
	s.LastError = rec.LastError
	f.searches[id] = s
	return s, nil
}

type fakePostingSyncer struct {
	mu          gosync.Mutex
	searchFn    func(ctx context.Context, userID string, params jobsource.SearchParams) (jobposting.ExternalSearchResult, error)
	importFn    func(ctx context.Context, userID, externalID string) (jobposting.ImportResult, error)
	importedIDs []string
}

func (f *fakePostingSyncer) SearchExternal(ctx context.Context, userID string, params jobsource.SearchParams) (jobposting.ExternalSearchResult, error) {
	if f.searchFn != nil {
		return f.searchFn(ctx, userID, params)
	}
	return jobposting.ExternalSearchResult{}, nil
}

func (f *fakePostingSyncer) ImportExternal(ctx context.Context, userID, externalID string) (jobposting.ImportResult, error) {
	f.mu.Lock()
	f.importedIDs = append(f.importedIDs, externalID)
	f.mu.Unlock()
	if f.importFn != nil {
		return f.importFn(ctx, userID, externalID)
	}
	return jobposting.ImportResult{
		Posting: jobposting.JobPosting{
			ID:           "jp-" + externalID,
			ExternalID:   externalID,
			TriageStatus: jobposting.StatusNew,
		},
		Created: true,
	}, nil
}

func TestWorker_SyncNowImportsNewAndSkipsAlreadyImported(t *testing.T) {
	fixedNow := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	store := newFakeSearchStore(savedsearch.SavedSearch{
		ID:                  "ss-1",
		UserID:              "alice",
		Name:                "Go Berlin",
		Source:              "arbeitsagentur",
		QueryWas:            "Go",
		QueryWo:             "Berlin",
		RadiusKm:            25,
		IncludeTempAgency:   false,
		SyncIntervalMinutes: 120,
		Enabled:             true,
		LastError:           "previous transient error",
	})

	var capturedParams jobsource.SearchParams
	syncer := &fakePostingSyncer{
		searchFn: func(_ context.Context, _ string, params jobsource.SearchParams) (jobposting.ExternalSearchResult, error) {
			capturedParams = params
			return jobposting.ExternalSearchResult{
				Items: []jobposting.ExternalSearchItem{
					{
						ExternalPostingSummary: jobsource.ExternalPostingSummary{ExternalID: "ext-new-1", Title: "Go Engineer"},
						AlreadyImported:        false,
					},
					{
						ExternalPostingSummary: jobsource.ExternalPostingSummary{ExternalID: "ext-dismissed", Title: "Dismissed Role"},
						AlreadyImported:        true,
						ImportedPostingID:      "jp-dismissed",
					},
					{
						ExternalPostingSummary: jobsource.ExternalPostingSummary{ExternalID: "ext-saved", Title: "Saved Role"},
						AlreadyImported:        true,
						ImportedPostingID:      "jp-saved",
					},
					{
						ExternalPostingSummary: jobsource.ExternalPostingSummary{ExternalID: "ext-new-2", Title: "Staff Go Engineer"},
						AlreadyImported:        false,
					},
				},
				TotalCount: 4,
				Page:       1,
				PageSize:   25,
			}, nil
		},
	}

	w := workersync.NewWorker(store, syncer, workersync.WithClock(func() time.Time { return fixedNow }))

	summary, err := w.SyncNow(context.Background(), "alice", "ss-1")
	if err != nil {
		t.Fatalf("SyncNow returned unexpected error: %v", err)
	}

	if summary.Found != 4 || summary.Imported != 2 || summary.Skipped != 2 || summary.Failed != 0 {
		t.Errorf("unexpected summary: %+v", summary)
	}
	if len(syncer.importedIDs) != 2 || syncer.importedIDs[0] != "ext-new-1" || syncer.importedIDs[1] != "ext-new-2" {
		t.Errorf("expected only new external IDs imported, got %v", syncer.importedIDs)
	}
	if capturedParams.Query != "Go" || capturedParams.Location != "Berlin" || capturedParams.RadiusKm != 25 || capturedParams.IncludeTempAgency == nil || *capturedParams.IncludeTempAgency != false {
		t.Errorf("unexpected search params passed to JobSource: %+v", capturedParams)
	}
	if summary.Search.LastSyncedAt == nil || !summary.Search.LastSyncedAt.Equal(fixedNow) {
		t.Errorf("expected LastSyncedAt=%v, got %v", fixedNow, summary.Search.LastSyncedAt)
	}
	wantNext := fixedNow.Add(120 * time.Minute)
	if summary.Search.NextSyncAt == nil || !summary.Search.NextSyncAt.Equal(wantNext) {
		t.Errorf("expected NextSyncAt=%v, got %v", wantNext, summary.Search.NextSyncAt)
	}
	if summary.Search.LastError != "" {
		t.Errorf("expected LastError cleared on clean sync, got %q", summary.Search.LastError)
	}

	// Per-User isolation on SyncNow
	if _, err := w.SyncNow(context.Background(), "bob", "ss-1"); !errors.Is(err, savedsearch.ErrNotFound) {
		t.Errorf("expected ErrNotFound when bob triggers alice's search, got %v", err)
	}
}

func TestWorker_PartialFailureResilienceAndSearchFailureRecording(t *testing.T) {
	fixedNow := time.Date(2026, 11, 29, 13, 0, 0, 0, time.UTC)
	prevSync := fixedNow.Add(-6 * time.Hour)

	store := newFakeSearchStore(
		savedsearch.SavedSearch{
			ID:                  "ss-partial",
			UserID:              "alice",
			Name:                "Partial Failure Search",
			Source:              "arbeitsagentur",
			QueryWas:            "Backend",
			SyncIntervalMinutes: 60,
			Enabled:             true,
		},
		savedsearch.SavedSearch{
			ID:                  "ss-down",
			UserID:              "alice",
			Name:                "Upstream Down Search",
			Source:              "arbeitsagentur",
			QueryWas:            "Go",
			SyncIntervalMinutes: 90,
			Enabled:             true,
			LastSyncedAt:        &prevSync,
		},
	)

	// 1. Partial failure: second posting returns 410/NotFound, third still imports
	partialSyncer := &fakePostingSyncer{
		searchFn: func(_ context.Context, _ string, _ jobsource.SearchParams) (jobposting.ExternalSearchResult, error) {
			return jobposting.ExternalSearchResult{
				Items: []jobposting.ExternalSearchItem{
					{ExternalPostingSummary: jobsource.ExternalPostingSummary{ExternalID: "ok-1"}},
					{ExternalPostingSummary: jobsource.ExternalPostingSummary{ExternalID: "gone-2"}},
					{ExternalPostingSummary: jobsource.ExternalPostingSummary{ExternalID: "ok-3"}},
				},
				TotalCount: 3,
				Page:       1,
				PageSize:   25,
			}, nil
		},
		importFn: func(_ context.Context, _, extID string) (jobposting.ImportResult, error) {
			if extID == "gone-2" {
				return jobposting.ImportResult{}, jobsource.ErrNotFound
			}
			return jobposting.ImportResult{Posting: jobposting.JobPosting{ID: "jp-" + extID}, Created: true}, nil
		},
	}

	wPartial := workersync.NewWorker(store, partialSyncer, workersync.WithClock(func() time.Time { return fixedNow }))
	summary, err := wPartial.SyncNow(context.Background(), "alice", "ss-partial")
	if err == nil {
		t.Fatal("expected partial error returned from SyncNow")
	}
	if summary.Imported != 2 || summary.Failed != 1 {
		t.Errorf("expected 2 imported and 1 failed, got %+v", summary)
	}
	if summary.Search.LastSyncedAt == nil || !summary.Search.LastSyncedAt.Equal(fixedNow) {
		t.Errorf("expected LastSyncedAt updated on partial sync, got %v", summary.Search.LastSyncedAt)
	}
	if summary.Search.LastError == "" {
		t.Error("expected LastError recorded on partial failure")
	}

	// 2. Full search failure: preserves prior LastSyncedAt, records LastError, schedules NextSyncAt forward
	downSyncer := &fakePostingSyncer{
		searchFn: func(_ context.Context, _ string, _ jobsource.SearchParams) (jobposting.ExternalSearchResult, error) {
			return jobposting.ExternalSearchResult{}, jobsource.ErrUpstream
		},
	}
	wDown := workersync.NewWorker(store, downSyncer, workersync.WithClock(func() time.Time { return fixedNow }))
	downSummary, err := wDown.SyncNow(context.Background(), "alice", "ss-down")
	if !errors.Is(err, jobsource.ErrUpstream) {
		t.Fatalf("expected ErrUpstream, got %v", err)
	}
	if downSummary.Search.LastSyncedAt == nil || !downSummary.Search.LastSyncedAt.Equal(prevSync) {
		t.Errorf("expected prior LastSyncedAt %v preserved on full search failure, got %v", prevSync, downSummary.Search.LastSyncedAt)
	}
	if downSummary.Search.LastError == "" {
		t.Error("expected LastError recorded on upstream failure")
	}
	wantNext := fixedNow.Add(90 * time.Minute)
	if downSummary.Search.NextSyncAt == nil || !downSummary.Search.NextSyncAt.Equal(wantNext) {
		t.Errorf("expected NextSyncAt=%v after failure, got %v", wantNext, downSummary.Search.NextSyncAt)
	}
}

func TestWorker_PreventsOverlappingSyncRuns(t *testing.T) {
	store := newFakeSearchStore(savedsearch.SavedSearch{
		ID:                  "ss-1",
		UserID:              "alice",
		Name:                "Go Berlin",
		Source:              "arbeitsagentur",
		QueryWas:            "Go",
		SyncIntervalMinutes: 60,
		Enabled:             true,
	})

	started := make(chan struct{})
	release := make(chan struct{})

	syncer := &fakePostingSyncer{
		searchFn: func(ctx context.Context, _ string, _ jobsource.SearchParams) (jobposting.ExternalSearchResult, error) {
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-release:
				return jobposting.ExternalSearchResult{}, nil
			case <-ctx.Done():
				return jobposting.ExternalSearchResult{}, ctx.Err()
			}
		},
	}

	w := workersync.NewWorker(store, syncer)

	firstDone := make(chan error, 1)
	go func() {
		_, err := w.SyncNow(context.Background(), "alice", "ss-1")
		firstDone <- err
	}()

	<-started

	// Concurrent SyncNow on same search returns ErrSyncInProgress
	if _, err := w.SyncNow(context.Background(), "alice", "ss-1"); !errors.Is(err, workersync.ErrSyncInProgress) {
		t.Fatalf("expected ErrSyncInProgress for overlapping SyncNow, got %v", err)
	}

	// Concurrent RunOnce skips the in-flight search cleanly without blocking or failing
	if err := w.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce should skip in-flight search without error, got %v", err)
	}

	close(release)
	if err := <-firstDone; err != nil {
		t.Fatalf("first SyncNow failed: %v", err)
	}
}

func TestWorker_RunPollsDueSearchesAndShutsDownGracefully(t *testing.T) {
	dueAt := time.Now().UTC().Add(-time.Minute)
	futureAt := time.Now().UTC().Add(2 * time.Hour)

	store := newFakeSearchStore(
		savedsearch.SavedSearch{
			ID:                  "ss-due",
			UserID:              "alice",
			Name:                "Due Search",
			Source:              "arbeitsagentur",
			QueryWas:            "Go",
			SyncIntervalMinutes: 60,
			Enabled:             true,
			NextSyncAt:          &dueAt,
		},
		savedsearch.SavedSearch{
			ID:                  "ss-future",
			UserID:              "alice",
			Name:                "Future Search",
			Source:              "arbeitsagentur",
			QueryWas:            "Rust",
			SyncIntervalMinutes: 60,
			Enabled:             true,
			NextSyncAt:          &futureAt,
		},
		savedsearch.SavedSearch{
			ID:                  "ss-disabled",
			UserID:              "alice",
			Name:                "Disabled Search",
			Source:              "arbeitsagentur",
			QueryWas:            "Python",
			SyncIntervalMinutes: 60,
			Enabled:             false,
		},
	)

	synced := make(chan string, 4)
	syncer := &fakePostingSyncer{
		searchFn: func(_ context.Context, _ string, params jobsource.SearchParams) (jobposting.ExternalSearchResult, error) {
			synced <- params.Query
			return jobposting.ExternalSearchResult{
				Items: []jobposting.ExternalSearchItem{
					{ExternalPostingSummary: jobsource.ExternalPostingSummary{ExternalID: "ext-" + params.Query}},
				},
				TotalCount: 1,
				Page:       1,
				PageSize:   25,
			}, nil
		},
	}

	w := workersync.NewWorker(store, syncer, workersync.WithPollInterval(20*time.Millisecond))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx)
	}()

	select {
	case q := <-synced:
		if q != "Go" {
			t.Errorf("expected only due search 'Go' synced, got %q", q)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for background worker to sync due search")
	}

	// Cancel context and verify clean graceful shutdown
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop cleanly after context cancellation")
	}

	// Verify only due search was updated; future and disabled were untouched
	dueSearch, _ := store.GetByID(context.Background(), "alice", "ss-due")
	if dueSearch.LastSyncedAt == nil {
		t.Error("expected due search LastSyncedAt to be set")
	}
	futureSearch, _ := store.GetByID(context.Background(), "alice", "ss-future")
	if futureSearch.LastSyncedAt != nil {
		t.Error("expected future search not to be synced")
	}
	disabledSearch, _ := store.GetByID(context.Background(), "alice", "ss-disabled")
	if disabledSearch.LastSyncedAt != nil {
		t.Error("expected disabled search not to be synced")
	}
}

func TestWorker_RunAbortsInFlightSyncCleanlyOnShutdown(t *testing.T) {
	dueAt := time.Now().UTC().Add(-time.Minute)
	store := newFakeSearchStore(savedsearch.SavedSearch{
		ID:                  "ss-inflight",
		UserID:              "alice",
		Name:                "In-Flight Search",
		Source:              "arbeitsagentur",
		QueryWas:            "Go",
		SyncIntervalMinutes: 60,
		Enabled:             true,
		NextSyncAt:          &dueAt,
	})

	inFlight := make(chan struct{})
	syncer := &fakePostingSyncer{
		searchFn: func(ctx context.Context, _ string, _ jobsource.SearchParams) (jobposting.ExternalSearchResult, error) {
			close(inFlight)
			<-ctx.Done()
			return jobposting.ExternalSearchResult{}, ctx.Err()
		},
	}

	w := workersync.NewWorker(store, syncer, workersync.WithPollInterval(50*time.Millisecond))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx)
	}()

	select {
	case <-inFlight:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("timed out waiting for in-flight sync to start")
	}

	// Cancel mid-sync and verify Run exits promptly without writing a false LastError
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not abort in-flight sync promptly on shutdown")
	}

	got, _ := store.GetByID(context.Background(), "alice", "ss-inflight")
	if got.LastError != "" {
		t.Errorf("expected no LastError recorded on graceful shutdown abort, got %q", got.LastError)
	}
}
