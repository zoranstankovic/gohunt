package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/jobposting"
	"github.com/zoranstankovic/gohunt/internal/web/views"
)

type jobPostingHandlers struct {
	postings  JobPostingService
	companies CompanyService
}

func (h *jobPostingHandlers) list(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	postings, err := h.postings.ListByUser(c.Request().Context(), user.ID)
	if err != nil {
		return err
	}
	return render(c, http.StatusOK, views.JobPostingsPage(user, postings, csrfTokenFromContext(c)))
}

func (h *jobPostingHandlers) showNew(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	companies, err := h.loadCompanies(c, user.ID)
	if err != nil {
		return err
	}

	companyID := strings.TrimSpace(c.QueryParam("company_id"))
	cancelHref := "/postings"
	if companyID != "" {
		cancelHref = "/companies/" + companyID
	}

	return render(c, http.StatusOK, views.JobPostingNewPage(user, views.JobPostingFormData{
		Companies:  companies,
		CompanyID:  companyID,
		CancelHref: cancelHref,
		CSRFToken:  csrfTokenFromContext(c),
	}))
}

func (h *jobPostingHandlers) create(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())

	formData := views.JobPostingFormData{
		CompanyID:      c.FormValue("company_id"),
		NewCompanyName: c.FormValue("new_company_name"),
		Title:          c.FormValue("title"),
		Location:       c.FormValue("location"),
		ExternalURL:    c.FormValue("external_url"),
		PublishedAt:    strings.TrimSpace(c.FormValue("published_at")),
		Description:    c.FormValue("description"),
		CancelHref:     "/postings",
		CSRFToken:      csrfTokenFromContext(c),
	}

	var publishedAt *time.Time
	if formData.PublishedAt != "" {
		parsed, err := time.Parse("2006-01-02", formData.PublishedAt)
		if err != nil {
			return h.renderFormError(c, user, formData, http.StatusUnprocessableEntity, "Published date must use YYYY-MM-DD format.", "published_at")
		}
		t := parsed.UTC()
		publishedAt = &t
	}

	created, err := h.postings.CreateManual(c.Request().Context(), user.ID, jobposting.ManualInput{
		CompanyID:      formData.CompanyID,
		NewCompanyName: formData.NewCompanyName,
		Title:          formData.Title,
		Location:       formData.Location,
		ExternalURL:    formData.ExternalURL,
		Description:    formData.Description,
		PublishedAt:    publishedAt,
	})
	if err != nil {
		status, msg, field := mapJobPostingError(err)
		if status == http.StatusInternalServerError {
			return err
		}
		return h.renderFormError(c, user, formData, status, msg, field)
	}

	return redirect(c, "/postings/"+created.ID)
}

func (h *jobPostingHandlers) show(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	posting, err := h.postings.Get(c.Request().Context(), user.ID, c.Param("id"))
	if err != nil {
		if errors.Is(err, jobposting.ErrNotFound) {
			return render(c, http.StatusNotFound, views.JobPostingNotFoundPage(
				user,
				csrfTokenFromContext(c),
				"The requested Job Posting could not be found.",
			))
		}
		return err
	}
	return render(c, http.StatusOK, views.JobPostingDetailPage(user, posting, csrfTokenFromContext(c)))
}

func (h *jobPostingHandlers) loadCompanies(c *echo.Context, userID string) ([]company.Company, error) {
	if h.companies == nil {
		return nil, nil
	}
	return h.companies.List(c.Request().Context(), userID, "")
}

func (h *jobPostingHandlers) renderFormError(
	c *echo.Context,
	user auth.User,
	formData views.JobPostingFormData,
	status int,
	msg string,
	field string,
) error {
	companies, err := h.loadCompanies(c, user.ID)
	if err != nil {
		return err
	}
	formData.Companies = companies
	formData.Error = msg
	formData.InvalidField = field

	if isHTMXRequest(c) && c.Request().Header.Get("HX-Target") == "jobposting-form" {
		return render(c, status, views.JobPostingForm(formData))
	}
	return render(c, status, views.JobPostingNewPage(user, formData))
}

func mapJobPostingError(err error) (status int, msg string, field string) {
	switch {
	case errors.Is(err, jobposting.ErrInvalidTitle):
		return http.StatusUnprocessableEntity, "Please enter a Job Posting title.", "title"
	case errors.Is(err, jobposting.ErrInvalidCompany):
		return http.StatusUnprocessableEntity, "Please select an existing Company or enter a new Company name.", "company"
	case errors.Is(err, jobposting.ErrInvalidURL):
		return http.StatusUnprocessableEntity, "External URL must start with http:// or https:// and include a valid host.", "external_url"
	default:
		return http.StatusInternalServerError, "", ""
	}
}
