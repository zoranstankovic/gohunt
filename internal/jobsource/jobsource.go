package jobsource

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrNotFound indicates the requested external Job Posting no longer exists (e.g. HTTP 404 / expired).
	ErrNotFound = errors.New("external job posting not found")

	// ErrRateLimited indicates the external Job Source throttled the request (HTTP 429).
	ErrRateLimited = errors.New("external job source rate limited")

	// ErrUpstream indicates a transient or unexpected upstream error (e.g. HTTP 5xx).
	ErrUpstream = errors.New("external job source upstream error")

	// ErrInvalidResponse indicates the external Job Source returned malformed or unreadable data.
	ErrInvalidResponse = errors.New("external job source invalid response")

	// ErrInvalidInput indicates invalid arguments were passed to the Job Source client.
	ErrInvalidInput = errors.New("invalid job source input")
)

// JobSource defines the abstraction seam for external Job Sources.
type JobSource interface {
	Name() string
	Search(ctx context.Context, params SearchParams) (SearchResult, error)
	GetDetails(ctx context.Context, externalID string) (ExternalPostingDetail, error)
}

// SearchParams specifies normalized search criteria for querying an external Job Source.
type SearchParams struct {
	Query             string
	Location          string
	RadiusKm          int
	IncludeTempAgency *bool
	PublishedDaysAgo  int
	Page              int
	PageSize          int
}

// SearchResult holds a single page of normalized Job Posting summaries and pagination metadata.
type SearchResult struct {
	Postings   []ExternalPostingSummary
	TotalCount int
	Page       int
	PageSize   int
}

// ExternalPostingSummary is a normalized summary of a Job Posting returned by search.
type ExternalPostingSummary struct {
	ExternalID           string
	Source               string
	Title                string
	CompanyName          string
	ExternalEmployerHash string
	Location             string
	ExternalURL          string
	PublishedAt          *time.Time
}

// ExternalPostingDetail is a normalized detailed view of a Job Posting including its full description.
type ExternalPostingDetail struct {
	ExternalID           string
	Source               string
	Title                string
	CompanyName          string
	ExternalEmployerHash string
	Location             string
	Description          string
	ExternalURL          string
	PublishedAt          *time.Time
}
