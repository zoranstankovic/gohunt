package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/labstack/echo/v5"

	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/web/views"
)

type companyHandlers struct {
	companies CompanyService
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
		status, msg, field := mapCompanyError(err)
		if status == http.StatusInternalServerError {
			return err
		}
		formData := views.CompanyFormData{
			Name:         input.Name,
			ATSName:      input.ATSName,
			CareersURL:   input.CareersURL,
			WebsiteURL:   input.WebsiteURL,
			Notes:        input.Notes,
			Error:        msg,
			InvalidField: field,
			Action:       "/companies",
			SubmitLabel:  "Create Company",
			CancelHref:   "/companies",
			CSRFToken:    csrfTokenFromContext(c),
		}
		if isHTMXRequest(c) && c.Request().Header.Get("HX-Target") == "company-form" {
			return render(c, status, views.CompanyForm(formData))
		}
		return render(c, status, views.CompanyNewPage(user, formData))
	}

	return redirect(c, "/companies/"+created.ID)
}

func (h *companyHandlers) show(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	co, err := h.companies.Get(c.Request().Context(), user.ID, c.Param("id"))
	if err != nil {
		if errors.Is(err, company.ErrNotFound) {
			return render(c, http.StatusNotFound, views.NotFoundPage(user, csrfTokenFromContext(c), "The requested Company could not be found."))
		}
		return err
	}
	return render(c, http.StatusOK, views.CompanyDetailPage(user, co, csrfTokenFromContext(c)))
}

func (h *companyHandlers) showEdit(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	co, err := h.companies.Get(c.Request().Context(), user.ID, c.Param("id"))
	if err != nil {
		if errors.Is(err, company.ErrNotFound) {
			return render(c, http.StatusNotFound, views.NotFoundPage(user, csrfTokenFromContext(c), "The requested Company could not be found."))
		}
		return err
	}
	return render(c, http.StatusOK, views.CompanyEditPage(user, views.CompanyFormData{
		CompanyID:   co.ID,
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
			return render(c, http.StatusNotFound, views.NotFoundPage(user, csrfTokenFromContext(c), "The requested Company could not be found."))
		}
		status, msg, field := mapCompanyError(err)
		if status == http.StatusInternalServerError {
			return err
		}
		formData := views.CompanyFormData{
			CompanyID:    id,
			Name:         input.Name,
			ATSName:      input.ATSName,
			CareersURL:   input.CareersURL,
			WebsiteURL:   input.WebsiteURL,
			Notes:        input.Notes,
			Error:        msg,
			InvalidField: field,
			Action:       "/companies/" + id,
			SubmitLabel:  "Save changes",
			CancelHref:   "/companies/" + id,
			CSRFToken:    csrfTokenFromContext(c),
		}
		if isHTMXRequest(c) && c.Request().Header.Get("HX-Target") == "company-form" {
			return render(c, status, views.CompanyForm(formData))
		}
		return render(c, status, views.CompanyEditPage(user, formData))
	}

	return redirect(c, "/companies/"+updated.ID)
}

func (h *companyHandlers) delete(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())
	id := c.Param("id")

	if err := h.companies.Delete(c.Request().Context(), user.ID, id); err != nil {
		if errors.Is(err, company.ErrNotFound) {
			return render(c, http.StatusNotFound, views.NotFoundPage(user, csrfTokenFromContext(c), "The requested Company could not be found."))
		}
		return err
	}

	if isHTMXRequest(c) && strings.HasPrefix(c.Request().Header.Get("HX-Target"), "company-row-") {
		return c.NoContent(http.StatusOK)
	}
	return redirect(c, "/companies")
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
		return http.StatusUnprocessableEntity, "URLs must start with http:// or https:// and include a valid host.", "url"
	case errors.Is(err, company.ErrDuplicateName):
		return http.StatusConflict, "You already track a Company with this name.", "name"
	default:
		return http.StatusInternalServerError, "", ""
	}
}
