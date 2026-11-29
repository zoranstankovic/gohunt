package server

import (
	"context"
	"io/fs"
	"net/http"

	"github.com/a-h/templ"
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/jobposting"
	"github.com/zoranstankovic/gohunt/internal/jobsource"
	"github.com/zoranstankovic/gohunt/internal/savedsearch"
	workersync "github.com/zoranstankovic/gohunt/internal/sync"
	"github.com/zoranstankovic/gohunt/internal/web/views"
)

// DBPinger checks database connectivity for health probes.
type DBPinger interface {
	Ping(ctx context.Context) error
}

// AuthService defines authentication and session operations used by HTTP handlers and middleware.
type AuthService interface {
	Register(ctx context.Context, email, password string) (auth.User, auth.Session, error)
	Login(ctx context.Context, email, password string) (auth.User, auth.Session, error)
	Logout(ctx context.Context, rawToken string) error
	ValidateSession(ctx context.Context, rawToken string) (auth.User, error)
}

// CompanyService defines per-User Company CRUD operations used by HTTP handlers.
type CompanyService interface {
	Create(ctx context.Context, userID string, input company.Input) (company.Company, error)
	Get(ctx context.Context, userID, id string) (company.Company, error)
	List(ctx context.Context, userID, query string) ([]company.Company, error)
	Update(ctx context.Context, userID, id string, input company.Input) (company.Company, error)
	Delete(ctx context.Context, userID, id string) error
}

// JobPostingService defines per-User Job Posting search, import, manual entry, Inbox triage, and query operations.
type JobPostingService interface {
	SearchExternal(ctx context.Context, userID string, params jobsource.SearchParams) (jobposting.ExternalSearchResult, error)
	ImportExternal(ctx context.Context, userID, externalID string) (jobposting.ImportResult, error)
	CreateManual(ctx context.Context, userID string, input jobposting.ManualInput) (jobposting.JobPosting, error)
	Get(ctx context.Context, userID, id string) (jobposting.JobPosting, error)
	ListByUser(ctx context.Context, userID string) ([]jobposting.JobPosting, error)
	ListByCompany(ctx context.Context, userID, companyID string) ([]jobposting.JobPosting, error)
	ListInbox(ctx context.Context, userID string, filter jobposting.ListFilter) (jobposting.InboxPage, error)
	CountByTriageStatus(ctx context.Context, userID, companyID, query string) (jobposting.TriageCounts, error)
	UpdateTriageStatus(ctx context.Context, userID, id string, status jobposting.TriageStatus) (jobposting.JobPosting, error)
}

// SavedSearchService defines per-User Saved Search CRUD operations used by HTTP handlers.
type SavedSearchService interface {
	Create(ctx context.Context, userID string, input savedsearch.Input) (savedsearch.SavedSearch, error)
	Get(ctx context.Context, userID, id string) (savedsearch.SavedSearch, error)
	List(ctx context.Context, userID string) ([]savedsearch.SavedSearch, error)
	Update(ctx context.Context, userID, id string, input savedsearch.Input) (savedsearch.SavedSearch, error)
	ToggleEnabled(ctx context.Context, userID, id string) (savedsearch.SavedSearch, error)
	Delete(ctx context.Context, userID, id string) error
}

// SavedSearchSyncer defines on-demand syncing triggered from HTTP handlers.
type SavedSearchSyncer interface {
	SyncNow(ctx context.Context, userID, searchID string) (workersync.Summary, error)
}

// Dependencies holds the collaborators and configuration needed to construct the HTTP server.
type Dependencies struct {
	Pinger        DBPinger
	Auth          AuthService
	Companies     CompanyService
	JobPostings   JobPostingService
	SavedSearches SavedSearchService
	Syncer        SavedSearchSyncer
	StaticFS      fs.FS
	SecureCookies bool
}

// New constructs the Echo v5 HTTP router with middleware and routes registered.
func New(deps Dependencies) *echo.Echo {
	e := echo.New()
	e.Use(middleware.RequestLogger())
	e.Use(middleware.Recover())
	e.Use(csrfMiddleware(deps.SecureCookies))

	if deps.StaticFS != nil {
		e.StaticFS("/static", deps.StaticFS)
	}

	e.GET("/healthz", func(c *echo.Context) error {
		if deps.Pinger == nil || deps.Pinger.Ping(c.Request().Context()) != nil {
			return c.JSON(http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
		}
		return c.JSON(http.StatusOK, map[string]string{"status": "ok"})
	})

	ah := &authHandlers{
		auth:          deps.Auth,
		secureCookies: deps.SecureCookies,
	}
	e.GET("/register", ah.showRegister)
	e.POST("/register", ah.register)
	e.GET("/login", ah.showLogin)
	e.POST("/login", ah.login)

	protected := e.Group("", requireAuth(deps.Auth, deps.SecureCookies))
	protected.GET("/", func(c *echo.Context) error {
		user, _ := auth.UserFromContext(c.Request().Context())
		return render(c, http.StatusOK, views.Home(user, csrfTokenFromContext(c)))
	})
	protected.POST("/logout", ah.logout)

	if deps.Companies != nil {
		ch := &companyHandlers{
			companies:   deps.Companies,
			jobPostings: deps.JobPostings,
		}
		protected.GET("/companies", ch.list)
		protected.GET("/companies/new", ch.showNew)
		protected.POST("/companies", ch.create)
		protected.GET("/companies/:id", ch.show)
		protected.GET("/companies/:id/edit", ch.showEdit)
		protected.POST("/companies/:id", ch.update)
		protected.DELETE("/companies/:id", ch.delete)
		protected.POST("/companies/:id/delete", ch.delete)
	}

	if deps.JobPostings != nil {
		sh := &searchHandlers{postings: deps.JobPostings}
		protected.GET("/search", sh.show)
		protected.POST("/search/import", sh.importPosting)

		jh := &jobPostingHandlers{
			postings:  deps.JobPostings,
			companies: deps.Companies,
		}
		protected.GET("/postings", jh.list)
		protected.GET("/postings/new", jh.showNew)
		protected.POST("/postings", jh.create)
		protected.GET("/postings/:id", jh.show)
		protected.GET("/postings/:id/preview", jh.preview)
		protected.POST("/postings/:id/triage", jh.triage)
	}

	if deps.SavedSearches != nil {
		ssh := &savedSearchHandlers{
			searches: deps.SavedSearches,
			syncer:   deps.Syncer,
		}
		protected.GET("/saved-searches", ssh.list)
		protected.GET("/saved-searches/new", ssh.showNew)
		protected.POST("/saved-searches", ssh.create)
		protected.GET("/saved-searches/:id/edit", ssh.showEdit)
		protected.POST("/saved-searches/:id", ssh.update)
		protected.POST("/saved-searches/:id/toggle", ssh.toggle)
		protected.POST("/saved-searches/:id/sync", ssh.syncNow)
		protected.DELETE("/saved-searches/:id", ssh.delete)
		protected.POST("/saved-searches/:id/delete", ssh.delete)
	}

	return e
}

func render(c *echo.Context, status int, component templ.Component) error {
	c.Response().Header().Set(echo.HeaderContentType, echo.MIMETextHTMLCharsetUTF8)
	c.Response().WriteHeader(status)
	return component.Render(c.Request().Context(), c.Response())
}
