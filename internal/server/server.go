package server

import (
	"context"
	"io/fs"
	"net/http"

	"github.com/a-h/templ"
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"github.com/zoranstankovic/gohunt/internal/auth"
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

// Dependencies holds the collaborators and configuration needed to construct the HTTP server.
type Dependencies struct {
	Pinger        DBPinger
	Auth          AuthService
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

	return e
}

func render(c *echo.Context, status int, component templ.Component) error {
	c.Response().Header().Set(echo.HeaderContentType, echo.MIMETextHTMLCharsetUTF8)
	c.Response().WriteHeader(status)
	return component.Render(c.Request().Context(), c.Response())
}
