package redact

import _ "embed"

// Rules is the source of the patterns of this package. Whoever keeps a result of them keeps a
// hash of this too, and so notices when they change.
//
//go:embed redact.go
var Rules string
