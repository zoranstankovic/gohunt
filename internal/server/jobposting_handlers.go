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

type jobPostingHandlers struct {
	postings     JobPostingService
	companies    CompanyService
	applications ApplicationService
}

func (h *jobPostingHandlers) list(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())

	filter := views.InboxFilter{
		Status:    parseTriageStatusOrDefault(c.QueryParam("status")),
		CompanyID: strings.TrimSpace(c.QueryParam("company_id")),
		Query:     strings.TrimSpace(c.QueryParam("q")),
		Page:      parsePositiveInt(c.QueryParam("page"), 1),
	}

	inbox, err := h.postings.ListInbox(c.Request().Context(), user.ID, jobposting.ListFilter{
		Status:    filter.Status,
		CompanyID: filter.CompanyID,
		Query:     filter.Query,
		Page:      filter.Page,
	})
	if err != nil {
		return err
	}
	filter.Page = inbox.Page

	var selected *jobposting.JobPosting
	if len(inbox.Postings) > 0 {
		p := inbox.Postings[0]
		selected = &p
	}

	csrfToken := csrfTokenFromContext(c)
	if isHTMXRequest(c) && c.Request().Header.Get("HX-Target") == "inbox-workspace" {
		return render(c, http.StatusOK, views.JobPostingInboxWorkspace(views.JobPostingsInboxViewModel{
			Inbox:           inbox,
			Filter:          filter,
			SelectedPosting: selected,
			CSRFToken:       csrfToken,
			SyncFilterForm:  true,
		}))
	}

	companies, err := h.loadCompanies(c, user.ID)
	if err != nil {
		return err
	}

	return render(c, http.StatusOK, views.JobPostingsPage(user, views.JobPostingsInboxViewModel{
		Inbox:           inbox,
		Companies:       companies,
		Filter:          filter,
		SelectedPosting: selected,
		CSRFToken:       csrfToken,
	}))
}

func (h *jobPostingHandlers) preview(c *echo.Context) error {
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

	if !isHTMXRequest(c) {
		return redirect(c, "/postings/"+posting.ID)
	}

	return render(c, http.StatusOK, views.JobPostingPreviewPanel(views.JobPostingPreviewData{
		Posting: &posting,
		Filter: views.InboxFilter{
			Status:    parseTriageStatusOrDefault(c.QueryParam("status")),
			CompanyID: strings.TrimSpace(c.QueryParam("company_id")),
			Query:     strings.TrimSpace(c.QueryParam("q")),
			Page:      parsePositiveInt(c.QueryParam("page"), 1),
		},
		CSRFToken: csrfTokenFromContext(c),
	}))
}

func (h *jobPostingHandlers) triage(c *echo.Context) error {
	user, _ := auth.UserFromContext(c.Request().Context())

	targetStatus, err := jobposting.ParseTriageStatus(c.FormValue("status"))
	if err != nil {
		return c.String(http.StatusUnprocessableEntity, "Invalid Triage Status.")
	}

	updated, err := h.postings.UpdateTriageStatus(c.Request().Context(), user.ID, c.Param("id"), targetStatus)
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

	filter := views.InboxFilter{
		Status:    parseTriageStatusOrDefault(c.FormValue("current_status")),
		CompanyID: strings.TrimSpace(c.FormValue("company_id")),
		Query:     strings.TrimSpace(c.FormValue("q")),
		Page:      parsePositiveInt(c.FormValue("page"), 1),
	}
	source := views.ParseTriageSource(c.FormValue("source"))
	previewID := strings.TrimSpace(c.FormValue("preview_id"))
	csrfToken := csrfTokenFromContext(c)
	msg := triageStatusMessage(updated)

	if !isHTMXRequest(c) {
		if source == views.TriageSourceDetail {
			return redirect(c, "/postings/"+updated.ID)
		}
		return redirect(c, filter.URL())
	}

	if source == views.TriageSourceDetail || c.Request().Header.Get("HX-Target") == "posting-detail-triage" {
		existingApp, appErr := h.lookupLinkedApplication(c, user.ID, updated.ID)
		if appErr != nil {
			return appErr
		}
		return render(c, http.StatusOK, views.JobPostingDetailTriageBar(updated, existingApp, csrfToken, msg))
	}

	counts, err := h.postings.CountByTriageStatus(c.Request().Context(), user.ID, filter.CompanyID, filter.Query)
	if err != nil {
		return err
	}

	// Re-render the list column OOB whenever triage empties the active tab, restores a card back
	// into the active tab from the preview panel, or affects pagination boundaries.
	activeCount := counts.For(filter.Status)
	needsListRefresh := activeCount == 0 ||
		(source == views.TriageSourcePreview && updated.TriageStatus == filter.Status) ||
		filter.Page > 1 ||
		activeCount >= jobposting.DefaultInboxPageSize

	var refreshedPage *jobposting.InboxPage
	if needsListRefresh {
		pageData, listErr := h.postings.ListInbox(c.Request().Context(), user.ID, jobposting.ListFilter{
			Status:    filter.Status,
			CompanyID: filter.CompanyID,
			Query:     filter.Query,
			Page:      filter.Page,
		})
		if listErr != nil {
			return listErr
		}
		counts = pageData.Counts
		filter.Page = pageData.Page
		refreshedPage = &pageData
	}

	return render(c, http.StatusOK, views.JobPostingTriageHTMXResponse(views.JobPostingTriageResponseData{
		Posting:       updated,
		Filter:        filter,
		Counts:        counts,
		RefreshedPage: refreshedPage,
		Source:        source,
		SyncPreview:   source != views.TriageSourcePreview && previewID == updated.ID,
		StatusMessage: msg,
		CSRFToken:     csrfToken,
	}))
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
	existingApp, err := h.lookupLinkedApplication(c, user.ID, posting.ID)
	if err != nil {
		return err
	}
	return render(c, http.StatusOK, views.JobPostingDetailPage(user, posting, existingApp, csrfTokenFromContext(c)))
}

func (h *jobPostingHandlers) lookupLinkedApplication(c *echo.Context, userID, postingID string) (*application.Application, error) {
	if h.applications == nil {
		return nil, nil
	}
	app, err := h.applications.GetByJobPosting(c.Request().Context(), userID, postingID)
	if err != nil {
		if errors.Is(err, application.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &app, nil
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

func parseTriageStatusOrDefault(raw string) jobposting.TriageStatus {
	status, err := jobposting.ParseTriageStatus(raw)
	if err != nil {
		return jobposting.StatusNew
	}
	return status
}

func triageStatusMessage(posting jobposting.JobPosting) string {
	switch posting.TriageStatus {
	case jobposting.StatusSaved:
		return fmt.Sprintf("Saved %q.", posting.Title)
	case jobposting.StatusDismissed:
		return fmt.Sprintf("Dismissed %q.", posting.Title)
	default:
		return fmt.Sprintf("Restored %q to Inbox.", posting.Title)
	}
}
