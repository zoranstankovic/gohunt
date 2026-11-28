package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"github.com/zoranstankovic/gohunt/internal/auth"
)

const (
	// SessionCookieName is the HTTP cookie storing the opaque session token.
	SessionCookieName = "gohunt_session"
	csrfContextKey    = "csrf"
)

func csrfMiddleware(secureCookies bool) echo.MiddlewareFunc {
	return middleware.CSRFWithConfig(middleware.CSRFConfig{
		Skipper: func(c *echo.Context) bool {
			p := c.Request().URL.Path
			return p == "/healthz" || strings.HasPrefix(p, "/static/")
		},
		TokenLookup:    "form:_csrf,header:X-CSRF-Token",
		ContextKey:     csrfContextKey,
		CookieName:     "csrf",
		CookiePath:     "/",
		CookieHTTPOnly: true,
		CookieSameSite: http.SameSiteLaxMode,
		CookieSecure:   secureCookies,
	})
}

func requireAuth(authSvc AuthService, secureCookies bool) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if authSvc == nil {
				return redirect(c, "/login")
			}

			cookie, err := c.Cookie(SessionCookieName)
			if err != nil || cookie.Value == "" {
				return redirect(c, "/login")
			}

			user, err := authSvc.ValidateSession(c.Request().Context(), cookie.Value)
			if err != nil {
				if errors.Is(err, auth.ErrSessionNotFound) {
					clearSessionCookie(c, secureCookies)
					return redirect(c, "/login")
				}
				return err
			}

			ctx := auth.WithUser(c.Request().Context(), user)
			c.SetRequest(c.Request().WithContext(ctx))
			return next(c)
		}
	}
}

func redirect(c *echo.Context, target string) error {
	if isHTMXRequest(c) {
		c.Response().Header().Set("HX-Redirect", target)
		return c.NoContent(http.StatusOK)
	}
	return c.Redirect(http.StatusSeeOther, target)
}

func isHTMXRequest(c *echo.Context) bool {
	return strings.EqualFold(c.Request().Header.Get("HX-Request"), "true")
}

func csrfTokenFromContext(c *echo.Context) string {
	token, _ := c.Get(csrfContextKey).(string)
	return token
}
