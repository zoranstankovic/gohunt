package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/labstack/echo/v5"

	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/jobposting"
	"github.com/zoranstankovic/gohunt/internal/jobsource"
	"github.com/zoranstankovic/gohunt/internal/web/views"
)

type searchHandlers struct {
	postings JobPostingService
}

func (h *searchHandlers) show(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	query := strings.TrimSpace(c.QueryParam("q"))
	location := strings.TrimSpace(c.QueryParam("location"))
	radiusRaw := strings.TrimSpace(c.QueryParam("radius"))
	publishedRaw := strings.TrimSpace(c.QueryParam("published_days"))
	excludeTemp := parseCheckbox(c.QueryParam("exclude_temp"))
	page := parsePositiveInt(c.QueryParam("page"), 1)
	submitted := c.QueryParam("submitted") == "1" || query != "" || location != "" || page > 1

	vm := views.SearchViewModel{
		Query:         query,
		Location:      location,
		Radius:        radiusRaw,
		PublishedDays: publishedRaw,
		ExcludeTemp:   excludeTemp,
		Submitted:     submitted,
		Page:          page,
		CSRFToken:     csrfTokenFromContext(c),
	}

	if submitted {
		params := jobsource.SearchParams{
			Query:    query,
			Location: location,
			RadiusKm: parsePositiveInt(radiusRaw, 0),
			Page:     page,
		}
		if excludeTemp {
			includeTemp := false
			params.IncludeTempAgency = &includeTemp
		}
		if publishedRaw != "" {
			if days, err := strconv.Atoi(publishedRaw); err == nil && days >= 0 {
				params.PublishedDaysAgo = &days
			}
		}

		res, err := h.postings.SearchExternal(c.Request().Context(), user.ID, params)
		if err != nil {
			vm.Error = mapJobSourceError(err)
		} else {
			vm.Result = res
		}
	}

	if isHTMXRequest(c) && c.Request().Header.Get("HX-Target") == "search-results" {
		return render(c, http.StatusOK, views.SearchResults(vm))
	}
	return render(c, http.StatusOK, views.SearchPage(user, vm))
}

func (h *searchHandlers) importPosting(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	externalID := strings.TrimSpace(c.FormValue("external_id"))

	res, err := h.postings.ImportExternal(c.Request().Context(), user.ID, externalID)
	if err != nil {
		msg := mapJobSourceError(err)
		if isHTMXRequest(c) {
			return render(c, http.StatusUnprocessableEntity, views.ImportActionButton(
				externalID,
				csrfTokenFromContext(c),
				msg,
			))
		}
		return render(c, http.StatusUnprocessableEntity, views.SearchPage(user, views.SearchViewModel{
			Error:     msg,
			CSRFToken: csrfTokenFromContext(c),
		}))
	}

	if isHTMXRequest(c) {
		return render(c, http.StatusOK, views.ImportActionImported(res.Posting.ID))
	}
	return redirect(c, "/postings/"+res.Posting.ID)
}

func mapJobSourceError(err error) string {
	switch {
	case errors.Is(err, jobposting.ErrInvalidExternalID):
		return "Missing external Job Posting ID."
	case errors.Is(err, jobposting.ErrSourceUnavailable):
		return "Live Search is currently unavailable."
	case errors.Is(err, jobsource.ErrNotFound):
		return "This Job Posting is no longer available on Agentur für Arbeit."
	case errors.Is(err, jobsource.ErrRateLimited):
		return "Agentur für Arbeit rate-limited the request. Please wait a moment and try again."
	case errors.Is(err, jobsource.ErrUpstream), errors.Is(err, jobsource.ErrInvalidResponse):
		return "Agentur für Arbeit is temporarily unavailable. Please try again shortly."
	default:
		return "Could not complete request against Agentur für Arbeit. Please try again."
	}
}

func parsePositiveInt(raw string, fallback int) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func parseCheckbox(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "on", "yes":
		return true
	default:
		return false
	}
}
