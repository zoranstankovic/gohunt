package sync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	gosync "sync"
	"time"

	"github.com/zoranstankovic/gohunt/internal/jobposting"
	"github.com/zoranstankovic/gohunt/internal/jobsource"
	"github.com/zoranstankovic/gohunt/internal/savedsearch"
)

const (
	defaultPollInterval  = 1 * time.Minute
	defaultBatchSize     = 10
	defaultPageSize      = 25
	defaultMaxPages      = 2
	defaultLeaseDuration = 10 * time.Minute
)

// ErrSyncInProgress is returned by SyncNow when the same Saved Search is already being synced.
var ErrSyncInProgress = errors.New("saved search sync already in progress")

// Store defines the persistence operations required by the sync Worker.
type Store interface {
	GetByID(ctx context.Context, userID, id string) (savedsearch.SavedSearch, error)
	ClaimDue(ctx context.Context, now time.Time, limit int, leaseUntil time.Time) ([]savedsearch.SavedSearch, error)
	RecordSyncResult(ctx context.Context, userID, id string, rec savedsearch.SyncResultRecord) (savedsearch.SavedSearch, error)
}

// PostingSyncer defines external Job Posting search and import operations used by the Worker.
type PostingSyncer interface {
	SearchExternal(ctx context.Context, userID string, params jobsource.SearchParams) (jobposting.ExternalSearchResult, error)
	ImportExternal(ctx context.Context, userID, externalID string) (jobposting.ImportResult, error)
}

// Summary reports the outcome of syncing a single Saved Search.
type Summary struct {
	Search   savedsearch.SavedSearch
	Recorded bool
	Found    int
	Imported int
	Skipped  int
	Failed   int
	Err      error
}

// Option configures a Worker.
type Option func(*Worker)

// WithPollInterval overrides how often Run checks for due Saved Searches.
func WithPollInterval(d time.Duration) Option {
	return func(w *Worker) {
		if d > 0 {
			w.pollInterval = d
		}
	}
}

// WithLogger sets the structured logger used by the Worker.
func WithLogger(logger *slog.Logger) Option {
	return func(w *Worker) {
		if logger != nil {
			w.logger = logger
		}
	}
}

// WithClock overrides the clock function used for timestamps and scheduling (useful in tests).
func WithClock(clock func() time.Time) Option {
	return func(w *Worker) {
		if clock != nil {
			w.now = clock
		}
	}
}

// Worker coordinates periodic and on-demand syncing of Saved Searches into User-owned Job Postings.
type Worker struct {
	store         Store
	postings      PostingSyncer
	pollInterval  time.Duration
	batchSize     int
	pageSize      int
	maxPages      int
	leaseDuration time.Duration
	logger        *slog.Logger
	now           func() time.Time

	mu       gosync.Mutex
	inFlight map[string]struct{}
}

// NewWorker constructs a sync Worker with safe production defaults.
func NewWorker(store Store, postings PostingSyncer, opts ...Option) *Worker {
	w := &Worker{
		store:         store,
		postings:      postings,
		pollInterval:  defaultPollInterval,
		batchSize:     defaultBatchSize,
		pageSize:      defaultPageSize,
		maxPages:      defaultMaxPages,
		leaseDuration: defaultLeaseDuration,
		logger:        slog.Default(),
		now:           func() time.Time { return time.Now().UTC() },
		inFlight:      make(map[string]struct{}),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(w)
		}
	}
	return w
}

// Run starts the background polling loop and blocks until ctx is canceled.
func (w *Worker) Run(ctx context.Context) {
	w.logger.Info("starting saved search sync worker", "poll_interval", w.pollInterval.String())
	defer w.logger.Info("saved search sync worker stopped cleanly")

	if ctx.Err() != nil {
		return
	}

	if err := w.RunOnce(ctx); err != nil && ctx.Err() == nil {
		w.logger.Error("saved search sync poll failed", "error", err)
	}

	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := w.RunOnce(ctx); err != nil && ctx.Err() == nil {
				w.logger.Error("saved search sync poll failed", "error", err)
			}
		}
	}
}

// RunOnce claims currently due Saved Searches and syncs each one sequentially.
func (w *Worker) RunOnce(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	now := w.now()
	due, err := w.store.ClaimDue(ctx, now, w.batchSize, now.Add(w.leaseDuration))
	if err != nil {
		return err
	}

	for _, search := range due {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !w.tryAcquire(search.ID) {
			w.logger.Debug("skipping due saved search already syncing", "saved_search_id", search.ID)
			continue
		}
		summary, err := w.syncSearch(ctx, search)
		w.release(search.ID)
		if err != nil && ctx.Err() == nil {
			w.logger.Warn("saved search sync finished with error",
				"saved_search_id", search.ID,
				"user_id", search.UserID,
				"imported", summary.Imported,
				"failed", summary.Failed,
				"error", err,
			)
		}
	}
	return nil
}

// SyncNow triggers an immediate sync for a User-owned Saved Search, preventing overlapping runs
// for the same search ID.
func (w *Worker) SyncNow(ctx context.Context, userID, searchID string) (Summary, error) {
	search, err := w.store.GetByID(ctx, userID, searchID)
	if err != nil {
		return Summary{}, err
	}

	if !w.tryAcquire(search.ID) {
		return Summary{}, ErrSyncInProgress
	}
	defer w.release(search.ID)

	return w.syncSearch(ctx, search)
}

func (w *Worker) tryAcquire(searchID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, busy := w.inFlight[searchID]; busy {
		return false
	}
	w.inFlight[searchID] = struct{}{}
	return true
}

func (w *Worker) release(searchID string) {
	w.mu.Lock()
	delete(w.inFlight, searchID)
	w.mu.Unlock()
}

func (w *Worker) syncSearch(ctx context.Context, search savedsearch.SavedSearch) (Summary, error) {
	summary := Summary{Search: search}
	seen := make(map[string]struct{})
	var partialErrors []error

	includeTemp := search.IncludeTempAgency
	for page := 1; page <= w.maxPages; page++ {
		if ctx.Err() != nil {
			return summary, ctx.Err()
		}

		res, err := w.postings.SearchExternal(ctx, search.UserID, jobsource.SearchParams{
			Query:             search.QueryWas,
			Location:          search.QueryWo,
			RadiusKm:          search.RadiusKm,
			IncludeTempAgency: &includeTemp,
			Page:              page,
			PageSize:          w.pageSize,
		})
		if err != nil {
			if ctx.Err() != nil {
				return summary, ctx.Err()
			}
			if page == 1 {
				completedAt := w.now()
				nextSync := nextSyncTime(completedAt, search.SyncIntervalMinutes)
				updated, recErr := w.store.RecordSyncResult(ctx, search.UserID, search.ID, savedsearch.SyncResultRecord{
					LastSyncedAt: nil,
					NextSyncAt:   nextSync,
					LastError:    err.Error(),
				})
				if recErr == nil {
					summary.Search = updated
					summary.Recorded = true
				} else if !errors.Is(recErr, savedsearch.ErrNotFound) {
					w.logger.Error("failed to record sync error", "saved_search_id", search.ID, "error", recErr)
				}
				summary.Err = err
				return summary, err
			}
			partialErrors = append(partialErrors, fmt.Errorf("page %d search failed: %w", page, err))
			break
		}

		for _, item := range res.Items {
			if ctx.Err() != nil {
				return summary, ctx.Err()
			}
			extID := strings.TrimSpace(item.ExternalID)
			if extID == "" {
				continue
			}
			if _, dup := seen[extID]; dup {
				continue
			}
			seen[extID] = struct{}{}

			summary.Found++
			if item.AlreadyImported {
				summary.Skipped++
				continue
			}

			impRes, err := w.postings.ImportExternal(ctx, search.UserID, extID)
			if err != nil {
				if ctx.Err() != nil {
					return summary, ctx.Err()
				}
				summary.Failed++
				partialErrors = append(partialErrors, fmt.Errorf("%s: %w", extID, err))
				continue
			}
			if impRes.Created {
				summary.Imported++
			} else {
				summary.Skipped++
			}
		}

		if len(res.Items) == 0 || res.PageSize <= 0 || res.Page*res.PageSize >= res.TotalCount {
			break
		}
	}

	completedAt := w.now()
	nextSync := nextSyncTime(completedAt, search.SyncIntervalMinutes)
	lastErr := ""
	if len(partialErrors) > 0 {
		summary.Err = errors.Join(partialErrors...)
		if summary.Failed > 0 {
			lastErr = fmt.Sprintf("%d posting(s) failed to import: %v", summary.Failed, partialErrors[0])
		} else {
			lastErr = partialErrors[0].Error()
		}
	}

	updated, recErr := w.store.RecordSyncResult(ctx, search.UserID, search.ID, savedsearch.SyncResultRecord{
		LastSyncedAt: &completedAt,
		NextSyncAt:   nextSync,
		LastError:    lastErr,
	})
	if recErr != nil {
		if errors.Is(recErr, savedsearch.ErrNotFound) {
			return summary, nil
		}
		return summary, recErr
	}
	summary.Search = updated
	summary.Recorded = true

	return summary, summary.Err
}

func nextSyncTime(from time.Time, intervalMinutes int) time.Time {
	if intervalMinutes <= 0 {
		intervalMinutes = savedsearch.DefaultSyncIntervalMinutes
	}
	return from.UTC().Add(time.Duration(intervalMinutes) * time.Minute)
}
