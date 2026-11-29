package server

import (
	"context"
	"io/fs"
	"net/http"

	"github.com/a-h/templ"
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"github.com/zoranstankovic/gohunt/internal/application"
	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/dashboard"
	"github.com/zoranstankovic/gohunt/internal/jobposting"
	"github.com/zoranstankovic/gohunt/internal/jobsource"
	"github.com/zoranstankovic/gohunt/internal/savedsearch"
	workersync "github.com/zoranstankovic/gohunt/internal/sync"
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

// ApplicationService defines per-User Application pipeline and Status History operations used by HTTP handlers.
type ApplicationService interface {
	Create(ctx context.Context, userID string, input application.CreateInput) (application.Application, error)
	Get(ctx context.Context, userID, id string) (application.Detail, error)
	GetByJobPosting(ctx context.Context, userID, jobPostingID string) (application.Application, error)
	List(ctx context.Context, userID string, filter application.ListFilter) (application.ListResult, error)
	CountByStage(ctx context.Context, userID, query string) (application.StageCounts, error)
	ListByCompany(ctx context.Context, userID, companyID string) ([]application.Application, error)
	TransitionStage(ctx context.Context, userID, id string, toStage application.Stage, note string) (application.Application, application.StatusHistoryEntry, error)
	UpdateDetails(ctx context.Context, userID, id string, input application.UpdateDetailsInput) (application.Application, error)
}

// DashboardService defines per-User Dashboard overview aggregation used by the authenticated home route.
type DashboardService interface {
	GetOverview(ctx context.Context, userID string) (dashboard.Overview, error)
}

// Dependencies holds the collaborators and configuration needed to construct the HTTP server.
type Dependencies struct {
	Pinger        DBPinger
	Auth          AuthService
	Companies     CompanyService
	JobPostings   JobPostingService
	Applications  ApplicationService
	SavedSearches SavedSearchService
	Syncer        SavedSearchSyncer
	Dashboard     DashboardService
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
	dh := &dashboardHandlers{dashboard: deps.Dashboard}
	protected.GET("/", dh.show)
	protected.POST("/logout", ah.logout)

	if deps.Companies != nil {
		ch := &companyHandlers{
			companies:    deps.Companies,
			jobPostings:  deps.JobPostings,
			applications: deps.Applications,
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
			postings:     deps.JobPostings,
			companies:    deps.Companies,
			applications: deps.Applications,
		}
		protected.GET("/postings", jh.list)
		protected.GET("/postings/new", jh.showNew)
		protected.POST("/postings", jh.create)
		protected.GET("/postings/:id", jh.show)
		protected.GET("/postings/:id/preview", jh.preview)
		protected.POST("/postings/:id/triage", jh.triage)
	}

	if deps.Applications != nil {
		apph := &applicationHandlers{
			applications: deps.Applications,
			companies:    deps.Companies,
			postings:     deps.JobPostings,
		}
		protected.GET("/applications", apph.list)
		protected.GET("/applications/new", apph.showNew)
		protected.POST("/applications", apph.create)
		protected.GET("/applications/:id", apph.show)
		protected.POST("/applications/:id", apph.updateDetails)
		protected.POST("/applications/:id/stage", apph.transitionStage)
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
