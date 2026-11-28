# GoHunt

Personal job hunt tracking system for discovering job postings, managing target companies, and tracking job applications.

## Language

**User**:
A person with an account who owns an isolated workspace of **Companies**, **Job Postings**, **Saved Searches**, and **Applications**.
_Avoid_: Account, Member, Candidate

**Company**:
A **User**-owned record of an organization that publishes **Job Postings** or receives **Applications**, optionally recording its **ATS** and careers board URL.
_Avoid_: Employer, Organization, Firm, Arbeitgeber

**ATS (Applicant Tracking System)**:
The recruiting platform a **Company** uses to host its public job board and receive **Applications** (such as Greenhouse, Lever, or Personio).
_Avoid_: Recruiting portal, HR system, Careers platform

**Job Source**:
The origin of a **Job Posting**, either an external integration (initially Agentur für Arbeit) or manual entry by a **User**.
_Avoid_: Provider, Connector, Feed

**Job Posting**:
A **User**-owned record of a specific job opening from a **Job Source**, belonging to a **Company**, with a preserved snapshot of its full description text and a **Triage Status**.
_Avoid_: Job, Listing, Ad, Vacancy, Oglas

**Triage Status**:
The review state of a **Job Posting** in a **User**'s intake workflow: `New` (unreviewed in the inbox), `Saved` (shortlisted), or `Dismissed` (hidden from the inbox while retained to prevent re-importing).
_Avoid_: Inbox state, Review flag

**Application**:
A **User**'s tracked pursuit of a role at a **Company**, linked to at most one **Job Posting** or created directly as an unsolicited application, moving through **Application Stages** with notes and a **Status History**.
_Avoid_: Submission, Candidacy, Prijava

**Application Stage**:
The current phase of an **Application**: `Wishlist`, `Applied`, `Interviewing`, `Offer`, `Rejected`, `Withdrawn`, or `Ghosted`, with free transitions allowed between any two stages.
_Avoid_: Pipeline state, Step, Column

**Status History**:
An immutable chronological log of every **Application Stage** change on an **Application**, recording the timestamp and an optional note.
_Avoid_: Audit log, Activity feed, Changelog

**Saved Search**:
A **User**-defined set of search criteria periodically synced against an external **Job Source** to discover new **Job Postings**.
_Avoid_: Watchlist, Alert, Sync rule
