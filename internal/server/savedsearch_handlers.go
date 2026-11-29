package server

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/a-h/templ"
	"github.com/labstack/echo/v5"

	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/savedsearch"
	workersync "github.com/zoranstankovic/gohunt/internal/sync"
	"github.com/zoranstankovic/gohunt/internal/web/views"
)

type savedSearchHandlers struct {
	searches SavedSearchService
	syncer   SavedSearchSyncer
}

func (h *savedSearchHandlers) list(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	searches, err := h.searches.List(c.Request().Context(), user.ID)
	if err != nil {
		return err
	}

	return render(c, http.StatusOK, views.SavedSearchesPage(user, searches, csrfTokenFromContext(c)))
}

func (h *savedSearchHandlers) showNew(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	return render(c, http.StatusOK, views.SavedSearchNewPage(user, views.SavedSearchFormData{
		SyncIntervalMinutes: savedsearch.DefaultSyncIntervalMinutes,
		Enabled:             true,
		Action:              "/saved-searches",
		SubmitLabel:         "Create Saved Search",
		CancelHref:          "/saved-searches",
		CSRFToken:           csrfTokenFromContext(c),
	}))
}

func (h *savedSearchHandlers) create(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	input, formData, parseErr := savedSearchInputFromRequest(c)
	formData.Action = "/saved-searches"
	formData.SubmitLabel = "Create Saved Search"
	formData.CancelHref = "/saved-searches"
	formData.CSRFToken = csrfTokenFromContext(c)

	if parseErr != nil {
		return renderSavedSearchFormError(c, user, parseErr, formData, views.SavedSearchNewPage)
	}

	if _, err := h.searches.Create(c.Request().Context(), user.ID, input); err != nil {
		return renderSavedSearchFormError(c, user, err, formData, views.SavedSearchNewPage)
	}

	return redirect(c, "/saved-searches")
}

func (h *savedSearchHandlers) showEdit(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	s, err := h.searches.Get(c.Request().Context(), user.ID, c.Param("id"))
	if err != nil {
		if errors.Is(err, savedsearch.ErrNotFound) {
			return renderSavedSearchNotFound(c, user)
		}
		return err
	}

	radiusStr := ""
	if s.RadiusKm > 0 {
		radiusStr = strconv.Itoa(s.RadiusKm)
	}

	return render(c, http.StatusOK, views.SavedSearchEditPage(user, views.SavedSearchFormData{
		Name:                s.Name,
		QueryWas:            s.QueryWas,
		QueryWo:             s.QueryWo,
		RadiusKm:            radiusStr,
		ExcludeTemp:         !s.IncludeTempAgency,
		SyncIntervalMinutes: s.SyncIntervalMinutes,
		Enabled:             s.Enabled,
		Action:              "/saved-searches/" + s.ID,
		SubmitLabel:         "Save changes",
		CancelHref:          "/saved-searches",
		CSRFToken:           csrfTokenFromContext(c),
	}))
}

func (h *savedSearchHandlers) update(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	id := c.Param("id")
	input, formData, parseErr := savedSearchInputFromRequest(c)
	formData.Action = "/saved-searches/" + id
	formData.SubmitLabel = "Save changes"
	formData.CancelHref = "/saved-searches"
	formData.CSRFToken = csrfTokenFromContext(c)

	if parseErr != nil {
		return renderSavedSearchFormError(c, user, parseErr, formData, views.SavedSearchEditPage)
	}

	if _, err := h.searches.Update(c.Request().Context(), user.ID, id, input); err != nil {
		if errors.Is(err, savedsearch.ErrNotFound) {
			return renderSavedSearchNotFound(c, user)
		}
		return renderSavedSearchFormError(c, user, err, formData, views.SavedSearchEditPage)
	}

	return redirect(c, "/saved-searches")
}

func (h *savedSearchHandlers) toggle(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	id := c.Param("id")

	updated, err := h.searches.ToggleEnabled(c.Request().Context(), user.ID, id)
	if err != nil {
		if errors.Is(err, savedsearch.ErrNotFound) {
			return renderSavedSearchNotFound(c, user)
		}
		return err
	}

	if isHTMXRequest(c) {
		msg := "Automatic syncing paused."
		if updated.Enabled {
			msg = "Automatic syncing enabled."
		}
		return render(c, http.StatusOK, views.SavedSearchCard(views.SavedSearchCardData{
			Search:        updated,
			CSRFToken:     csrfTokenFromContext(c),
			StatusMessage: msg,
		}))
	}
	return redirect(c, "/saved-searches")
}

func (h *savedSearchHandlers) syncNow(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	id := c.Param("id")

	if h.syncer == nil {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "sync worker is not configured")
	}

	summary, err := h.syncer.SyncNow(c.Request().Context(), user.ID, id)
	if err != nil {
		if errors.Is(err, savedsearch.ErrNotFound) {
			return renderSavedSearchNotFound(c, user)
		}
		if errors.Is(err, workersync.ErrSyncInProgress) {
			if isHTMXRequest(c) {
				current, getErr := h.searches.Get(c.Request().Context(), user.ID, id)
				if getErr != nil {
					if errors.Is(getErr, savedsearch.ErrNotFound) {
						return renderSavedSearchNotFound(c, user)
					}
					return getErr
				}
				return render(c, http.StatusConflict, views.SavedSearchCard(views.SavedSearchCardData{
					Search:        current,
					CSRFToken:     csrfTokenFromContext(c),
					WarningNotice: "A sync is already running for this Saved Search. Please wait for it to finish.",
				}))
			}
			return redirect(c, "/saved-searches")
		}

		// Sync ran and persisted LastError on summary.Search; render updated card for HTMX.
		if summary.Recorded {
			if isHTMXRequest(c) {
				var statusMsg string
				if summary.Imported > 0 {
					statusMsg = fmt.Sprintf("Imported %d new Job Posting(s) before encountering errors.", summary.Imported)
				}
				return render(c, http.StatusOK, views.SavedSearchCard(views.SavedSearchCardData{
					Search:        summary.Search,
					CSRFToken:     csrfTokenFromContext(c),
					StatusMessage: statusMsg,
				}))
			}
			return redirect(c, "/saved-searches")
		}
		return err
	}

	if isHTMXRequest(c) {
		var msg string
		switch {
		case summary.Imported > 0 && summary.Skipped > 0:
			msg = fmt.Sprintf("Imported %d new Job Posting(s) (%d already in workspace).", summary.Imported, summary.Skipped)
		case summary.Imported > 0:
			msg = fmt.Sprintf("Imported %d new Job Posting(s).", summary.Imported)
		case summary.Skipped > 0:
			msg = fmt.Sprintf("Up to date — %d matching Job Posting(s) already in workspace.", summary.Skipped)
		default:
			msg = "Sync complete — no matching Job Postings found."
		}
		return render(c, http.StatusOK, views.SavedSearchCard(views.SavedSearchCardData{
			Search:        summary.Search,
			CSRFToken:     csrfTokenFromContext(c),
			StatusMessage: msg,
		}))
	}
	return redirect(c, "/saved-searches")
}

func (h *savedSearchHandlers) delete(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	id := c.Param("id")

	if err := h.searches.Delete(c.Request().Context(), user.ID, id); err != nil {
		if errors.Is(err, savedsearch.ErrNotFound) {
			return renderSavedSearchNotFound(c, user)
		}
		return err
	}

	if isHTMXRequest(c) && c.Request().Header.Get("HX-Target") == "saved-searches-list" {
		remaining, err := h.searches.List(c.Request().Context(), user.ID)
		if err != nil {
			return err
		}
		return render(c, http.StatusOK, views.SavedSearchesList(remaining, csrfTokenFromContext(c)))
	}
	return redirect(c, "/saved-searches")
}

func renderSavedSearchNotFound(c *echo.Context, user auth.User) error {
	return render(c, http.StatusNotFound, views.SavedSearchNotFoundPage(
		user,
		csrfTokenFromContext(c),
		"The requested Saved Search could not be found.",
	))
}

func renderSavedSearchFormError(
	c *echo.Context,
	user auth.User,
	err error,
	formData views.SavedSearchFormData,
	fullPage func(auth.User, views.SavedSearchFormData) templ.Component,
) error {
	status, msg, field := mapSavedSearchError(err)
	if status == http.StatusInternalServerError {
		return err
	}
	formData.Error = msg
	formData.InvalidField = field
	if isHTMXRequest(c) && c.Request().Header.Get("HX-Target") == "saved-search-form" {
		return render(c, status, views.SavedSearchForm(formData))
	}
	return render(c, status, fullPage(user, formData))
}

func savedSearchInputFromRequest(c *echo.Context) (savedsearch.Input, views.SavedSearchFormData, error) {
	name := c.FormValue("name")
	queryWas := c.FormValue("query_was")
	queryWo := c.FormValue("query_wo")
	radiusRaw := strings.TrimSpace(c.FormValue("radius_km"))
	excludeTemp := parseCheckbox(c.FormValue("exclude_temp"))
	intervalRaw := strings.TrimSpace(c.FormValue("sync_interval_minutes"))
	enabled := parseCheckbox(c.FormValue("enabled"))

	formData := views.SavedSearchFormData{
		Name:                name,
		QueryWas:            queryWas,
		QueryWo:             queryWo,
		RadiusKm:            radiusRaw,
		ExcludeTemp:         excludeTemp,
		SyncIntervalMinutes: savedsearch.DefaultSyncIntervalMinutes,
		Enabled:             enabled,
	}

	radiusKm := 0
	if radiusRaw != "" {
		parsedRadius, err := strconv.Atoi(radiusRaw)
		if err != nil || parsedRadius < 0 {
			return savedsearch.Input{}, formData, savedsearch.ErrInvalidRadius
		}
		radiusKm = parsedRadius
	}

	interval := savedsearch.DefaultSyncIntervalMinutes
	if intervalRaw != "" {
		parsedInterval, err := strconv.Atoi(intervalRaw)
		if err != nil {
			return savedsearch.Input{}, formData, savedsearch.ErrInvalidInterval
		}
		interval = parsedInterval
		formData.SyncIntervalMinutes = parsedInterval
	}

	input := savedsearch.Input{
		Name:                name,
		QueryWas:            queryWas,
		QueryWo:             queryWo,
		RadiusKm:            radiusKm,
		IncludeTempAgency:   !excludeTemp,
		SyncIntervalMinutes: interval,
		Enabled:             enabled,
	}
	return input, formData, nil
}

func mapSavedSearchError(err error) (status int, msg string, field string) {
	switch {
	case errors.Is(err, savedsearch.ErrInvalidName):
		return http.StatusUnprocessableEntity, "Please enter a name for this Saved Search.", "name"
	case errors.Is(err, savedsearch.ErrInvalidCriteria):
		return http.StatusUnprocessableEntity, "Please enter keywords, a location, or both.", "criteria"
	case errors.Is(err, savedsearch.ErrInvalidRadius):
		return http.StatusUnprocessableEntity, "Radius must be a valid non-negative distance in km.", "radius_km"
	case errors.Is(err, savedsearch.ErrInvalidInterval):
		return http.StatusUnprocessableEntity, fmt.Sprintf("Sync frequency must be between %d minutes and %d days.", savedsearch.MinSyncIntervalMinutes, savedsearch.MaxSyncIntervalMinutes/1440), "sync_interval_minutes"
	case errors.Is(err, savedsearch.ErrInvalidSource):
		return http.StatusUnprocessableEntity, "Selected Job Source is not supported.", ""
	default:
		return http.StatusInternalServerError, "", ""
	}
}
