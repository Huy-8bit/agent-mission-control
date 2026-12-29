// Package plugin reads and checks plugins that other people wrote. A plugin is a folder in
// the format of a Claude Code plugin with exactly one MCP server on stdin and stdout; what
// Mission Control needs beside that is in plugin.json at metadata.missionControl. The
// package only reads, checks and unpacks: it starts nothing and approves nothing.
package plugin

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
)

// Limits of one plugin.
const (
	MaxZip   = 32 << 20
	MaxTotal = 100 << 20
	MaxFiles = 2000
)

// Schema is the version of metadata.missionControl that this program knows.
const Schema = 1

const (
	ManifestFile = ".claude-plugin/plugin.json"
	ServerFile   = ".mcp.json"
)

// Codes of an Issue.
const (
	NotAZip              = "not_a_zip"
	TooLarge             = "too_large"
	TooManyFiles         = "too_many_files"
	ZipBomb              = "zip_bomb"
	Encrypted            = "encrypted"
	UnsafePath           = "unsafe_path"
	Link                 = "link"
	DuplicateName        = "duplicate_name"
	SecretFile           = "secret_file"
	ManifestMissing      = "manifest_missing"
	ManifestInvalid      = "manifest_invalid"
	FieldInvalid         = "field_invalid"
	ToolInvalid          = "tool_invalid"
	ServerInvalid        = "server_invalid"
	CommandNotAllowed    = "command_not_allowed"
	SecretInArgs         = "secret_in_args"
	SecretNotSensitive   = "secret_not_sensitive"
	UnknownConfigKey     = "unknown_config_key"
	UnsupportedComponent = "unsupported_component"
	SkillInvalid         = "skill_invalid"
)

// Issue is one thing that the author or the person must put right.
type Issue struct {
	Code    string `json:"code"`
	Path    string `json:"path"` // the file or field; empty: the whole plugin
	Message string `json:"message"`
}

func (i Issue) Error() string {
	if i.Path == "" {
		return i.Message
	}
	return i.Path + ": " + i.Message
}

// Types of a ConfigField.
const (
	TypeString    = "string"
	TypeNumber    = "number"
	TypeBoolean   = "boolean"
	TypeDirectory = "directory"
	TypeFile      = "file"
)

// ConfigField is one entry of userConfig.
type ConfigField struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Required    bool     `json:"required"`
	Sensitive   bool     `json:"sensitive"`
	Default     any      `json:"default,omitempty"` // string, float64, bool or nil
	Options     []string `json:"options,omitempty"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
}

// Tool is a tool that the author declares. ReadOnly is his word and is not checked.
type Tool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	ReadOnly    bool   `json:"read_only"`
}

// Values of Permissions.Files.
const (
	FilesNone  = "none"
	FilesRead  = "read"
	FilesWrite = "write"
)

// Permissions tell the person what the plugin does. They are no sandbox.
type Permissions struct {
	Files    string `json:"files"`
	Commands bool   `json:"commands"`
	Reason   string `json:"reason"`
}

// Server is the MCP server as the author wrote it, with its placeholders.
type Server struct {
	Name    string            `json:"name"`
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	// External names the config field with a program outside the plugin that runs the
	// server. The digest does not cover that program.
	External string `json:"external"`
}

// Manifest is what plugin.json and .mcp.json say together, checked.
type Manifest struct {
	Name        string        `json:"name"`
	DisplayName string        `json:"display_name,omitempty"`
	Version     string        `json:"version"`
	Description string        `json:"description"`
	Author      string        `json:"author,omitempty"`
	Homepage    string        `json:"homepage,omitempty"`
	License     string        `json:"license,omitempty"`
	Hosts       []string      `json:"hosts"` // nil: the author does not say
	UserConfig  []ConfigField `json:"user_config"`
	Tools       []Tool        `json:"tools"`
	Permissions Permissions   `json:"permissions"`
	Server      Server        `json:"server"` // no command: a skill
	Skills      []Skill       `json:"skills,omitempty"`
	Docs        []string      `json:"docs,omitempty"` // paths of its documents
}

// Field returns the config field with this name, or nil.
func (m *Manifest) Field(name string) *ConfigField {
	for i := range m.UserConfig {
		if m.UserConfig[i].Name == name {
			return &m.UserConfig[i]
		}
	}
	return nil
}

type Status string

const (
	NeedsConfig Status = "NEEDS_CONFIG" // a required value is missing
	Pending     Status = "PENDING"      // waits for the person
	Approved    Status = "APPROVED"
	Changed     Status = "CHANGED" // the files are not the approved ones
)

// Installed is a plugin as the collector reports it. It never holds the value of a secret.
type Installed struct {
	ID               uuid.UUID      `json:"id"`
	Key              string         `json:"key"`
	Name             string         `json:"name"`
	Version          string         `json:"version"`
	Digest           string         `json:"digest"`
	Status           Status         `json:"status"`
	Reason           string         `json:"reason,omitempty"`
	Config           map[string]any `json:"config"`
	SecretsSet       []string       `json:"secrets_set"`
	Allow            []string       `json:"allow"`
	Manifest         *Manifest      `json:"manifest"`
	ApprovedManifest *Manifest      `json:"approved_manifest"`
	ApprovedAt       *time.Time     `json:"approved_at"`
}

// Operations of a Command.
const (
	OpList      = "list"
	OpScan      = "scan" // look at the plugin folder, then list
	OpDocs      = "docs"
	OpImport    = "import"
	OpChoose    = "choose"
	OpCopy      = "copy"
	OpConfigure = "configure"
	OpApprove   = "approve"
	OpTest      = "test"
	OpRemove    = "remove"
)

// Command is what the server asks of a collector. Secrets can be in it, so it is never
// logged and never stored.
type Command struct {
	Op string `json:"op"`
	// ID is the plugin. For a new one, in import, choose and copy, the server chooses it.
	ID uuid.UUID `json:"id,omitzero"`
	// From is for copy the installed plugin whose files the new one gets.
	From uuid.UUID `json:"from,omitzero"`
	// Replace says for import and choose that ID exists and gets a new version.
	Replace bool   `json:"replace,omitempty"`
	Key     string `json:"key,omitempty"` // configure: empty keeps it; copy: that of the new one
	// Digest is for import that of the zip (SHA-256 of its bytes), for approve that of the
	// plugin that the person saw.
	Digest string `json:"digest,omitempty"`
	// Config replaces the configuration. nil keeps it.
	Config map[string]any `json:"config,omitzero"`
	// Secrets change only the named ones. A nil value removes one.
	Secrets  Secrets  `json:"secrets,omitempty"`
	Allow    []string `json:"allow,omitempty"` // approve
	Language string   `json:"language,omitempty"`
}

// Codes of an Ack that did not do what was asked.
const (
	CodeDeclined      = "declined"
	CodeDigestChanged = "digest_changed"
	CodeNoWindow      = "no_window"
	CodeNeedsConfig   = "needs_config"
	CodeNeedsApproval = "needs_approval"
	CodeKeyTaken      = "key_taken"
	CodeNameDiffers   = "name_differs"
	CodeInUse         = "in_use"
	CodeNotFound      = "not_found"
)

// Ack is the answer to a Command. Installed is always the full list.
type Ack struct {
	Installed []Installed `json:"installed"`
	Issues    []Issue     `json:"issues,omitempty"`
	Ignored   []string    `json:"ignored,omitempty"`
	Cancelled bool        `json:"cancelled,omitempty"`
	Code      string      `json:"code,omitempty"` // empty: done, or refused because of Issues
	// Tools are the names that the server offered in a test, Undeclared those that the
	// manifest does not have and Missing those that only the manifest has.
	Tools      []string `json:"tools,omitempty"`
	Undeclared []string `json:"undeclared,omitempty"`
	Missing    []string `json:"missing,omitempty"`
	TestError  string   `json:"test_error,omitempty"`
	Docs       []Doc    `json:"docs,omitempty"`
}

// Folder is what the collector found in the folder where people put plugins.
type Folder struct {
	Path      string    `json:"path"`
	ScannedAt time.Time `json:"scanned_at"`
	Error     string    `json:"error,omitempty"` // the folder cannot be read
	Found     []Found   `json:"found"`
	Problems  []Problem `json:"problems"`
	Skipped   []string  `json:"skipped"` // folders that are no plugin and no skill
}

// Found is a plugin or skill in the folder that is installed as it is there.
type Found struct {
	Folder string `json:"folder"`
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

// Problem says why a folder was not taken.
type Problem struct {
	Folder string  `json:"folder"`
	Name   string  `json:"name,omitempty"`
	Issues []Issue `json:"issues"`
}

// Secrets are changes of secrets by name. Printing or logging them shows only the names.
type Secrets map[string]*string

func (s Secrets) names() []string { return sortedKeys(s) }

func (s Secrets) String() string             { return fmt.Sprintf("secrets %q", s.names()) }
func (s Secrets) Format(f fmt.State, _ rune) { fmt.Fprint(f, s.String()) }
func (s Secrets) LogValue() slog.Value       { return slog.StringValue(s.String()) }

// Env are environment variables, which can hold secrets. Printing or logging them shows
// only the names.
type Env map[string]string

// List has the form NAME=value for a process, sorted. It holds the secrets.
func (e Env) List() (out []string) {
	for _, k := range sortedKeys(e) {
		out = append(out, k+"="+e[k])
	}
	return out
}

func (e Env) String() string             { return fmt.Sprintf("env %q", sortedKeys(e)) }
func (e Env) Format(f fmt.State, _ rune) { fmt.Fprint(f, e.String()) }
func (e Env) LogValue() slog.Value       { return slog.StringValue(e.String()) }

// Grant is what a person agreed to. It holds only for the same files, the same
// configuration and the same tools without a question. The configuration belongs to it
// because a changed address would send a saved secret to another place.
type Grant struct {
	Digest       string    `json:"digest"`
	ConfigSHA256 string    `json:"config_sha256"`
	Allow        []string  `json:"allow"`
	At           time.Time `json:"at"`
}

// NewGrant makes the grant for a plugin as the person saw it.
func NewGrant(digest string, config map[string]any, allow []string, at time.Time) (*Grant, error) {
	sum, err := ConfigHash(config)
	if err != nil {
		return nil, err
	}
	return &Grant{Digest: digest, ConfigSHA256: sum, Allow: sortedSet(allow), At: at.UTC()}, nil
}

// Covers says whether the person agreed to exactly this. A nil grant covers nothing.
func (g *Grant) Covers(digest string, config map[string]any, allow []string) bool {
	if g == nil || digest == "" || g.Digest != digest {
		return false
	}
	sum, err := ConfigHash(config)
	if err != nil || sum != g.ConfigSHA256 {
		return false
	}
	a, b := sortedSet(g.Allow), sortedSet(allow)
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
