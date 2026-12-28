package knowledge

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io"
	"sync"

	"missioncontrol/internal/extract"
	"missioncontrol/internal/redact"
)

// ruleFiles decide what the search for secrets finds. A test compares them with the package.
var ruleFiles = []string{"paths.go", "scan.go", "secrets.go"}

//go:embed paths.go scan.go secrets.go
var ruleSource embed.FS

// RulesVersion names the rules of the search for secrets, with those of the packages it is
// built on. It is a hash of their source, so nobody has to remember to raise a number: a
// verdict that is kept with another version does not count.
var RulesVersion = sync.OnceValue(func() string {
	h := sha256.New()
	for _, name := range ruleFiles {
		b, err := ruleSource.ReadFile(name)
		if err != nil {
			panic(err)
		}
		h.Write(b)
	}
	_, _ = io.WriteString(h, extract.Rules+redact.Rules)
	return hex.EncodeToString(h.Sum(nil)[:16])
})
