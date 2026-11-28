package server

import (
	"errors"
	"net/http"

	"github.com/labstack/echo/v5"

	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/web/views"
)

type authHandlers struct {
	auth          AuthService
	secureCookies bool
}

func (h *authHandlers) showRegister(c *echo.Context) error {
	if h.isAuthenticated(c) {
		return c.Redirect(http.StatusSeeOther, "/")
	}
	return render(c, http.StatusOK, views.Register(views.AuthFormData{
		CSRFToken: csrfTokenFromContext(c),
	}))
}

func (h *authHandlers) register(c *echo.Context) error {
	email := c.FormValue("email")
	password := c.FormValue("password")

	_, sess, err := h.auth.Register(c.Request().Context(), email, password)
	if err != nil {
		status, msg := mapAuthError(err)
		if status == http.StatusInternalServerError {
			return err
		}
		return render(c, status, views.Register(views.AuthFormData{
			Email:     email,
			Error:     msg,
			CSRFToken: csrfTokenFromContext(c),
		}))
	}

	setSessionCookie(c, sess, h.secureCookies)
	return redirectAfterAuth(c, "/")
}

func (h *authHandlers) showLogin(c *echo.Context) error {
	if h.isAuthenticated(c) {
		return c.Redirect(http.StatusSeeOther, "/")
	}
	return render(c, http.StatusOK, views.Login(views.AuthFormData{
		CSRFToken: csrfTokenFromContext(c),
	}))
}

func (h *authHandlers) login(c *echo.Context) error {
	email := c.FormValue("email")
	password := c.FormValue("password")

	_, sess, err := h.auth.Login(c.Request().Context(), email, password)
	if err != nil {
		status, msg := mapAuthError(err)
		if status == http.StatusInternalServerError {
			return err
		}
		return render(c, status, views.Login(views.AuthFormData{
			Email:     email,
			Error:     msg,
			CSRFToken: csrfTokenFromContext(c),
		}))
	}

	setSessionCookie(c, sess, h.secureCookies)
	return redirectAfterAuth(c, "/")
}

func (h *authHandlers) logout(c *echo.Context) error {
	if cookie, err := c.Cookie(SessionCookieName); err == nil && cookie.Value != "" {
		if err := h.auth.Logout(c.Request().Context(), cookie.Value); err != nil {
			return err
		}
	}
	clearSessionCookie(c, h.secureCookies)
	return redirectToLogin(c)
}

func (h *authHandlers) isAuthenticated(c *echo.Context) bool {
	if h.auth == nil {
		return false
	}
	cookie, err := c.Cookie(SessionCookieName)
	if err != nil || cookie.Value == "" {
		return false
	}
	_, err = h.auth.ValidateSession(c.Request().Context(), cookie.Value)
	return err == nil
}

func setSessionCookie(c *echo.Context, sess auth.Session, secure bool) {
	c.SetCookie(&http.Cookie{
		Name:     SessionCookieName,
		Value:    sess.Token,
		Path:     "/",
		Expires:  sess.ExpiresAt,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	})
}

func clearSessionCookie(c *echo.Context, secure bool) {
	c.SetCookie(&http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	})
}

func redirectAfterAuth(c *echo.Context, target string) error {
	if isHTMXRequest(c) {
		c.Response().Header().Set("HX-Redirect", target)
		return c.NoContent(http.StatusOK)
	}
	return c.Redirect(http.StatusSeeOther, target)
}

func mapAuthError(err error) (int, string) {
	switch {
	case errors.Is(err, auth.ErrInvalidEmail):
		return http.StatusUnprocessableEntity, "Please enter a valid email address."
	case errors.Is(err, auth.ErrWeakPassword):
		return http.StatusUnprocessableEntity, "Password must be at least 8 characters."
	case errors.Is(err, auth.ErrEmailTaken):
		return http.StatusConflict, "An account with this email already exists."
	case errors.Is(err, auth.ErrInvalidCredentials):
		return http.StatusUnauthorized, "Invalid email or password."
	default:
		return http.StatusInternalServerError, ""
	}
}
