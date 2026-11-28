package server

import (
	"context"
	"io/fs"
	"net/http"

	"github.com/a-h/templ"
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"github.com/zoranstankovic/gohunt/internal/web/views"
)

// DBPinger checks database connectivity for health probes.
type DBPinger interface {
	Ping(ctx context.Context) error
}

// New constructs the Echo v5 HTTP router with middleware and routes registered.
func New(pinger DBPinger, staticFS fs.FS) *echo.Echo {
	e := echo.New()
	e.Use(middleware.RequestLogger())
	e.Use(middleware.Recover())

	if staticFS != nil {
		e.StaticFS("/static", staticFS)
	}

	e.GET("/healthz", func(c *echo.Context) error {
		if pinger == nil || pinger.Ping(c.Request().Context()) != nil {
			return c.JSON(http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
		}
		return c.JSON(http.StatusOK, map[string]string{"status": "ok"})
	})

	e.GET("/", func(c *echo.Context) error {
		return render(c, http.StatusOK, views.Home())
	})

	return e
}

func render(c *echo.Context, status int, component templ.Component) error {
	c.Response().Header().Set(echo.HeaderContentType, echo.MIMETextHTMLCharsetUTF8)
	c.Response().WriteHeader(status)
	return component.Render(c.Request().Context(), c.Response())
}
