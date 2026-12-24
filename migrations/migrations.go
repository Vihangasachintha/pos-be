package migrations

import "embed"

// Files holds the forward migration sequence.
//
//go:embed *.sql
var Files embed.FS
