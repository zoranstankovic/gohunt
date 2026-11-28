package arbeitsagentur

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"github.com/zoranstankovic/gohunt/internal/jobsource"
)

const (
	// SourceName identifies Agentur für Arbeit as a Job Source.
	SourceName = "arbeitsagentur"

	// DefaultBaseURL is the base URL for the Agentur für Arbeit Jobsuche REST API.
	DefaultBaseURL = "https://rest.arbeitsagentur.de/jobboerse/jobsuche-service"

	// DefaultAPIKey is the public client key required by the Agentur für Arbeit Jobsuche API.
	DefaultAPIKey = "jobboerse-jobsuche"

	defaultHTTPTimeout = 10 * time.Second
	defaultRateLimit   = rate.Limit(2)
	defaultRateBurst   = 2
	defaultPage        = 1
	defaultPageSize    = 25
	maxResponseBytes   = 5 << 20 // 5 MiB
	canonicalDetailURL = "https://www.arbeitsagentur.de/jobsuche/jobdetail/"
)

// Option configures a Client.
type Option func(*Client)

// WithBaseURL overrides the API base URL (useful for testing with httptest.NewServer).
func WithBaseURL(baseURL string) Option {
	return func(c *Client) {
		if trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/"); trimmed != "" {
			c.baseURL = trimmed
		}
	}
}

// WithHTTPClient overrides the underlying HTTP client.
func WithHTTPClient(httpClient *http.Client) Option {
	return func(c *Client) {
		if httpClient != nil {
			c.httpClient = httpClient
		}
	}
}

// WithRateLimit configures the client's built-in token bucket rate limiter.
// Positive rates require burst >= 1 (values < 1 are clamped to 1).
func WithRateLimit(limit rate.Limit, burst int) Option {
	return func(c *Client) {
		if limit <= 0 {
			return
		}
		if limit != rate.Inf && burst < 1 {
			burst = 1
		}
		c.limiter = rate.NewLimiter(limit, burst)
	}
}

// Client is a JobSource adapter for the Agentur für Arbeit Jobsuche API.
type Client struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
	limiter    *rate.Limiter
}

// NewClient constructs a Client with safe production defaults and applies any overrides.
func NewClient(opts ...Option) *Client {
	c := &Client{
		baseURL: DefaultBaseURL,
		apiKey:  DefaultAPIKey,
		httpClient: &http.Client{
			Timeout: defaultHTTPTimeout,
		},
		limiter: rate.NewLimiter(defaultRateLimit, defaultRateBurst),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// Name returns the canonical Job Source identifier.
func (c *Client) Name() string {
	return SourceName
}

// Search queries GET /pc/v6/jobs and normalizes results into ExternalPostingSummary entries.
func (c *Client) Search(ctx context.Context, params jobsource.SearchParams) (jobsource.SearchResult, error) {
	page := params.Page
	if page <= 0 {
		page = defaultPage
	}
	size := params.PageSize
	if size <= 0 {
		size = defaultPageSize
	}

	q := url.Values{}
	if v := strings.TrimSpace(params.Query); v != "" {
		q.Set("was", v)
	}
	if v := strings.TrimSpace(params.Location); v != "" {
		q.Set("wo", v)
	}
	if params.RadiusKm > 0 {
		q.Set("umkreis", strconv.Itoa(params.RadiusKm))
	}
	if params.IncludeTempAgency != nil {
		q.Set("zeitarbeit", strconv.FormatBool(*params.IncludeTempAgency))
	}
	if params.PublishedDaysAgo != nil && *params.PublishedDaysAgo >= 0 {
		q.Set("veroeffentlichtseit", strconv.Itoa(*params.PublishedDaysAgo))
	}
	q.Set("page", strconv.Itoa(page))
	q.Set("size", strconv.Itoa(size))

	endpoint := c.baseURL + "/pc/v6/jobs?" + q.Encode()
	body, err := c.doGet(ctx, endpoint)
	if err != nil {
		return jobsource.SearchResult{}, err
	}

	var payload searchResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return jobsource.SearchResult{}, fmt.Errorf("%w: decode search response: %v", jobsource.ErrInvalidResponse, err)
	}

	postings := make([]jobsource.ExternalPostingSummary, 0, len(payload.Ergebnisliste))
	for _, item := range payload.Ergebnisliste {
		postings = append(postings, toSummary(item, ""))
	}

	resPage := payload.Page
	if resPage <= 0 {
		resPage = page
	}
	resSize := payload.Size
	if resSize <= 0 {
		resSize = size
	}

	return jobsource.SearchResult{
		Postings:   postings,
		TotalCount: payload.MaxErgebnisse,
		Page:       resPage,
		PageSize:   resSize,
	}, nil
}

// GetDetails fetches full details for a Job Posting by its external reference number (referenznummer).
func (c *Client) GetDetails(ctx context.Context, externalID string) (jobsource.ExternalPostingDetail, error) {
	refnr := strings.TrimSpace(externalID)
	if refnr == "" {
		return jobsource.ExternalPostingDetail{}, fmt.Errorf("%w: external ID is required", jobsource.ErrInvalidInput)
	}

	encodedRefNr := base64.StdEncoding.EncodeToString([]byte(refnr))
	endpoint := c.baseURL + "/pc/v4/jobdetails/" + encodedRefNr

	body, err := c.doGet(ctx, endpoint)
	if err != nil {
		return jobsource.ExternalPostingDetail{}, err
	}

	var payload postingDetailsResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return jobsource.ExternalPostingDetail{}, fmt.Errorf("%w: decode posting details response: %v", jobsource.ErrInvalidResponse, err)
	}

	return jobsource.ExternalPostingDetail{
		ExternalPostingSummary: toSummary(payload.apiPosting, refnr),
		Description:            strings.TrimSpace(payload.StellenangebotsBeschreibung),
	}, nil
}

func (c *Client) doGet(ctx context.Context, endpoint string) ([]byte, error) {
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// rate.Limiter.Wait returns an unwrapped error when the required wait exceeds ctx's deadline.
			if _, hasDeadline := ctx.Deadline(); hasDeadline {
				return nil, fmt.Errorf("%w: %v", context.DeadlineExceeded, err)
			}
			return nil, err
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("X-API-Key", c.apiKey)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("read response body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, mapStatusError(resp.StatusCode, body)
	}

	return body, nil
}

func mapStatusError(statusCode int, body []byte) error {
	snippet := strings.TrimSpace(string(body))
	if len(snippet) > 200 {
		snippet = snippet[:200] + "..."
	}

	var sentinel error
	switch {
	case statusCode == http.StatusNotFound || statusCode == http.StatusGone:
		sentinel = jobsource.ErrNotFound
	case statusCode == http.StatusTooManyRequests:
		sentinel = jobsource.ErrRateLimited
	case statusCode >= 500 && statusCode <= 599:
		sentinel = jobsource.ErrUpstream
	}

	if sentinel != nil {
		if snippet != "" {
			return fmt.Errorf("%w: status %d: %s", sentinel, statusCode, snippet)
		}
		return fmt.Errorf("%w: status %d", sentinel, statusCode)
	}

	if snippet != "" {
		return fmt.Errorf("arbeitsagentur: unexpected HTTP status %d: %s", statusCode, snippet)
	}
	return fmt.Errorf("arbeitsagentur: unexpected HTTP status %d", statusCode)
}

type searchResponse struct {
	Ergebnisliste []apiPosting `json:"ergebnisliste"`
	MaxErgebnisse int          `json:"maxErgebnisse"`
	Page          int          `json:"page"`
	Size          int          `json:"size"`
}

type postingDetailsResponse struct {
	apiPosting
	StellenangebotsBeschreibung string `json:"stellenangebotsBeschreibung"`
}

type apiPosting struct {
	Referenznummer              string               `json:"referenznummer"`
	StellenangebotsTitel        string               `json:"stellenangebotsTitel"`
	Hauptberuf                  string               `json:"hauptberuf"`
	Firma                       string               `json:"firma"`
	ArbeitgeberKundennummerHash string               `json:"arbeitgeberKundennummerHash"`
	Stellenlokationen           []apiPostingLocation `json:"stellenlokationen"`
	Veroeffentlichungszeitraum  dateRange            `json:"veroeffentlichungszeitraum"`
	DatumErsteVeroeffentlichung string               `json:"datumErsteVeroeffentlichung"`
	ExterneURL                  string               `json:"externeURL"`
}

type apiPostingLocation struct {
	Adresse *apiAddress `json:"adresse"`
}

type apiAddress struct {
	PLZ    string `json:"plz"`
	Ort    string `json:"ort"`
	Region string `json:"region"`
	Land   string `json:"land"`
}

type dateRange struct {
	Von string `json:"von"`
}

func toSummary(p apiPosting, fallbackRefNr string) jobsource.ExternalPostingSummary {
	refnr := firstNonEmpty(p.Referenznummer, fallbackRefNr)
	publishedRaw := firstNonEmpty(p.Veroeffentlichungszeitraum.Von, p.DatumErsteVeroeffentlichung)

	return jobsource.ExternalPostingSummary{
		ExternalID:           refnr,
		Source:               SourceName,
		Title:                firstNonEmpty(p.StellenangebotsTitel, p.Hauptberuf),
		CompanyName:          strings.TrimSpace(p.Firma),
		ExternalEmployerHash: strings.TrimSpace(p.ArbeitgeberKundennummerHash),
		Location:             formatFirstLocation(p.Stellenlokationen),
		ExternalURL:          resolveExternalURL(refnr, p.ExterneURL),
		PublishedAt:          parseDate(publishedRaw),
	}
}

func formatFirstLocation(locations []apiPostingLocation) string {
	for _, loc := range locations {
		if loc.Adresse == nil {
			continue
		}
		if formatted := formatAddress(*loc.Adresse); formatted != "" {
			return formatted
		}
	}
	return ""
}

func formatAddress(addr apiAddress) string {
	plz := strings.TrimSpace(addr.PLZ)
	ort := strings.TrimSpace(addr.Ort)
	region := strings.TrimSpace(addr.Region)
	land := strings.TrimSpace(addr.Land)

	switch {
	case plz != "" && ort != "":
		return plz + " " + ort
	case ort != "":
		return ort
	case region != "":
		return region
	default:
		return land
	}
}

func resolveExternalURL(refnr string, candidates ...string) string {
	if u := firstNonEmpty(candidates...); u != "" {
		return u
	}
	if refnr != "" {
		return canonicalDetailURL + url.PathEscape(refnr)
	}
	return ""
}

func parseDate(raw string) *time.Time {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	parsed, err := time.Parse("2006-01-02", trimmed)
	if err != nil {
		return nil
	}
	t := parsed.UTC()
	return &t
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
