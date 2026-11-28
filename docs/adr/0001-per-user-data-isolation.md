# Per-User Data Isolation

Every domain entity—including **Companies** and **Job Postings** imported from external **Job Sources**—is strictly owned by a single **User** rather than stored in a shared global catalog. Sharing companies and postings across users would require conflict resolution when two users edit the same company's **ATS**, careers URL, or notes, and would complicate authorization boundaries. Per-user isolation keeps queries, authorization, and deduplication straightforward at the cost of modest row duplication if multiple users import the same external posting.
