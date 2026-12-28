package knowledge

import (
	"archive/zip"
	"bytes"
	gocontext "context"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
)

// A package has no limit on its size or the size of a file: nothing of it is in memory as a
// whole, and whoever keeps it looks at the free space of the disk. What is limited is the
// list of its names, which is in memory.
const (
	maxEntries   = 1_000_000
	maxDirectory = 128 << 20
	// A text rarely shrinks to less than a hundredth. Small files may.
	maxRatio  = 200
	ratioFrom = 1 << 20
)

// maxManifest bounds the manifest of a zip with n files, without the list of what was left out.
func maxManifest(n int) int64 { return min(8<<20+4<<10*int64(n), 512<<20) }

// That list has nothing to do with the number of files, so it has bounds of its own. What does
// not fit is only counted. Variables for tests.
var (
	maxRows           = 1_000_000
	maxRowBytes int64 = 256 << 20
)

var keyName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Work is what a caller adds to long work on files. All of it may be missing.
type Work struct {
	Own      func(text string) int        // see ScanOwn
	Progress func(files int, bytes int64) // is told what is done so far; it must be fast
	Begin    func(bytes int64)            // is told by OpenZip how much there is to do
	// Left is told by WriteZipTo that a file of a source changed or went away after it was
	// chosen. The package is written without it. If Left is missing, that is an error.
	Left  func(source int, d Doc, why Excluded)
	files atomic.Int64
	bytes atomic.Int64
}

func (w *Work) own() func(string) int {
	if w == nil {
		return nil
	}
	return w.Own
}

func (w *Work) done(files int, n int64) {
	if w != nil && w.Progress != nil {
		w.Progress(int(w.files.Add(int64(files))), w.bytes.Add(n))
	}
}

// Did counts work that is done outside of this package.
func (w *Work) Did(files int, n int64) { w.done(files, n) }

// Reader counts what is read from r.
func (w *Work) Reader(r io.Reader) io.Reader { return through{r, w} }

type through struct {
	r io.Reader
	w *Work
}

func (c through) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.w.done(0, int64(n))
	return n, err
}

// packedFile is the content of a file that a checked zip holds. It can be copied as it is.
type packedFile struct {
	io.ReadCloser
	zip *zip.File
	doc Doc
}

func opener(f *zip.File, d Doc) func() (io.ReadCloser, error) {
	return func() (io.ReadCloser, error) {
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		return &packedFile{r, f, d}, nil
	}
}

// copyRaw puts a file of another zip into z without unpacking it.
func copyRaw(ctx gocontext.Context, z *zip.Writer, name string, f *zip.File, work *Work) error {
	h := &zip.FileHeader{Name: name, Method: f.Method, CRC32: f.CRC32, CompressedSize64: f.CompressedSize64, UncompressedSize64: f.UncompressedSize64, Modified: f.Modified}
	h.SetModTime(f.Modified) // CreateRaw takes the header as it is
	if !ascii(name) {
		h.Flags = 0x800 // the name is UTF-8
	}
	to, err := z.CreateRaw(h)
	if err != nil {
		return err
	}
	from, err := f.OpenRaw()
	if err != nil {
		return err
	}
	if _, err = io.Copy(to, reading{ctx, from}); err == nil {
		work.done(0, int64(f.UncompressedSize64))
	}
	return err
}

// add writes one file into z and searches it for secrets on the way, unless this program did
// that before with the same content. want is its hash, or empty.
func add(ctx gocontext.Context, z *zip.Writer, h *zip.FileHeader, rel, want string, r io.Reader, work *Work) (Inspected, error) {
	if p, ok := r.(*packedFile); ok && (want == "" || want == p.doc.SHA256) {
		return Inspected{Doc: p.doc}, copyRaw(ctx, z, h.Name, p.zip, work)
	}
	to, err := z.CreateHeader(h)
	if err != nil {
		return Inspected{}, err
	}
	return inspectTo(ctx, to, rel, want, r, work)
}

var errChanged = errors.New("the file changed while it was packed; try again")

// inspectTo copies a content and searches it on the way, as add does. After an error what is
// in to must not be used.
func inspectTo(ctx gocontext.Context, to io.Writer, rel, want string, r io.Reader, work *Work) (Inspected, error) {
	r = work.Reader(r)
	if known, ok := recall(rel, want); ok && want != "" && !known.bad {
		s := newSummer()
		if _, err := io.Copy(io.MultiWriter(to, s), reading{ctx, r}); err != nil {
			return Inspected{}, err
		}
		if s.sum() == want {
			return Inspected{Doc: Doc{Path: rel, Title: Title(rel, s.head), Bytes: s.n, SHA256: want, Unscanned: known.unscanned}}, nil
		}
		return Inspected{}, errChanged
	}
	x, err := InspectReader(ctx, rel, io.TeeReader(r, to), 0, nil)
	if err == nil && !x.Bad && want != "" && x.SHA256 != want {
		err = errChanged
	}
	return x, err
}

// WriteZip writes a package. open gives the content of a file of a source. Size and hash
// go into the manifest; if m has a hash already, the content must still have it.
func WriteZip(w io.Writer, m Manifest, open func(source int, path string) (io.ReadCloser, error)) error {
	return WriteZipTo(gocontext.Background(), w, m, open, nil)
}

// WriteZipTo is WriteZip for long work.
func WriteZipTo(ctx gocontext.Context, w io.Writer, m Manifest, open func(source int, path string) (io.ReadCloser, error), work *Work) error {
	m.Format, m.Version, m.ExportedAt = Format, Version, m.ExportedAt.UTC()
	if m.Excluded == nil {
		m.Excluded = []Excluded{}
	}
	m.Sources = slices.Clone(m.Sources)
	m.Excluded = append(slices.Clone(m.Excluded), m.HideSecrets(nil)...)
	z := newZip(w)
	seen, n := newPathSet(), 0
	gone := map[*Doc]bool{}
	left := func(i int, d *Doc, reason, detail string) {
		at := m.Sources[i].Path
		if m.Sources[i].Kind != KindFile {
			at += "/" + d.Path
		}
		why := Excluded{Path: at, Reason: reason, Detail: detail}
		gone[d], m.Excluded = true, append(m.Excluded, why)
		work.Left(i, *d, why)
	}
	for i := range m.Sources {
		s := &m.Sources[i]
		s.Files = append([]Doc{}, s.Files...)
		if err := s.check(); err != nil {
			return err
		}
		for j := range s.Files {
			d := &s.Files[j]
			if _, err := CleanPath(d.Path); err != nil {
				return err
			}
			if x := Allowed(d.Path); x != nil {
				return fmt.Errorf("%s must not be in a package: %s", quote(d.Path), x.Reason)
			}
			name := "files/" + s.Key + "/" + d.Path
			if err := seen.add(name); err != nil {
				return err
			}
			if n++; n >= maxEntries {
				return tooMany()
			}
			h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: m.ExportedAt}
			r, err := open(i, d.Path)
			var x Inspected
			switch {
			case err != nil && work.leaves() && ctx.Err() == nil:
				left(i, d, ReasonUnreadable, goneMeanwhile)
				continue
			case err != nil:
				return fmt.Errorf("%s: %w", quote(d.Path), err)
			case work.leaves():
				var why *Excluded
				x, why, err = addWhole(ctx, z, h, d.Path, d.SHA256, r, work)
				if why != nil {
					left(i, d, why.Reason, why.Detail)
				}
			default:
				x, err = add(ctx, z, h, d.Path, d.SHA256, r, work)
			}
			r.Close()
			if err != nil {
				return fmt.Errorf("%s: %w", quote(d.Path), err)
			}
			if gone[d] {
				continue
			}
			if x.Bad {
				return fmt.Errorf("%s must not be in a package: %s", quote(d.Path), x.Detail)
			}
			if d.Title == "" {
				d.Title = x.Title
			}
			d.Bytes, d.SHA256, d.Unscanned = x.Bytes, x.SHA256, x.Unscanned
			work.done(1, 0)
		}
		files := make([]Doc, 0, len(s.Files))
		for j := range s.Files {
			if !gone[&s.Files[j]] {
				files = append(files, s.Files[j])
			}
		}
		s.Files = files
	}
	f, err := z.CreateHeader(&zip.FileHeader{Name: ManifestName, Method: zip.Deflate, Modified: m.ExportedAt})
	if err != nil {
		return err
	}
	if err := m.write(f, n+1); err != nil {
		return err
	}
	return z.Close()
}

func tooMany() error {
	return fmt.Errorf("one zip can hold at most %d files; add a folder of this size as a source on its machine instead", maxEntries)
}

// HideSecrets blanks the descriptions that hold a secret and says which ones. more is
// another check, or nil.
func (m *Manifest) HideSecrets(more func(string) (string, bool)) (out []Excluded) {
	bad := func(s string) (string, bool) {
		why, bad := SecretContent("text.md", []byte(s))
		if !bad && more != nil {
			why, bad = more(s)
		}
		return why, bad
	}
	hide := func(at, field string, s *string) {
		if why, bad := bad(*s); *s != "" && bad {
			*s = ""
			out = append(out, Excluded{Path: at, Reason: ReasonSecretContent, Detail: field + ": " + why})
		}
	}
	hide("manifest", "workspace", &m.Workspace)
	for i := range m.Sources {
		s := &m.Sources[i]
		if why, bad := bad(s.Path); bad {
			s.Path = s.Key
			out = append(out, Excluded{Path: s.Key, Reason: ReasonSecretContent, Detail: "name: " + why})
		}
		hide(s.Path, "about", &s.About)
		hide(s.Path, "title", &s.Title)
		hide(s.Path, "group", &s.Group)
		hide(s.Path, "project", &s.Project)
	}
	return out
}

func (s *ManifestSource) check() error {
	switch {
	case !keyName.MatchString(s.Key):
		return fmt.Errorf("the source key %s is not valid", quote(s.Key))
	case s.Kind != KindDirectory && s.Kind != KindFile, s.Kind == KindFile && len(s.Files) > 1:
		return fmt.Errorf("the source %s is not valid", s.Key)
	case s.Scope != "workspace" && s.Scope != "project":
		return fmt.Errorf("the source %s has no valid scope", s.Key)
	case len(s.About) > 20_000 || len(s.Title) > 2000 || len(s.Group) > 2000 || len(s.Project) > 2000:
		return fmt.Errorf("the description of the source %s is too long", s.Key)
	case strings.Contains(s.Path, "/"):
		return fmt.Errorf("the source %s has a path instead of a name", s.Key)
	}
	_, err := CleanPath(s.Path)
	return err
}

type entry struct {
	*zip.File
	name string
}

// openZip checks everything about a zip that can be known before a file is unpacked. folders
// are entries too.
func openZip(r io.ReaderAt, size int64) ([]entry, error) {
	if err := countEntries(r, size); err != nil {
		return nil, err
	}
	b := &budget{r: r}
	b.left.Store(maxDirectory + 1<<20)
	z, err := zip.NewReader(b, size)
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) { // the paths are checked below
		return nil, errors.New("this is not a readable zip file")
	}
	b.free.Store(true)
	if len(z.File) > maxEntries {
		return nil, tooMany()
	}
	seen, packed := newPathSet(), uint64(0)
	dirs := map[string]bool{}
	type span struct{ from, to int64 }
	spans := make([]span, 0, len(z.File))
	var out []entry
	for _, f := range z.File {
		name, dir := strings.CutSuffix(f.Name, "/")
		if _, err := CleanPath(name); err != nil {
			return nil, fmt.Errorf("the zip was refused: %w", err)
		}
		mode := f.Mode()
		switch {
		case f.Flags&0x1 != 0 || f.Flags&0x40 != 0 || f.Flags&0x2000 != 0:
			return nil, errors.New("the zip was refused: it is encrypted")
		case dir != mode.IsDir() || !dir && !mode.IsRegular():
			return nil, fmt.Errorf("the zip was refused: %s is a link or another special file", quote(name))
		case f.Method != zip.Store && f.Method != zip.Deflate:
			return nil, fmt.Errorf("the zip was refused: %s has an unknown compression", quote(name))
		}
		if dir {
			if f.UncompressedSize64 != 0 {
				return nil, fmt.Errorf("the zip was refused: the folder %s has content", quote(name))
			}
			dirs[PathKey(name)] = true
			continue
		}
		if err := seen.add(name); err != nil {
			return nil, fmt.Errorf("the zip was refused: %w", err)
		}
		// Files that share their bytes make a small zip unpack to anything.
		if f.CompressedSize64 > uint64(size) || packed+f.CompressedSize64 > uint64(size) {
			return nil, errors.New("the zip was refused: its files overlap")
		}
		packed += f.CompressedSize64
		at, err := f.DataOffset()
		if err != nil {
			return nil, fmt.Errorf("the zip was refused: %s cannot be read", quote(name))
		}
		spans = append(spans, span{at - localHeader - int64(len(f.Name)), at + int64(f.CompressedSize64)})
		if n := f.UncompressedSize64; n > ratioFrom && n/maxRatio > f.CompressedSize64 {
			return nil, fmt.Errorf("the zip was refused: %s unpacks to far more than its size", quote(name))
		}
		out = append(out, entry{f, name})
	}
	slices.SortFunc(spans, func(a, b span) int { return int(min(max(a.from-b.from, -1), 1)) })
	for i := 1; i < len(spans); i++ {
		if spans[i].from < spans[i-1].to {
			return nil, errors.New("the zip was refused: its files overlap")
		}
	}
	for d := range dirs {
		if seen.files[d] {
			return nil, fmt.Errorf("the zip was refused: %s is a file and a folder", quote(d))
		}
	}
	return out, nil
}

const localHeader = 30 // bytes before the name of an entry

// budget bounds what the library reads, and so keeps, before anyone can count it.
type budget struct {
	r    io.ReaderAt
	left atomic.Int64
	free atomic.Bool // the directory is read
}

func (b *budget) ReadAt(p []byte, off int64) (int, error) {
	if !b.free.Load() && b.left.Add(-int64(len(p))) < 0 {
		return 0, errors.New("the directory is too large")
	}
	return b.r.ReadAt(p, off)
}

// countEntries looks at what the end of the zip says about its directory, because the reader
// of the library keeps every entry before anyone can count them.
func countEntries(r io.ReaderAt, size int64) error {
	broken := errors.New("this is not a readable zip file")
	const end, end64, locator = 22, 56, 20
	tail := make([]byte, min(size, end+65535+locator))
	if len(tail) < end {
		return broken
	}
	if _, err := r.ReadAt(tail, size-int64(len(tail))); err != nil && !errors.Is(err, io.EOF) {
		return broken
	}
	at := -1
	for i := len(tail) - end; i >= 0; i-- {
		if binary.LittleEndian.Uint32(tail[i:]) == 0x06054b50 && i+end+int(binary.LittleEndian.Uint16(tail[i+20:])) <= len(tail) {
			at = i
			break
		}
	}
	if at < 0 {
		return broken
	}
	files, bytes, offset := uint64(binary.LittleEndian.Uint16(tail[at+10:])), uint64(binary.LittleEndian.Uint32(tail[at+12:])), binary.LittleEndian.Uint32(tail[at+16:])
	if files == 0xFFFF || bytes == 0xFFFFFFFF || offset == 0xFFFFFFFF { // the format for very large archives
		if at >= locator && binary.LittleEndian.Uint32(tail[at-locator:]) == 0x07064b50 {
			b, from := make([]byte, end64), int64(binary.LittleEndian.Uint64(tail[at-locator+8:]))
			if from < 0 || from > size-end64 {
				return broken
			}
			if _, err := r.ReadAt(b, from); err != nil || binary.LittleEndian.Uint32(b) != 0x06064b50 {
				return broken
			}
			files, bytes = binary.LittleEndian.Uint64(b[32:]), binary.LittleEndian.Uint64(b[40:])
		}
	}
	if files > maxEntries || bytes > maxDirectory {
		return tooMany()
	}
	return nil
}

// unpack opens one file and does not believe the size it declares.
func (e entry) unpack() (io.ReadCloser, error) {
	r, err := e.Open()
	if err != nil {
		return nil, fmt.Errorf("the zip was refused: %s cannot be read", quote(e.name))
	}
	return &exact{r, e.name, int64(e.UncompressedSize64)}, nil
}

type exact struct {
	io.ReadCloser
	name string
	left int64
}

func (x *exact) Read(p []byte) (int, error) {
	n, err := x.ReadCloser.Read(p)
	x.left -= int64(n)
	switch {
	case x.left < 0:
		return 0, fmt.Errorf("the zip was refused: %s is larger than it says", quote(x.name))
	case err != nil && (!errors.Is(err, io.EOF) || x.left > 0):
		return 0, fmt.Errorf("the zip was refused: %s is damaged", quote(x.name))
	}
	return n, err
}

// read unpacks a file that is small.
func (e entry) read(max int64) ([]byte, error) {
	if int64(e.UncompressedSize64) > max || int64(e.UncompressedSize64) < 0 {
		return nil, fmt.Errorf("the zip was refused: %s is larger than %d MB", quote(e.name), max>>20)
	}
	r, err := e.unpack()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

// inspect searches a file for secrets. want is the hash that it should have, or empty.
func (e entry) inspect(ctx gocontext.Context, rel, want string, work *Work) (Inspected, error) {
	r, err := e.unpack()
	if err != nil {
		return Inspected{}, err
	}
	defer r.Close()
	in := work.Reader(r)
	if known, ok := recall(rel, want); ok && want != "" && !known.bad && work.own() == nil {
		s := newSummer()
		if _, err := io.Copy(s, reading{ctx, in}); err != nil {
			return Inspected{}, err
		}
		return Inspected{Doc: Doc{Path: rel, Title: Title(rel, s.head), Bytes: s.n, SHA256: s.sum(), Unscanned: known.unscanned}}, nil
	}
	return InspectReader(ctx, rel, in, int64(e.UncompressedSize64), work.own())
}

// ReadZip is OpenZip for a package in memory. The files have their contents in Data.
func ReadZip(b []byte) (*Package, error) {
	p, err := OpenZip(gocontext.Background(), bytes.NewReader(b), int64(len(b)), nil)
	if err != nil {
		return nil, err
	}
	for i := range p.Files {
		if p.Files[i].Data, err = p.Files[i].Load(1 << 62); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// OpenZip checks a package or a plain zip. A zip that looks made to do harm is refused as a
// whole; a single file that must not come in is listed in Excluded. The files are read from r
// when somebody opens them, so r must stay as it is.
func OpenZip(ctx gocontext.Context, r io.ReaderAt, size int64, work *Work) (*Package, error) {
	list, err := openZip(r, size)
	if err != nil {
		return nil, err
	}
	if work != nil && work.Begin != nil {
		sum := int64(0)
		for _, e := range list {
			sum += int64(e.UncompressedSize64)
		}
		work.Begin(sum)
	}
	p := &Package{Files: []PackedFile{}, Excluded: []Excluded{}}
	for i, e := range list {
		if e.name == ManifestName {
			if p.Manifest, err = readManifest(e, len(list)); err != nil {
				return nil, err
			}
			if p.Manifest != nil {
				p.Excluded = append(p.Excluded, p.Manifest.HideSecrets(nil)...)
				list = slices.Delete(list, i, i+1)
			}
			break
		}
	}
	type place struct{ source, file int }
	listed := map[string]place{}
	if m := p.Manifest; m != nil {
		for i, s := range m.Sources {
			for j, d := range s.Files {
				if _, err := CleanPath(d.Path); err != nil {
					return nil, fmt.Errorf("the zip was refused: %w", err)
				}
				name := "files/" + s.Key + "/" + d.Path
				if _, twice := listed[name]; twice {
					return nil, fmt.Errorf("the zip was refused: %s is listed twice", quote(name))
				}
				listed[name] = place{i, j}
			}
		}
		if len(listed) != len(list) {
			return nil, errors.New("the zip was refused: its files are not those of its manifest")
		}
	}
	type result struct {
		file *PackedFile
		no   *Excluded
	}
	results := make([]result, len(list))
	err = Each(ctx, len(list), func(i int) int64 { return int64(list[i].UncompressedSize64) }, func(ctx gocontext.Context, i int) error {
		e := list[i]
		rel, want := e.name, Doc{}
		if p.Manifest != nil {
			at, ok := listed[e.name]
			if !ok {
				return fmt.Errorf("the zip was refused: %s is not in its manifest", quote(e.name))
			}
			want = p.Manifest.Sources[at.source].Files[at.file]
			rel = want.Path
		}
		if x := Allowed(rel); x != nil {
			x.Path = e.name
			results[i].no = x
			return nil
		}
		x, err := e.inspect(ctx, rel, want.SHA256, work)
		switch {
		case errors.Is(err, ErrUnfinished):
			results[i].no = &Excluded{Path: e.name, Reason: ReasonUnsearchable, Detail: err.Error()}
			return nil
		case err != nil:
			return err
		case x.Bad:
			results[i].no = &Excluded{Path: e.name, Reason: ReasonSecretContent, Detail: x.Detail}
			return nil
		case p.Manifest != nil && (want.SHA256 != x.SHA256 || want.Bytes != x.Bytes):
			return fmt.Errorf("the zip was refused: %s is not the file that its manifest describes", quote(e.name))
		}
		results[i].file = &PackedFile{Path: e.name, Doc: x.Doc, Open: opener(e.File, x.Doc)}
		work.done(1, 0)
		return nil
	})
	if err != nil {
		return nil, err
	}
	kept := map[string]Doc{}
	for _, x := range results {
		if x.no != nil {
			p.Excluded = append(p.Excluded, *x.no)
		} else {
			p.Files = append(p.Files, *x.file)
			kept[x.file.Path] = x.file.Doc
		}
	}
	if m := p.Manifest; m != nil { // what was left out is not a file of the source any more
		for i := range m.Sources {
			s := &m.Sources[i]
			files := []Doc{}
			for _, d := range s.Files {
				if k, ok := kept["files/"+s.Key+"/"+d.Path]; ok {
					files = append(files, k)
				}
			}
			s.Files = files
		}
	}
	return p, nil
}

// Load gives the content of a file that is known to be small.
func (f *PackedFile) Load(max int64) ([]byte, error) {
	if f.Data != nil || f.Open == nil {
		return f.Data, nil
	}
	if f.Bytes > max {
		return nil, fmt.Errorf("%s is larger than %d MB", quote(f.Path), max>>20)
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	return b, err
}

const keptHead = "package"

// Keep writes the files of a package that passed the checks, and nothing of the others, for
// OpenKept.
func (p *Package) Keep(ctx gocontext.Context, w io.Writer) error {
	z := newZip(w)
	head := Package{Manifest: p.Manifest, Files: slices.Clone(p.Files)}
	for i := range head.Files {
		f := &head.Files[i]
		r, err := f.reader()
		if err != nil {
			return err
		}
		_, err = add(ctx, z, &zip.FileHeader{Name: fmt.Sprintf("%d", i), Method: zip.Deflate}, f.Doc.Path, f.SHA256, r, nil)
		if r.Close(); err != nil {
			return err
		}
		f.Data, f.Open = nil, nil
	}
	to, err := z.Create(keptHead)
	if err != nil {
		return err
	}
	if err := gob.NewEncoder(to).Encode(&head); err != nil {
		return err
	}
	return z.Close()
}

func (f *PackedFile) reader() (io.ReadCloser, error) {
	if f.Open != nil {
		return f.Open()
	}
	return io.NopCloser(bytes.NewReader(f.Data)), nil
}

// OpenKept opens what Keep wrote. It trusts it: only this program can write there. Excluded is
// not part of it.
func OpenKept(r io.ReaderAt, size int64) (*Package, error) {
	z, err := zip.NewReader(r, size)
	if err != nil || len(z.File) == 0 || z.File[len(z.File)-1].Name != keptHead {
		return nil, errors.New("the kept package cannot be read")
	}
	in, err := z.File[len(z.File)-1].Open()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	p := &Package{}
	if err := gob.NewDecoder(in).Decode(p); err != nil {
		return nil, err
	}
	if len(p.Files) != len(z.File)-1 {
		return nil, errors.New("the kept package cannot be read")
	}
	for i := range p.Files {
		p.Files[i].Open = opener(z.File[i], p.Files[i].Doc)
	}
	return p, nil
}

// readManifest returns nil for a manifest.json of something else that a folder may hold.
func readManifest(e entry, files int) (*Manifest, error) {
	m, err := parseManifest(e, files)
	if m == nil || err != nil {
		return nil, err
	}
	keys := map[string]bool{}
	for i := range m.Sources {
		s := &m.Sources[i]
		if err := s.check(); err != nil {
			return nil, fmt.Errorf("the zip was refused: %w", err)
		}
		if keys[s.Key] {
			return nil, fmt.Errorf("the zip was refused: the source %s is there twice", s.Key)
		}
		keys[s.Key] = true
		s.Title, s.Group, s.Project = oneLine(s.Title, 200), oneLine(s.Group, 200), oneLine(s.Project, 200)
		if s.Kind == KindFile && len(s.Files) == 1 && s.Files[0].Path != path.Base(s.Files[0].Path) {
			return nil, fmt.Errorf("the zip was refused: the source %s is not valid", s.Key)
		}
	}
	m.Workspace = oneLine(m.Workspace, 200)
	if m.Sources == nil {
		m.Sources = []ManifestSource{}
	}
	return m, nil
}
