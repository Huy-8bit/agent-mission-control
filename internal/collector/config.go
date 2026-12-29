// Package collector is the per-machine daemon: it runs provider adapters, buffers
// normalized events on disk, delivers them, and starts managed runs if the local
// configuration allows it. It does not know any provider by name.
package collector

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/ipc"
	"missioncontrol/internal/redact"
)

const defaultSpoolBytes = 256 << 20

// Config is collector.json. It holds a token, so the file mode is 0600.
type Config struct {
	ServerURL     string                     `json:"server_url"`
	Token         string                     `json:"token"`
	MachineID     uuid.UUID                  `json:"machine_id"`
	Capture       string                     `json:"capture"` // metadata or standard
	ExcludePaths  []string                   `json:"exclude_paths"`
	IncludePaths  []string                   `json:"include_paths"`
	Providers     map[string]json.RawMessage `json:"providers"`
	Redact        []string                   `json:"redact_patterns"`
	SpoolMaxBytes int64                      `json:"spool_max_bytes"`
	Execution     Execution                  `json:"execution"`
	Power         PowerConfig                `json:"power"`
	// AMCPath is the "amc" binary for the hooks of managed runs. Empty: next to the
	// collector, then PATH.
	AMCPath string `json:"amc_path,omitempty"`
	// PluginFolder is where people put plugins and skills. Empty: "plugins" in the folder of
	// Mission Control, or beside this file.
	PluginFolder string `json:"plugin_folder,omitempty"`
}

// Execution is the local policy for managed runs. The server cannot change it: only a
// person at this machine can, with "allow" or in the folder window (see chooseDirectory).
type Execution struct {
	Enabled       bool     `json:"enabled"`
	AllowedRoots  []string `json:"allowed_roots"`
	MaxConcurrent int      `json:"max_concurrent"`
}

// ConfigPath returns the path from the flag, the environment or the default.
func ConfigPath(flag string) (string, error) {
	if flag != "" {
		return filepath.Abs(flag)
	}
	if p := os.Getenv(ipc.EnvConfig); p != "" {
		return filepath.Abs(p)
	}
	b, err := ipc.BaseDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(b, "collector.json"), nil
}

// LoadConfig reads the file, fills defaults and creates the machine ID on first use.
func LoadConfig(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if st, err := os.Stat(path); err == nil && st.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(path, 0o600); err != nil {
			return c, fmt.Errorf("%s holds a token and is readable by others: %w", path, err)
		}
	}
	if c.MachineID == uuid.Nil {
		c.MachineID = uuid.New()
		if err := SaveConfig(path, c); err != nil {
			return c, err
		}
	}
	return c, c.normalize()
}

// SaveConfig writes the file for this user only.
func SaveConfig(path string, c Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return ipc.WriteFileAtomic(path, append(b, '\n'), 0o600)
}

// DefaultConfig is what "init" writes.
func DefaultConfig() Config {
	return Config{
		MachineID: uuid.New(), Capture: "standard", ExcludePaths: []string{}, IncludePaths: []string{},
		Providers: map[string]json.RawMessage{}, Redact: []string{}, SpoolMaxBytes: defaultSpoolBytes,
		Execution: Execution{AllowedRoots: []string{}, MaxConcurrent: 2},
	}
}

func (c *Config) normalize() error {
	if c.Capture == "" {
		c.Capture = "standard"
	}
	if c.Capture != "standard" && c.Capture != redact.Metadata {
		return fmt.Errorf("capture must be metadata or standard, not %q", c.Capture)
	}
	if c.SpoolMaxBytes == 0 {
		c.SpoolMaxBytes = defaultSpoolBytes
	}
	if c.SpoolMaxBytes < 64<<10 {
		return errors.New("spool_max_bytes must be at least 65536")
	}
	if c.Execution.MaxConcurrent <= 0 {
		c.Execution.MaxConcurrent = 2
	}
	u, err := url.Parse(c.ServerURL)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("server_url must be an http or https URL, not %q", c.ServerURL)
	}
	if u.User != nil {
		return errors.New("server_url must not contain credentials")
	}
	c.ServerURL = strings.TrimRight(c.ServerURL, "/")
	if c.PluginFolder != "" {
		if c.PluginFolder, err = expand(c.PluginFolder); err != nil {
			return err
		}
	}
	for _, l := range [][]string{c.ExcludePaths, c.IncludePaths, c.Execution.AllowedRoots} {
		for i, p := range l {
			if l[i], err = expand(p); err != nil {
				return err
			}
		}
	}
	return nil
}

func expand(p string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		p = filepath.Join(home, p[1:])
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("path %q in the configuration must be absolute", p)
	}
	return filepath.Clean(p), nil
}
