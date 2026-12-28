package codex

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
)

// policyFile is a file with which the administrator of a machine sets up Codex. Its
// settings go before the command line, so one that touches the approvals, the sandbox or
// the trust in a project could take away the limits of a managed run.
type policyFile struct {
	path  string
	words []string // the file matters if it has one of them
}

func policyFiles() (out []policyFile) {
	if runtime.GOOS == "windows" {
		return nil
	}
	out = []policyFile{
		{"/etc/codex/managed_config.toml", []string{"approval", "sandbox", "permission", "trust_level"}},
		{"/etc/codex/requirements.toml", []string{"allowed_approval"}},
	}
	if runtime.GOOS == "darwin" {
		dirs := []string{"/Library/Managed Preferences"}
		if u, err := user.Current(); err == nil {
			dirs = append(dirs, filepath.Join(dirs[0], u.Username))
		}
		for _, d := range dirs {
			out = append(out, policyFile{filepath.Join(d, "com.openai.codex.plist"), []string{"config_toml_base64"}})
		}
	}
	return out
}

func (a *Adapter) checkPolicy() error {
	for _, f := range a.managed {
		b, err := os.ReadFile(f.path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("cannot check what the administrator set for Codex: %w", err)
		}
		for _, w := range f.words {
			if bytes.Contains(bytes.ToLower(b), []byte(w)) {
				return fmt.Errorf("the administrator of this machine sets the approvals, the sandbox or trusted projects of Codex in %s, and that goes before the limits of a managed run", f.path)
			}
		}
	}
	return nil
}
