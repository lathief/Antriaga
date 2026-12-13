package migrations

import "embed"

// FS embeds all versioned SQL migration files for tests and tooling.
//
//go:embed *.sql
var FS embed.FS
