package server

import (
	"net/http"

	"github.com/labstack/echo/v5"

	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/dashboard"
	"github.com/zoranstankovic/gohunt/internal/web/views"
)

type dashboardHandlers struct {
	dashboard DashboardService
}

func (h *dashboardHandlers) show(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())

	var overview dashboard.Overview
	if h.dashboard != nil {
		var err error
		overview, err = h.dashboard.GetOverview(c.Request().Context(), user.ID)
		if err != nil {
			return err
		}
	}

	return render(c, http.StatusOK, views.DashboardPage(user, overview, csrfTokenFromContext(c)))
}
