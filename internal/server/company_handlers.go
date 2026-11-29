package server

import (
	"errors"
	"net/http"

	"github.com/a-h/templ"
	"github.com/labstack/echo/v5"

	"github.com/zoranstankovic/gohunt/internal/application"
	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/jobposting"
	"github.com/zoranstankovic/gohunt/internal/web/views"
)

type companyHandlers struct {
	companies    CompanyService
	jobPostings  JobPostingService
	applications ApplicationService
}

func (h *companyHandlers) list(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	query := c.QueryParam("q")

	companies, err := h.companies.List(c.Request().Context(), user.ID, query)
	if err != nil {
		return err
	}

	csrfToken := csrfTokenFromContext(c)
	if isHTMXRequest(c) && c.Request().Header.Get("HX-Target") == "companies-list" {
		return render(c, http.StatusOK, views.CompaniesList(companies, query, csrfToken))
	}
	return render(c, http.StatusOK, views.CompaniesPage(user, companies, query, csrfToken))
}

func (h *companyHandlers) showNew(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	return render(c, http.StatusOK, views.CompanyNewPage(user, views.CompanyFormData{
		Action:      "/companies",
		SubmitLabel: "Create Company",
		CancelHref:  "/companies",
		CSRFToken:   csrfTokenFromContext(c),
	}))
}

func (h *companyHandlers) create(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	input := companyInputFromRequest(c)

	created, err := h.companies.Create(c.Request().Context(), user.ID, input)
	if err != nil {
		return renderCompanyFormError(c, user, err, views.CompanyFormData{
			Name:        input.Name,
			ATSName:     input.ATSName,
			CareersURL:  input.CareersURL,
			WebsiteURL:  input.WebsiteURL,
			Notes:       input.Notes,
			Action:      "/companies",
			SubmitLabel: "Create Company",
			CancelHref:  "/companies",
			CSRFToken:   csrfTokenFromContext(c),
		}, views.CompanyNewPage)
	}

	return redirect(c, "/companies/"+created.ID)
}

func (h *companyHandlers) show(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	co, err := h.companies.Get(c.Request().Context(), user.ID, c.Param("id"))
	if err != nil {
		if errors.Is(err, company.ErrNotFound) {
			return renderCompanyNotFound(c, user)
		}
		return err
	}
	var postings []jobposting.JobPosting
	if h.jobPostings != nil {
		postings, err = h.jobPostings.ListByCompany(c.Request().Context(), user.ID, co.ID)
		if err != nil {
			return err
		}
	}
	var apps []application.Application
	if h.applications != nil {
		apps, err = h.applications.ListByCompany(c.Request().Context(), user.ID, co.ID)
		if err != nil {
			return err
		}
	}
	return render(c, http.StatusOK, views.CompanyDetailPage(user, co, postings, apps, csrfTokenFromContext(c)))
}

func (h *companyHandlers) showEdit(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	co, err := h.companies.Get(c.Request().Context(), user.ID, c.Param("id"))
	if err != nil {
		if errors.Is(err, company.ErrNotFound) {
			return renderCompanyNotFound(c, user)
		}
		return err
	}
	return render(c, http.StatusOK, views.CompanyEditPage(user, views.CompanyFormData{
		Name:        co.Name,
		ATSName:     co.ATSName,
		CareersURL:  co.CareersURL,
		WebsiteURL:  co.WebsiteURL,
		Notes:       co.Notes,
		Action:      "/companies/" + co.ID,
		SubmitLabel: "Save changes",
		CancelHref:  "/companies/" + co.ID,
		CSRFToken:   csrfTokenFromContext(c),
	}))
}

func (h *companyHandlers) update(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	id := c.Param("id")
	input := companyInputFromRequest(c)

	updated, err := h.companies.Update(c.Request().Context(), user.ID, id, input)
	if err != nil {
		if errors.Is(err, company.ErrNotFound) {
			return renderCompanyNotFound(c, user)
		}
		return renderCompanyFormError(c, user, err, views.CompanyFormData{
			Name:        input.Name,
			ATSName:     input.ATSName,
			CareersURL:  input.CareersURL,
			WebsiteURL:  input.WebsiteURL,
			Notes:       input.Notes,
			Action:      "/companies/" + id,
			SubmitLabel: "Save changes",
			CancelHref:  "/companies/" + id,
			CSRFToken:   csrfTokenFromContext(c),
		}, views.CompanyEditPage)
	}

	return redirect(c, "/companies/"+updated.ID)
}

func (h *companyHandlers) delete(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	id := c.Param("id")

	if err := h.companies.Delete(c.Request().Context(), user.ID, id); err != nil {
		if errors.Is(err, company.ErrNotFound) {
			return renderCompanyNotFound(c, user)
		}
		return err
	}

	if isHTMXRequest(c) && c.Request().Header.Get("HX-Target") == "companies-list" {
		query := c.QueryParam("q")
		remaining, err := h.companies.List(c.Request().Context(), user.ID, query)
		if err != nil {
			return err
		}
		return render(c, http.StatusOK, views.CompaniesList(remaining, query, csrfTokenFromContext(c)))
	}
	return redirect(c, "/companies")
}

func renderCompanyNotFound(c *echo.Context, user auth.User) error {
	return render(c, http.StatusNotFound, views.CompanyNotFoundPage(
		user,
		csrfTokenFromContext(c),
		"The requested Company could not be found.",
	))
}

func renderCompanyFormError(
	c *echo.Context,
	user auth.User,
	err error,
	formData views.CompanyFormData,
	fullPage func(auth.User, views.CompanyFormData) templ.Component,
) error {
	status, msg, field := mapCompanyError(err)
	if status == http.StatusInternalServerError {
		return err
	}
	formData.Error = msg
	formData.InvalidField = field
	if isHTMXRequest(c) && c.Request().Header.Get("HX-Target") == "company-form" {
		return render(c, status, views.CompanyForm(formData))
	}
	return render(c, status, fullPage(user, formData))
}

func companyInputFromRequest(c *echo.Context) company.Input {
	return company.Input{
		Name:       c.FormValue("name"),
		ATSName:    c.FormValue("ats_name"),
		CareersURL: c.FormValue("careers_url"),
		WebsiteURL: c.FormValue("website_url"),
		Notes:      c.FormValue("notes"),
	}
}

func mapCompanyError(err error) (status int, msg string, field string) {
	switch {
	case errors.Is(err, company.ErrInvalidName):
		return http.StatusUnprocessableEntity, "Please enter a Company name.", "name"
	case errors.Is(err, company.ErrInvalidURL):
		var fieldErr *company.FieldValidationError
		if errors.As(err, &fieldErr) {
			return http.StatusUnprocessableEntity, "URLs must start with http:// or https:// and include a valid host.", fieldErr.Field
		}
		return http.StatusUnprocessableEntity, "URLs must start with http:// or https:// and include a valid host.", "careers_url"
	case errors.Is(err, company.ErrDuplicateName):
		return http.StatusConflict, "You already track a Company with this name.", "name"
	default:
		return http.StatusInternalServerError, "", ""
	}
}
