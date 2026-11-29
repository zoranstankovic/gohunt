package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/zoranstankovic/gohunt/internal/application"
	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/jobposting"
	"github.com/zoranstankovic/gohunt/internal/web/views"
)

type applicationHandlers struct {
	applications ApplicationService
	companies    CompanyService
	postings     JobPostingService
}

func (h *applicationHandlers) list(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())

	filter := views.ApplicationsFilter{
		Stage: parseOptionalStage(c.QueryParam("stage")),
		Query: strings.TrimSpace(c.QueryParam("q")),
	}

	res, err := h.applications.List(c.Request().Context(), user.ID, application.ListFilter{
		Stage: filter.Stage,
		Query: filter.Query,
	})
	if err != nil {
		return err
	}

	csrfToken := csrfTokenFromContext(c)
	if isHTMXRequest(c) && c.Request().Header.Get("HX-Target") == "applications-workspace" {
		return render(c, http.StatusOK, views.ApplicationsWorkspace(views.ApplicationsListViewModel{
			Result:         res,
			Filter:         filter,
			CSRFToken:      csrfToken,
			SyncFilterForm: true,
		}))
	}

	return render(c, http.StatusOK, views.ApplicationsPage(user, views.ApplicationsListViewModel{
		Result:    res,
		Filter:    filter,
		CSRFToken: csrfToken,
	}))
}

func (h *applicationHandlers) showNew(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())

	formData := views.ApplicationFormData{
		Stage:      application.StageWishlist,
		CancelHref: "/applications",
		CSRFToken:  csrfTokenFromContext(c),
	}

	if jpID := strings.TrimSpace(c.QueryParam("job_posting_id")); jpID != "" {
		if h.postings == nil {
			return renderApplicationNotFound(c, user, "The requested Job Posting could not be found.")
		}
		jp, err := h.postings.Get(c.Request().Context(), user.ID, jpID)
		if err != nil {
			if errors.Is(err, jobposting.ErrNotFound) {
				return renderApplicationNotFound(c, user, "The requested Job Posting could not be found.")
			}
			return err
		}

		// If this Job Posting already has an Application for this User, open it directly.
		if existing, err := h.applications.GetByJobPosting(c.Request().Context(), user.ID, jp.ID); err == nil {
			return redirect(c, "/applications/"+existing.ID)
		} else if !errors.Is(err, application.ErrNotFound) {
			return err
		}

		formData.LinkedPosting = &jp
		formData.RoleTitle = jp.Title
		formData.CancelHref = "/postings/" + jp.ID
	} else {
		companies, err := h.loadCompanies(c, user.ID)
		if err != nil {
			return err
		}
		formData.Companies = companies
		if companyID := strings.TrimSpace(c.QueryParam("company_id")); companyID != "" {
			formData.CompanyID = companyID
			formData.CancelHref = "/companies/" + companyID
		}
	}

	return render(c, http.StatusOK, views.ApplicationNewPage(user, formData))
}

func (h *applicationHandlers) create(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())

	jobPostingID := strings.TrimSpace(c.FormValue("job_posting_id"))
	rawStage := strings.TrimSpace(c.FormValue("stage"))
	stage := application.StageWishlist
	if rawStage != "" {
		parsed, err := application.ParseStage(rawStage)
		if err != nil {
			stage = application.Stage(rawStage)
		} else {
			stage = parsed
		}
	}

	cancelHref := "/applications"
	if jobPostingID != "" {
		cancelHref = "/postings/" + jobPostingID
	}

	formData := views.ApplicationFormData{
		CompanyID:      strings.TrimSpace(c.FormValue("company_id")),
		NewCompanyName: c.FormValue("new_company_name"),
		RoleTitle:      c.FormValue("role_title"),
		Stage:          stage,
		AppliedAt:      strings.TrimSpace(c.FormValue("applied_at")),
		NextStepAt:     strings.TrimSpace(c.FormValue("next_step_at")),
		Notes:          c.FormValue("notes"),
		StatusNote:     c.FormValue("status_note"),
		CancelHref:     cancelHref,
		CSRFToken:      csrfTokenFromContext(c),
	}

	appliedAt, err := parseOptionalDate(formData.AppliedAt)
	if err != nil {
		formData.Error = "Applied date must use YYYY-MM-DD format."
		formData.InvalidField = "applied_at"
		return h.renderCreateFormError(c, user, jobPostingID, formData, http.StatusUnprocessableEntity)
	}
	nextStepAt, err := parseOptionalDate(formData.NextStepAt)
	if err != nil {
		formData.Error = "Next step date must use YYYY-MM-DD format."
		formData.InvalidField = "next_step_at"
		return h.renderCreateFormError(c, user, jobPostingID, formData, http.StatusUnprocessableEntity)
	}

	created, err := h.applications.Create(c.Request().Context(), user.ID, application.CreateInput{
		JobPostingID:   jobPostingID,
		CompanyID:      formData.CompanyID,
		NewCompanyName: formData.NewCompanyName,
		RoleTitle:      formData.RoleTitle,
		Stage:          stage,
		AppliedAt:      appliedAt,
		NextStepAt:     nextStepAt,
		Notes:          formData.Notes,
		StatusNote:     formData.StatusNote,
	})
	if err != nil {
		status, msg, field := mapApplicationError(err)
		if status == http.StatusInternalServerError {
			return err
		}
		formData.Error = msg
		formData.InvalidField = field
		if errors.Is(err, application.ErrDuplicateJobPosting) && jobPostingID != "" {
			if existing, getErr := h.applications.GetByJobPosting(c.Request().Context(), user.ID, jobPostingID); getErr == nil {
				formData.ExistingAppID = existing.ID
			}
		}
		return h.renderCreateFormError(c, user, jobPostingID, formData, status)
	}

	return redirect(c, "/applications/"+created.ID)
}

func (h *applicationHandlers) show(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	detail, err := h.applications.Get(c.Request().Context(), user.ID, c.Param("id"))
	if err != nil {
		if errors.Is(err, application.ErrNotFound) {
			return renderApplicationNotFound(c, user, "The requested Application could not be found.")
		}
		return err
	}

	csrfToken := csrfTokenFromContext(c)
	return render(c, http.StatusOK, views.ApplicationDetailPage(
		user,
		detail,
		detailsFormFromApplication(detail.Application, csrfToken),
		csrfToken,
	))
}

func (h *applicationHandlers) transitionStage(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())

	targetStage, err := application.ParseStage(c.FormValue("stage"))
	if err != nil {
		return c.String(http.StatusUnprocessableEntity, "Invalid Application Stage.")
	}

	note := c.FormValue("note")
	updated, entry, err := h.applications.TransitionStage(c.Request().Context(), user.ID, c.Param("id"), targetStage, note)
	if err != nil {
		if errors.Is(err, application.ErrNotFound) {
			return renderApplicationNotFound(c, user, "The requested Application could not be found.")
		}
		if errors.Is(err, application.ErrInvalidStage) {
			return c.String(http.StatusUnprocessableEntity, "Invalid Application Stage.")
		}
		return err
	}

	source := views.ParseApplicationStageSource(c.FormValue("source"))
	filter := views.ApplicationsFilter{
		Stage: parseOptionalStage(c.FormValue("current_stage")),
		Query: strings.TrimSpace(c.FormValue("q")),
	}
	csrfToken := csrfTokenFromContext(c)
	msg := fmt.Sprintf("Moved %q to %s.", updated.RoleTitle, updated.Stage.Label())
	if entry.ID == "" {
		msg = fmt.Sprintf("%q is already in %s.", updated.RoleTitle, updated.Stage.Label())
	}

	if !isHTMXRequest(c) {
		if source == views.ApplicationStageSourceDetail {
			return redirect(c, "/applications/"+updated.ID)
		}
		return redirect(c, filter.URL())
	}

	if source == views.ApplicationStageSourceDetail || c.Request().Header.Get("HX-Target") == "application-detail-stage-section" {
		detail, err := h.applications.Get(c.Request().Context(), user.ID, updated.ID)
		if err != nil {
			return err
		}
		return render(c, http.StatusOK, views.ApplicationDetailStageHTMXResponse(detail, csrfToken, msg))
	}

	counts, err := h.applications.CountByStage(c.Request().Context(), user.ID, filter.Query)
	if err != nil {
		return err
	}

	return render(c, http.StatusOK, views.ApplicationRowStageHTMXResponse(views.ApplicationRowStageResponseData{
		Application:   updated,
		Filter:        filter,
		Counts:        counts,
		StatusMessage: msg,
		CSRFToken:     csrfToken,
	}))
}

func (h *applicationHandlers) updateDetails(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	id := c.Param("id")
	csrfToken := csrfTokenFromContext(c)

	formData := views.ApplicationDetailsFormData{
		ApplicationID: id,
		AppliedAt:     strings.TrimSpace(c.FormValue("applied_at")),
		NextStepAt:    strings.TrimSpace(c.FormValue("next_step_at")),
		Notes:         c.FormValue("notes"),
		CSRFToken:     csrfToken,
	}

	appliedAt, err := parseOptionalDate(formData.AppliedAt)
	if err != nil {
		formData.Error = "Applied date must use YYYY-MM-DD format."
		formData.InvalidField = "applied_at"
		return h.renderDetailsError(c, user, formData)
	}
	nextStepAt, err := parseOptionalDate(formData.NextStepAt)
	if err != nil {
		formData.Error = "Next step date must use YYYY-MM-DD format."
		formData.InvalidField = "next_step_at"
		return h.renderDetailsError(c, user, formData)
	}

	updated, err := h.applications.UpdateDetails(c.Request().Context(), user.ID, id, application.UpdateDetailsInput{
		AppliedAt:  appliedAt,
		NextStepAt: nextStepAt,
		Notes:      formData.Notes,
	})
	if err != nil {
		if errors.Is(err, application.ErrNotFound) {
			return renderApplicationNotFound(c, user, "The requested Application could not be found.")
		}
		return err
	}

	if isHTMXRequest(c) && c.Request().Header.Get("HX-Target") == "application-details-form" {
		savedForm := detailsFormFromApplication(updated, csrfToken)
		savedForm.StatusMessage = "Saved Application details."
		return render(c, http.StatusOK, views.ApplicationDetailsForm(savedForm))
	}

	return redirect(c, "/applications/"+updated.ID)
}

func (h *applicationHandlers) renderDetailsError(c *echo.Context, user auth.User, formData views.ApplicationDetailsFormData) error {
	if isHTMXRequest(c) && c.Request().Header.Get("HX-Target") == "application-details-form" {
		return render(c, http.StatusUnprocessableEntity, views.ApplicationDetailsForm(formData))
	}
	detail, err := h.applications.Get(c.Request().Context(), user.ID, formData.ApplicationID)
	if err != nil {
		if errors.Is(err, application.ErrNotFound) {
			return renderApplicationNotFound(c, user, "The requested Application could not be found.")
		}
		return err
	}
	return render(c, http.StatusUnprocessableEntity, views.ApplicationDetailPage(user, detail, formData, formData.CSRFToken))
}

func (h *applicationHandlers) renderCreateFormError(
	c *echo.Context,
	user auth.User,
	jobPostingID string,
	formData views.ApplicationFormData,
	status int,
) error {
	if jobPostingID != "" && h.postings != nil {
		if jp, err := h.postings.Get(c.Request().Context(), user.ID, jobPostingID); err == nil {
			formData.LinkedPosting = &jp
		}
	} else {
		companies, err := h.loadCompanies(c, user.ID)
		if err != nil {
			return err
		}
		formData.Companies = companies
	}

	if isHTMXRequest(c) && c.Request().Header.Get("HX-Target") == "application-form" {
		return render(c, status, views.ApplicationForm(formData))
	}
	return render(c, status, views.ApplicationNewPage(user, formData))
}

func (h *applicationHandlers) loadCompanies(c *echo.Context, userID string) ([]company.Company, error) {
	if h.companies == nil {
		return nil, nil
	}
	return h.companies.List(c.Request().Context(), userID, "")
}

func renderApplicationNotFound(c *echo.Context, user auth.User, msg string) error {
	return render(c, http.StatusNotFound, views.ApplicationNotFoundPage(
		user,
		csrfTokenFromContext(c),
		msg,
	))
}

func detailsFormFromApplication(app application.Application, csrfToken string) views.ApplicationDetailsFormData {
	var appliedStr, nextStepStr string
	if app.AppliedAt != nil {
		appliedStr = app.AppliedAt.UTC().Format("2006-01-02")
	}
	if app.NextStepAt != nil {
		nextStepStr = app.NextStepAt.UTC().Format("2006-01-02")
	}
	return views.ApplicationDetailsFormData{
		ApplicationID: app.ID,
		AppliedAt:     appliedStr,
		NextStepAt:    nextStepStr,
		Notes:         app.Notes,
		CSRFToken:     csrfToken,
	}
}

func parseOptionalStage(raw string) application.Stage {
	stage, err := application.ParseStage(raw)
	if err != nil {
		return ""
	}
	return stage
}

func parseOptionalDate(raw string) (*time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	parsed, err := time.Parse("2006-01-02", trimmed)
	if err != nil {
		return nil, err
	}
	t := parsed.UTC()
	return &t, nil
}

func mapApplicationError(err error) (status int, msg string, field string) {
	switch {
	case errors.Is(err, application.ErrInvalidRoleTitle):
		return http.StatusUnprocessableEntity, "Please enter a role title.", "role_title"
	case errors.Is(err, application.ErrInvalidCompany):
		return http.StatusUnprocessableEntity, "Please select an existing Company or enter a new Company name.", "company"
	case errors.Is(err, application.ErrInvalidStage):
		return http.StatusUnprocessableEntity, "Please select a valid Application Stage.", "stage"
	case errors.Is(err, application.ErrInvalidJobPosting):
		return http.StatusUnprocessableEntity, "The linked Job Posting could not be found.", "job_posting_id"
	case errors.Is(err, application.ErrDuplicateJobPosting):
		return http.StatusConflict, "An Application already exists for this Job Posting.", "job_posting_id"
	default:
		return http.StatusInternalServerError, "", ""
	}
}
