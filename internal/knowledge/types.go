// Package knowledge has everything about knowledge files that needs neither the
// database nor the network: the guard against secrets, the zip format, reversible
// changes and the tidy engine. Every input is untrusted: a zip, a file, an AI answer.
package knowledge

import (
	"io"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/knowindex"
)

const (
	MaxText     = 1 << 20 // text of one document that is shown at one time or tidied
	maxTidyDocs = 2000
	// StatPaths is how many places one question to a machine names.
	StatPaths = 2000
)

// Source is one folder or file of knowledge with its place in the overview.
type Source struct {
	Path  string `json:"path"`
	About string `json:"about"`
	Title string `json:"title,omitempty"`
	Group string `json:"group,omitempty"`
	First bool   `json:"first,omitempty"`
}

// Kinds of a source.
const (
	KindDirectory = "directory"
	KindFile      = "file"
)

// Reasons why a file is left out or refused.
const (
	ReasonSecretName    = "secret_name"
	ReasonSecretContent = "secret_content"
	ReasonType          = "type"
	ReasonTooLarge      = "too_large"
	ReasonLink          = "link"
	ReasonHidden        = "hidden"
	ReasonInstructions  = "agent_instructions"
	ReasonOutside       = "outside"
	ReasonUnreadable    = "unreadable"
	ReasonUnsafePath    = "unsafe_path"
	ReasonOtherMachine  = "other_machine"
	ReasonUnsearchable  = "unsearchable" // a search for secrets could not come to its end
	ReasonTooDeep       = "too_deep"     // folders in folders
)

// Excluded is a file that was left out. Detail names the pattern and the line, never
// the secret.
type Excluded struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
}

// Doc describes one file. Title is the first heading of a text. Unscanned says that the
// content could not be searched for secrets.
type Doc struct {
	Path      string `json:"path"`
	Title     string `json:"title,omitempty"`
	Bytes     int64  `json:"bytes"`
	SHA256    string `json:"sha256,omitempty"`
	Unscanned bool   `json:"unscanned,omitempty"`
}

// Format and Version of a knowledge package.
const (
	Format       = "agent-mission-control-knowledge"
	Version      = 1
	ManifestName = "manifest.json"
)

// Manifest is manifest.json of a package.
type Manifest struct {
	Format     string           `json:"format"`
	Version    int              `json:"version"`
	ExportedAt time.Time        `json:"exported_at"`
	Workspace  string           `json:"workspace"`
	Sources    []ManifestSource `json:"sources"`
	Excluded   []Excluded       `json:"excluded"`
	// ExcludedMore is how many others were left out that Excluded has no room for.
	ExcludedMore int `json:"excluded_more,omitempty"`
}

// ManifestSource is one source of a package. Its Path is only the base name it had: the
// folders of a person are not part of a package.
type ManifestSource struct {
	Key     string `json:"key"`
	Kind    string `json:"kind"`  // directory or file
	Scope   string `json:"scope"` // workspace or project
	Project string `json:"project,omitempty"`
	Source
	Files []Doc `json:"files"` // paths below the source
}

// Package is a zip that was read and checked.
type Package struct {
	Manifest *Manifest // nil: a plain zip
	Files    []PackedFile
	Excluded []Excluded
}

// PackedFile is one file of a package. Path is that in the zip, so with a manifest it
// is files/<key>/<path>; Doc.Path is the path below the source.
type PackedFile struct {
	Path string
	Doc
	Data []byte                        // of a package in memory
	Open func() (io.ReadCloser, error) `json:"-"` // of any other
}

// Write is a new or replaced file. Its content is Data, or what Open gives if that is there.
type Write struct {
	Path string                        `json:"path"`
	Data []byte                        `json:"data"`
	Open func() (io.ReadCloser, error) `json:"-"`
	// Bytes and SHA256 describe what Open gives.
	Bytes  int64  `json:"-"`
	SHA256 string `json:"-"`
	// Expect is the SHA-256 of what is there now. Nil: nothing is there.
	Expect *string `json:"expect"`
}

// Delete removes a file with this SHA-256.
type Delete struct {
	Path   string `json:"path"`
	Expect string `json:"expect"`
}

// Change is one reversible change of files below one folder.
type Change struct {
	ID      uuid.UUID `json:"id"`
	Folder  string    `json:"folder"`
	Writes  []Write   `json:"writes"`
	Deletes []Delete  `json:"deletes"`
}

// TextFile is a document as text, for the tidy engine.
type TextFile struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

// TidyPlan is what the AI answers. It only plans; ApplyTidy moves the text.
type TidyPlan struct {
	Summary    string     `json:"summary"`
	Source     TidySource `json:"source"`
	Operations []TidyOp   `json:"operations"`
	Documents  []TidyDoc  `json:"documents"`
}

// TidySource describes the whole source.
type TidySource struct {
	Title string `json:"title"`
	About string `json:"about"`
	Group string `json:"group"`
}

// Kinds of TidyOp.
const (
	TidyMove  = "move"
	TidyMerge = "merge"
	TidySplit = "split"
)

// TidyOp moves, merges or splits documents.
type TidyOp struct {
	Kind string       `json:"kind"`
	From []string     `json:"from"`
	To   []TidyTarget `json:"to"`
	Why  string       `json:"why"`
}

// TidyTarget is a document that an operation writes. Lines counts from 1, both ends
// included, and is used by a split only.
type TidyTarget struct {
	Path  string `json:"path"`
	Title string `json:"title,omitempty"`
	Lines [2]int `json:"lines,omitzero"`
}

// TidyDoc describes one document of the result.
type TidyDoc struct {
	Path  string `json:"path"`
	Title string `json:"title"`
	About string `json:"about"`
	Group string `json:"group"`
}

// Actions of a FileChange.
const (
	ActionCreate = "create"
	ActionModify = "modify"
	ActionDelete = "delete"
	ActionRename = "rename"
)

// FileChange shows one change to a person. Before is the old path of a rename.
type FileChange struct {
	Path      string  `json:"path"`
	Before    *string `json:"before"`
	Action    string  `json:"action"`
	Diff      string  `json:"diff"`
	Truncated bool    `json:"truncated"`
}

// TidyResult is the change that a plan leads to.
type TidyResult struct {
	Writes  []Write      `json:"writes"`
	Deletes []Delete     `json:"deletes"`
	Changes []FileChange `json:"changes"`
	// Documents and Source are the descriptions of the plan after the checks.
	Documents []TidyDoc  `json:"documents"`
	Source    TidySource `json:"source"`
}

// Operations of the collector command "knowledge".
const (
	OpCheck   = "check"
	OpList    = "list"
	OpRead    = "read"
	OpCollect = "collect"
	OpStat    = "stat"
	OpApply   = "apply"
	OpUndo    = "undo"
	OpSearch  = "search"
	OpToc     = "toc"
)

// Request is the field "knowledge" of a collector command.
type Request struct {
	Op       string          `json:"op"`
	Paths    []string        `json:"paths,omitempty"`   // check: absolute; stat: below Folder
	Path     string          `json:"path,omitempty"`    // list, read; toc and search: only below it
	Sources  []CollectSource `json:"sources,omitempty"` // collect; list: those that Path lies in
	TextOnly bool            `json:"text_only,omitempty"`
	Folder   string          `json:"folder,omitempty"`    // stat, apply
	ChangeID *uuid.UUID      `json:"change_id,omitempty"` // apply, undo
	Offset   int             `json:"offset,omitempty"`    // list: entries to pass over
	Query    string          `json:"query,omitempty"`     // search
	Cursor   string          `json:"cursor,omitempty"`    // search, toc: next of the answer before
	Limit    int             `json:"limit,omitempty"`     // search, toc
	// Lines or FromLine: a read of a part, out of Sources. Search and toc need Sources too.
	FromLine   int64 `json:"from_line,omitempty"`
	FromOffset int64 `json:"from_offset,omitempty"`
	Lines      int64 `json:"lines,omitempty"`
}

// CollectSource is a source to pack. Its Path is absolute.
type CollectSource struct {
	Key     string `json:"key"`
	Scope   string `json:"scope"`
	Project string `json:"project,omitempty"`
	Source
}

// Answer is the field "knowledge" of the acknowledgement. Only the field of the
// operation is set.
type Answer struct {
	Checks  []Check        `json:"checks,omitempty"`
	List    *ListAnswer    `json:"list,omitempty"`
	Read    *ReadAnswer    `json:"read,omitempty"`
	Collect *CollectAnswer `json:"collect,omitempty"`
	Stat    *StatAnswer    `json:"stat,omitempty"`
	Apply   *ApplyAnswer   `json:"apply,omitempty"`
	Undo    *UndoAnswer    `json:"undo,omitempty"`

	Search *knowindex.SearchResult `json:"search,omitempty"`
	Toc    *knowindex.TocResult    `json:"toc,omitempty"`
}

// States of a Check.
const (
	CheckOK         = "ok"
	CheckMissing    = "missing"
	CheckOutside    = "outside"
	CheckEmpty      = "empty"
	CheckSecret     = "secret"
	CheckUnreadable = "unreadable"
)

// Check is the state of one source on the machine.
type Check struct {
	Path      string  `json:"path"`
	Status    string  `json:"status"`
	Kind      *string `json:"kind"` // directory, file or unknown
	Documents int     `json:"documents"`
	Bytes     int64   `json:"bytes"`
	Index     *string `json:"index"` // the document that serves as table of contents
	Outline   []Doc   `json:"outline"`
	Truncated bool    `json:"truncated"`
	Reason    string  `json:"reason,omitempty"`
	// Unsearched counts the documents that were not searched for secrets to their end, or not
	// at all, as a PDF. Searching: some of them only wait for their turn.
	Unsearched int  `json:"unsearched,omitempty"`
	Searching  bool `json:"searching,omitempty"`
}

// ListAnswer is one folder.
type ListAnswer struct {
	Path      string  `json:"path"`
	Entries   []Entry `json:"entries"`
	Truncated bool    `json:"truncated"`
	Next      int     `json:"next,omitempty"` // the offset of the entries that are left
}

// Entry is one name in a folder. Excluded is the reason why it cannot be read.
type Entry struct {
	Name     string  `json:"name"`
	Path     string  `json:"path"`
	Kind     string  `json:"kind"`
	Bytes    int64   `json:"bytes"`
	Title    string  `json:"title"`
	Excluded *string `json:"excluded"`
	// As in Check.
	Unsearched bool `json:"unsearched"`
	Searching  bool `json:"searching"`
}

// ReadAnswer is one document. Text is nil if it has none or must not be shown.
type ReadAnswer struct {
	Path      string    `json:"path"`
	Name      string    `json:"name"`
	Bytes     int64     `json:"bytes"`
	SHA256    string    `json:"sha256,omitempty"`
	Mime      string    `json:"mime"`
	Text      *string   `json:"text"`
	Truncated bool      `json:"truncated"`
	Excluded  *Excluded `json:"excluded"`
	// Of a part only. Without NextLine it is the end. Pending: the file is not indexed yet.
	FromLine   int64 `json:"from_line,omitempty"`
	FromOffset int64 `json:"from_offset,omitempty"`
	NextLine   int64 `json:"next_line,omitempty"`
	NextOffset int64 `json:"next_offset,omitempty"`
	TotalLines int64 `json:"total_lines,omitempty"`
	Pending    bool  `json:"pending,omitempty"`
}

// CollectAnswer says what the bundle holds.
type CollectAnswer struct {
	Files    int        `json:"files"`
	Bytes    int64      `json:"bytes"`
	Excluded []Excluded `json:"excluded"`
	// ExcludedTotal is more than the length of Excluded if only the first are here. The
	// manifest of the bundle has them all.
	ExcludedTotal int `json:"excluded_total,omitempty"`
}

// ShownExcluded is how many an answer names itself.
const ShownExcluded = 1000

// StatAnswer says what is at places that a change would write.
type StatAnswer struct {
	Folder string     `json:"folder"`
	Files  []FileStat `json:"files"`
}

// FileStat has no SHA256 if nothing is there, and Refused if it must not be written.
type FileStat struct {
	Path    string  `json:"path"`
	SHA256  *string `json:"sha256"`
	Refused *string `json:"refused"`
}

// ApplyAnswer counts the files of a change.
type ApplyAnswer struct {
	Created  int `json:"created"`
	Replaced int `json:"replaced"`
	Deleted  int `json:"deleted"`
}

// UndoAnswer counts the files that an undo brought back or took away.
type UndoAnswer struct {
	Restored int `json:"restored"`
	Removed  int `json:"removed"`
}
