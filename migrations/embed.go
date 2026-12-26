// Package migrations embeds the SQL files. Files are applied in name order and are
// never edited after a release; the migrator checks their hash.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
