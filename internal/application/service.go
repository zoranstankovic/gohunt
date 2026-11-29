package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/jobposting"
)

// Stage represents the current Application Stage of an Application.
type Stage string

const (
	StageWishlist     Stage = "wishlist"
	StageApplied      Stage = "applied"
	StageInterviewing Stage = "interviewing"
	StageOffer        Stage = "offer"
	StageRejected     Stage = "rejected"
	StageWithdrawn    Stage = "withdrawn"
	StageGhosted      Stage = "ghosted"
)

// AllStages lists all seven canonical Application Stages in pipeline display order.
var AllStages = []Stage{
	StageWishlist,
	StageApplied,
	StageInterviewing,
	StageOffer,
	StageRejected,
	StageWithdrawn,
	StageGhosted,
}

var (
	ErrNotFound            = errors.New("application not found")
	ErrInvalidStage        = errors.New("invalid application stage")
	ErrInvalidRoleTitle    = errors.New("role title is required")
	ErrInvalidCompany      = errors.New("company is required")
	ErrInvalidJobPosting   = errors.New("job posting not found")
	ErrDuplicateJobPosting = errors.New("application already exists for this job posting")
)

var stageLabels = map[Stage]string{
	StageWishlist:     "Wishlist",
	StageApplied:      "Applied",
	StageInterviewing: "Interviewing",
	StageOffer:        "Offer",
	StageRejected:     "Rejected",
	StageWithdrawn:    "Withdrawn",
	StageGhosted:      "Ghosted",
}

// Valid reports whether s is one of the seven canonical Application Stages.
func (s Stage) Valid() bool {
	_, ok := stageLabels[s]
	return ok
}

// Label returns the human-readable Glossary label for an Application Stage.
func (s Stage) Label() string {
	if label, ok := stageLabels[s]; ok {
		return label
	}
	return string(s)
}

// ParseStage normalizes and validates a raw Application Stage string.
func ParseStage(raw string) (Stage, error) {
	stage := Stage(strings.ToLower(strings.TrimSpace(raw)))
	if !stage.Valid() {
		return "", ErrInvalidStage
	}
	return stage, nil
}

// Application represents a User's tracked pursuit of a role at a Company.
type Application struct {
	ID           string
	UserID       string
	CompanyID    string
	CompanyName  string
	JobPostingID string
	RoleTitle    string
	Stage        Stage
	AppliedAt    *time.Time
	NextStepAt   *time.Time
	Notes        string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// LinkedJobPosting holds the preserved snapshot of a Job Posting linked to an Application.
type LinkedJobPosting struct {
	ID          string
	Title       string
	Location    string
	Description string
	ExternalURL string
	Source      string
	PublishedAt *time.Time
}

// StatusHistoryEntry represents an immutable chronological Application Stage change.
type StatusHistoryEntry struct {
	ID            string
	ApplicationID string
	FromStage     Stage
	ToStage       Stage
	Note          string
	ChangedAt     time.Time
}

// Detail bundles an Application with its optional linked Job Posting snapshot and Status History.
type Detail struct {
	Application Application
	JobPosting  *LinkedJobPosting
	History     []StatusHistoryEntry
}

// StageCounts holds per-Application Stage counts for a User's Applications pipeline.
type StageCounts struct {
	Total        int
	Wishlist     int
	Applied      int
	Interviewing int
	Offer        int
	Rejected     int
	Withdrawn    int
	Ghosted      int
}

// For returns the count corresponding to stage (or Total when stage is empty).
func (c StageCounts) For(stage Stage) int {
	switch stage {
	case StageWishlist:
		return c.Wishlist
	case StageApplied:
		return c.Applied
	case StageInterviewing:
		return c.Interviewing
	case StageOffer:
		return c.Offer
	case StageRejected:
		return c.Rejected
	case StageWithdrawn:
		return c.Withdrawn
	case StageGhosted:
		return c.Ghosted
	default:
		return c.Total
	}
}

// Add increments the count for stage and updates Total.
func (c *StageCounts) Add(stage Stage, n int) {
	switch stage {
	case StageWishlist:
		c.Wishlist += n
	case StageApplied:
		c.Applied += n
	case StageInterviewing:
		c.Interviewing += n
	case StageOffer:
		c.Offer += n
	case StageRejected:
		c.Rejected += n
	case StageWithdrawn:
		c.Withdrawn += n
	case StageGhosted:
		c.Ghosted += n
	}
	c.Total += n
}

// ListFilter specifies filtering parameters for listing Applications.
type ListFilter struct {
	Stage Stage
	Query string
}

// ListResult holds filtered Applications alongside live per-stage counts.
type ListResult struct {
	Applications []Application
	Counts       StageCounts
	Stage        Stage
	Query        string
}

// CreateInput holds user-submitted values for creating an Application.
type CreateInput struct {
	JobPostingID   string
	CompanyID      string
	NewCompanyName string
	RoleTitle      string
	Stage          Stage
	AppliedAt      *time.Time
	NextStepAt     *time.Time
	Notes          string
	StatusNote     string
}

// CreateRecord holds validated fields persisted when creating an Application atomically.
type CreateRecord struct {
	CompanyID            string
	CompanyName          string
	JobPostingID         string
	RoleTitle            string
	Stage                Stage
	AppliedAt            *time.Time
	NextStepAt           *time.Time
	Notes                string
	StatusNote           string
	PromotePostingTriage bool
}

// UpdateDetailsInput holds editable dates and notes on an Application.
type UpdateDetailsInput struct {
	AppliedAt  *time.Time
	NextStepAt *time.Time
	Notes      string
}

// Store defines per-User transactional persistence operations for Applications and Status History.
type Store interface {
	Create(ctx context.Context, userID string, rec CreateRecord) (Application, error)
	GetByID(ctx context.Context, userID, id string) (Detail, error)
	GetByJobPostingID(ctx context.Context, userID, jobPostingID string) (Application, error)
	ListFiltered(ctx context.Context, userID string, filter ListFilter) ([]Application, error)
	CountByStage(ctx context.Context, userID, query string) (StageCounts, error)
	ListByCompany(ctx context.Context, userID, companyID string) ([]Application, error)
	TransitionStage(ctx context.Context, userID, id string, toStage Stage, note string) (Application, StatusHistoryEntry, error)
	UpdateDetails(ctx context.Context, userID, id string, input UpdateDetailsInput) (Application, error)
}

// CompanyResolver resolves or creates User-owned Companies when creating Applications.
type CompanyResolver interface {
	Get(ctx context.Context, userID, id string) (company.Company, error)
	ResolveOrCreate(ctx context.Context, userID, name, externalEmployerHash string) (company.Company, error)
}

// JobPostingResolver resolves User-owned Job Postings when creating Applications from postings.
type JobPostingResolver interface {
	Get(ctx context.Context, userID, id string) (jobposting.JobPosting, error)
}

// Service coordinates Applications lifecycle, stage transitions, and Status History.
type Service struct {
	store     Store
	companies CompanyResolver
	postings  JobPostingResolver
}

// NewService constructs an Application Service.
func NewService(store Store, companies CompanyResolver, postings JobPostingResolver) *Service {
	return &Service{
		store:     store,
		companies: companies,
		postings:  postings,
	}
}

// Create validates and creates a new Application (from a Job Posting or unsolicited for a Company)
// and records its initial Status History entry atomically.
func (s *Service) Create(ctx context.Context, userID string, input CreateInput) (Application, error) {
	stage := StageWishlist
	if strings.TrimSpace(string(input.Stage)) != "" {
		parsed, err := ParseStage(string(input.Stage))
		if err != nil {
			return Application{}, err
		}
		stage = parsed
	}

	var (
		companyID            string
		companyName          string
		jobPostingID         string
		roleTitle            = strings.TrimSpace(input.RoleTitle)
		promotePostingTriage bool
	)

	if jpid := strings.TrimSpace(input.JobPostingID); jpid != "" {
		if s.postings == nil {
			return Application{}, ErrInvalidJobPosting
		}
		jp, err := s.postings.Get(ctx, userID, jpid)
		if err != nil {
			if errors.Is(err, jobposting.ErrNotFound) {
				return Application{}, ErrInvalidJobPosting
			}
			return Application{}, err
		}
		jobPostingID = jp.ID
		companyID = jp.CompanyID
		companyName = jp.CompanyName
		if roleTitle == "" {
			roleTitle = strings.TrimSpace(jp.Title)
		}
		promotePostingTriage = jp.TriageStatus == jobposting.StatusNew
	} else {
		var (
			co  company.Company
			err error
		)
		if newName := strings.TrimSpace(input.NewCompanyName); newName != "" {
			co, err = s.companies.ResolveOrCreate(ctx, userID, newName, "")
			if err != nil {
				if errors.Is(err, company.ErrInvalidName) {
					return Application{}, ErrInvalidCompany
				}
				return Application{}, err
			}
		} else if cid := strings.TrimSpace(input.CompanyID); cid != "" {
			co, err = s.companies.Get(ctx, userID, cid)
			if err != nil {
				if errors.Is(err, company.ErrNotFound) {
					return Application{}, ErrInvalidCompany
				}
				return Application{}, err
			}
		} else {
			return Application{}, ErrInvalidCompany
		}
		companyID = co.ID
		companyName = co.Name
	}

	if roleTitle == "" {
		return Application{}, ErrInvalidRoleTitle
	}

	return s.store.Create(ctx, userID, CreateRecord{
		CompanyID:            companyID,
		CompanyName:          companyName,
		JobPostingID:         jobPostingID,
		RoleTitle:            roleTitle,
		Stage:                stage,
		AppliedAt:            input.AppliedAt,
		NextStepAt:           input.NextStepAt,
		Notes:                strings.TrimSpace(input.Notes),
		StatusNote:           strings.TrimSpace(input.StatusNote),
		PromotePostingTriage: promotePostingTriage,
	})
}

// Get retrieves an Application along with its linked Job Posting snapshot (if any) and Status History.
func (s *Service) Get(ctx context.Context, userID, id string) (Detail, error) {
	return s.store.GetByID(ctx, userID, id)
}

// TransitionStage moves an Application to any valid Application Stage and atomically appends a Status History entry.
func (s *Service) TransitionStage(ctx context.Context, userID, id string, toStage Stage, note string) (Application, StatusHistoryEntry, error) {
	normalized, err := ParseStage(string(toStage))
	if err != nil {
		return Application{}, StatusHistoryEntry{}, err
	}
	return s.store.TransitionStage(ctx, userID, id, normalized, strings.TrimSpace(note))
}

// UpdateDetails updates editable dates and notes on a User-owned Application.
func (s *Service) UpdateDetails(ctx context.Context, userID, id string, input UpdateDetailsInput) (Application, error) {
	return s.store.UpdateDetails(ctx, userID, id, UpdateDetailsInput{
		AppliedAt:  input.AppliedAt,
		NextStepAt: input.NextStepAt,
		Notes:      strings.TrimSpace(input.Notes),
	})
}

// List returns filtered Applications for userID alongside live per-stage counts.
func (s *Service) List(ctx context.Context, userID string, filter ListFilter) (ListResult, error) {
	var stage Stage
	if strings.TrimSpace(string(filter.Stage)) != "" {
		parsed, err := ParseStage(string(filter.Stage))
		if err != nil {
			return ListResult{}, err
		}
		stage = parsed
	}
	query := strings.TrimSpace(filter.Query)

	counts, err := s.store.CountByStage(ctx, userID, query)
	if err != nil {
		return ListResult{}, err
	}

	apps, err := s.store.ListFiltered(ctx, userID, ListFilter{
		Stage: stage,
		Query: query,
	})
	if err != nil {
		return ListResult{}, err
	}
	if apps == nil {
		apps = []Application{}
	}

	return ListResult{
		Applications: apps,
		Counts:       counts,
		Stage:        stage,
		Query:        query,
	}, nil
}

// CountByStage returns live per-Application Stage counts for userID under an optional search query.
func (s *Service) CountByStage(ctx context.Context, userID, query string) (StageCounts, error) {
	return s.store.CountByStage(ctx, userID, strings.TrimSpace(query))
}

// ListByCompany returns all Applications owned by userID linked to companyID.
func (s *Service) ListByCompany(ctx context.Context, userID, companyID string) ([]Application, error) {
	return s.store.ListByCompany(ctx, userID, companyID)
}

// GetByJobPosting retrieves the Application linked to jobPostingID for userID, if one exists.
func (s *Service) GetByJobPosting(ctx context.Context, userID, jobPostingID string) (Application, error) {
	return s.store.GetByJobPostingID(ctx, userID, strings.TrimSpace(jobPostingID))
}
