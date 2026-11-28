package migrations

import "embed"

// FS embeds all SQL migration files for runtime and test execution via goose.
//
//go:embed *.sql
var FS embed.FS
