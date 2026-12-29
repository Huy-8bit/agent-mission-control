package server

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"missioncontrol/internal/plugin"
)

// A skill is installed from an address on GitHub, which a directory of skills may give, or from
// a text of the person. The server only packs it: the machine checks it as any other import, and it waits for the approval there.

func (s *Server) skillRoutes() []Route {
	return []Route{
		{"POST", "/skills/search", admins, s.searchSkills},
		{"POST", "/skills/find", admins, s.findSkills},
		{"POST", "/skills/install", admins, s.installSkill},
	}
}

const (
	skillFromPage = "page" // plugins.source of a skill that was written in the app
	maxSkill      = 32 << 20
	maxListing    = 64 << 20
	maxFound      = 200
	listingKept   = 5 * time.Minute
	atOnce        = 16
)

// skillSites are the only places that the server loads skills and lists of skills from.
type skillSites struct{ api, raw, skillsSh, skillsMP string }

var publicSites = skillSites{api: "https://api.github.com", raw: "https://raw.githubusercontent.com", skillsSh: "https://skills.sh", skillsMP: "https://skillsmp.com"}

// repoPlace is a folder in a repository, or the skill of a name in it.
type repoPlace struct{ owner, repo, ref, dir, skill string }

var (
	repoWord = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,99}$`)
	errPlace = invalidField("url", "Give an address such as https://github.com/OWNER/REPOSITORY or that of a folder in it")
)

func parsePlace(raw string) (p repoPlace, err error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return p, errPlace
	}
	l := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch strings.TrimPrefix(u.Host, "www.") {
	case "github.com":
		if len(l) < 2 || len(l) > 2 && (len(l) < 4 || l[2] != "tree" && l[2] != "blob") {
			return p, errPlace
		}
		p = repoPlace{owner: l[0], repo: strings.TrimSuffix(l[1], ".git"), ref: "HEAD"}
		if len(l) > 2 {
			p.ref, p.dir = l[3], strings.Join(l[4:], "/")
			if path.Base(p.dir) == plugin.SkillFile {
				p.dir = strings.TrimPrefix(path.Dir(p.dir), ".")
			} else if l[2] == "blob" {
				return p, errPlace
			}
		}
	case "skills.sh": // names a skill in a repository on GitHub, or below site/ one of another host
		if len(l) < 2 || len(l) > 3 || l[0] == "site" {
			return p, errPlace
		}
		p = repoPlace{owner: l[0], repo: l[1], ref: "HEAD"}
		if len(l) == 3 {
			p.skill = l[2]
		}
	default:
		return p, errPlace
	}
	if !repoWord.MatchString(p.owner) || !repoWord.MatchString(p.repo) || !repoWord.MatchString(p.ref) || p.dir != "" && path.Clean("/"+p.dir) != "/"+p.dir {
		return p, errPlace
	}
	return p, nil
}

func (p repoPlace) at(dir string) repoPlace { p.dir, p.skill = dir, ""; return p }

func (p repoPlace) String() string {
	out := "https://github.com/" + p.owner + "/" + p.repo
	if p.dir != "" || p.ref != "HEAD" {
		out += urlPath("tree", p.ref)
	}
	if p.dir != "" {
		out += urlPath(p.dir)
	}
	return out
}

func urlPath(l ...string) string { return (&url.URL{Path: "/" + strings.Join(l, "/")}).EscapedPath() }

func sourceError(message string) error {
	return &apiError{Status: 502, Code: "source", Message: message}
}

// load gets one address. It follows redirects on the same host only: GitHub answers with one
// for a repository that has a new name.
func load(ctx context.Context, address, accept string, limit int64) (status int, b []byte, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return 0, nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	c := http.Client{CheckRedirect: func(to *http.Request, via []*http.Request) error {
		if len(via) > 3 || to.URL.Host != via[0].URL.Host || to.URL.Scheme != via[0].URL.Scheme {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	res, err := c.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	b, err = io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New("the answer is too large")
	}
	return res.StatusCode, b, err
}

// repoFile is an entry of a folder in a repository. Its path is that in the repository.
type repoFile struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"`
	Size int64  `json:"size"`
}

func (f repoFile) link() bool { return f.Mode == "120000" }

// repoListing is what a folder of a repository had at one commit.
type repoListing struct {
	place     repoPlace // its dir is where the listing begins
	commit    string
	at        time.Time
	files     []repoFile
	truncated bool
}

// repoCache keeps the last listing for a moment, so that what the person chose from is what
// gets installed, and GitHub is not asked again for each skill.
type repoCache struct {
	mu    sync.Mutex
	last  *repoListing
	sites *skillSites // instead of publicSites, for tests
}

func (s *Server) sites() skillSites {
	if s.repo.sites != nil {
		return *s.repo.sites
	}
	return publicSites
}

func inDir(name, dir string) bool { return dir == "" || strings.HasPrefix(name, dir+"/") }

// listing asks GitHub for the names of all files below a folder.
func (s *Server) listing(ctx context.Context, p repoPlace) (*repoListing, error) {
	c := &s.repo
	c.mu.Lock()
	defer c.mu.Unlock()
	l := &repoListing{place: p.at(p.dir), at: time.Now()}
	if o := c.last; o != nil && time.Since(o.at) < listingKept && o.place.at("") == p.at("") {
		if (o.place.dir == p.dir || inDir(p.dir, o.place.dir)) && (!o.truncated || o.place.dir == p.dir) {
			return o, nil
		}
		l.commit, l.at = o.commit, o.at
	}
	repo := s.sites().api + urlPath("repos", p.owner, p.repo)
	if l.commit == "" {
		b, err := askGitHub(ctx, repo+urlPath("commits", p.ref), "application/vnd.github.sha", 100)
		if err != nil {
			return nil, err
		}
		if l.commit = string(b); !commitID.MatchString(l.commit) {
			return nil, sourceError("GitHub sent something that is no repository.")
		}
	}
	tree := l.commit
	if p.dir != "" {
		tree += ":" + p.dir
	}
	b, err := askGitHub(ctx, repo+"/git/trees/"+url.PathEscape(tree)+"?recursive=1", "application/vnd.github+json", maxListing)
	if err != nil {
		return nil, err
	}
	var in struct {
		Tree      []repoFile `json:"tree"`
		Truncated bool       `json:"truncated"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, sourceError("GitHub sent something that is no repository.")
	}
	l.truncated = in.Truncated
	for _, f := range in.Tree {
		if f.Type != "blob" {
			continue
		}
		if p.dir != "" {
			f.Path = p.dir + "/" + f.Path
		}
		l.files = append(l.files, f)
	}
	c.last = l
	return l, nil
}

var commitID = regexp.MustCompile(`^[0-9a-f]{40,64}$`)

func askGitHub(ctx context.Context, address, accept string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	status, b, err := load(ctx, address, accept, limit)
	switch {
	case err != nil && status != http.StatusOK && status != 0: // a long text about an error
	case err != nil:
		return nil, sourceError("GitHub cannot be reached from the server. Try again, or copy the folder of the skill into the plugin folder.")
	}
	switch status {
	case http.StatusOK:
		return b, nil
	case http.StatusNotFound, http.StatusUnprocessableEntity, http.StatusConflict:
		return nil, invalidField("url", "GitHub has no public repository, branch, tag or folder with this name")
	case http.StatusForbidden, http.StatusTooManyRequests:
		return nil, sourceError("GitHub answers only a few questions an hour without a login, and they are used up. Try again in an hour.")
	}
	return nil, sourceError("GitHub cannot be reached from the server. Try again, or copy the folder of the skill into the plugin folder.")
}

// contents loads files of the commit of the listing, several at once.
func (s *Server) contents(ctx context.Context, l *repoListing, files []repoFile) ([][]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, slots := make([][]byte, len(files)), make(chan struct{}, atOnce)
	var wg sync.WaitGroup
	var failed atomic.Bool
	for i, f := range files {
		if f.link() {
			continue
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			if failed.Load() {
				return
			}
			status, b, err := load(ctx, s.sites().raw+urlPath(l.place.owner, l.place.repo, l.commit, f.Path), "", f.Size)
			if err != nil || status != http.StatusOK || int64(len(b)) != f.Size {
				failed.Store(true)
				cancel()
				return
			}
			out[i] = b
		})
	}
	wg.Wait()
	if failed.Load() {
		return nil, sourceError("The files of this skill cannot be loaded from GitHub. Try again in a moment.")
	}
	return out, nil
}

// skillsIn returns the SKILL.md files at or below a folder, by their folder.
func skillsIn(l *repoListing, dir string) (dirs []string, files map[string]repoFile) {
	files = map[string]repoFile{}
	for _, f := range l.files {
		if path.Base(f.Path) != plugin.SkillFile || f.link() || f.Size > plugin.MaxDocBytes || !inDir(f.Path, dir) {
			continue
		}
		d := ""
		if strings.Contains(f.Path, "/") {
			d = path.Dir(f.Path)
		}
		files[d] = f
		dirs = append(dirs, d)
	}
	slices.Sort(dirs)
	return dirs, files
}

// named finds the skill of a name. A repository often has copies of one for several tools in
// hidden folders, so a folder that is not hidden goes first, then the one nearest to the top.
func (s *Server) named(ctx context.Context, l *repoListing, name string) (dir string, err error) {
	dirs, files := skillsIn(l, l.place.dir)
	var same []string
	for _, d := range dirs {
		if strings.EqualFold(path.Base("/"+d), name) {
			same = append(same, d)
		}
	}
	if len(same) == 0 { // the folder has another name than the skill
		dirs = dirs[:min(len(dirs), maxFound)]
		heads := make([]repoFile, len(dirs))
		for i, d := range dirs {
			heads[i] = files[d]
		}
		texts, err := s.contents(ctx, l, heads)
		if err != nil {
			return "", err
		}
		for i, b := range texts {
			if k, _ := plugin.ReadSkill(b); strings.EqualFold(k.Name, name) {
				same = append(same, dirs[i])
			}
		}
	}
	if len(same) == 0 {
		return "", invalidField("url", "No skill with this name was found in the repository. Look for it on GitHub and give the address of its folder")
	}
	rank := func(d string) int {
		n := strings.Count(d, "/")
		if strings.HasPrefix(d, ".") || strings.Contains(d, "/.") {
			n += 1000
		}
		return n
	}
	slices.SortStableFunc(same, func(a, b string) int { return cmp.Compare(rank(a), rank(b)) })
	return same[0], nil
}

// packSkill loads one folder and makes a zip of it, which is then checked as any other.
func (s *Server) packSkill(ctx context.Context, l *repoListing, dir string) ([]byte, error) {
	var files []repoFile
	var total int64
	for _, f := range l.files {
		if inDir(f.Path, dir) {
			files = append(files, f)
			total += f.Size
		}
	}
	if len(files) > plugin.MaxFiles || total > maxSkill {
		return nil, invalidField("url", "The folder of this skill has more than 2000 files or 32 MB")
	}
	texts, err := s.contents(ctx, l, files)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for i, f := range files {
		h := &zip.FileHeader{Name: f.Path, Method: zip.Deflate}
		if dir != "" {
			h.Name = strings.TrimPrefix(f.Path, dir+"/")
		}
		switch f.Mode {
		case "120000": // the check refuses it and names it
			h.SetMode(os.ModeSymlink | 0o777)
		case "100755":
			h.SetMode(0o755)
		default:
			h.SetMode(0o644)
		}
		to, err := w.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := to.Write(texts[i]); err != nil {
			return nil, err
		}
	}
	err = w.Close() // before the bytes are read: it writes the directory
	return b.Bytes(), err
}

type directorySkill struct {
	URL         string  `json:"url"` // to install it from
	Page        *string `json:"page"`
	Repository  string  `json:"repository"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Installs    *int64  `json:"installs"`
	Stars       *int64  `json:"stars"`
}

// searchSkills asks a public directory of skills. It only gives names and addresses; the
// files always come from GitHub.
func (s *Server) searchSkills(w http.ResponseWriter, r *http.Request) error {
	if err := pluginGuard(r); err != nil {
		return err
	}
	var in struct {
		Directory string `json:"directory"`
		Query     string `json:"query"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	in.Query = strings.TrimSpace(in.Query)
	if n := len([]rune(in.Query)); n < 2 || n > 200 {
		return invalidField("query", "Write 2 to 200 characters")
	}
	q := url.Values{"q": {in.Query}, "limit": {"50"}}.Encode()
	var address string
	switch in.Directory {
	case "skills.sh":
		address = s.sites().skillsSh + "/api/search?" + q
	case "skillsmp":
		address = s.sites().skillsMP + "/api/v1/skills/search?" + q
	default:
		return invalidField("directory", "There is no such directory")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	status, b, err := load(ctx, address, "application/json", 4<<20)
	switch {
	case status == http.StatusTooManyRequests:
		return sourceError("This directory allows only a limited number of searches, and they are used up. Try again later, or use the other one.")
	case err != nil || status != http.StatusOK:
		return sourceError("This directory does not answer. Try the other one, or give an address on GitHub.")
	}
	read := readSkillsSh
	if in.Directory == "skillsmp" {
		read = readSkillsMP
	}
	out, err := read(b)
	if err != nil {
		return sourceError("This directory sent something that cannot be read. Try the other one, or give an address on GitHub.")
	}
	writeJSON(w, 200, map[string]any{"items": out})
	return nil
}

func readSkillsSh(b []byte) ([]directorySkill, error) {
	var in struct {
		Skills *[]struct {
			Source, SkillID, Name string
			Installs              *int64
		} `json:"skills"`
	}
	if err := json.Unmarshal(b, &in); err != nil || in.Skills == nil {
		return nil, errors.Join(err, errPlace)
	}
	out := []directorySkill{}
	for _, x := range *in.Skills {
		at := "https://skills.sh" + urlPath(x.Source, x.SkillID)
		if p, err := parsePlace(at); err != nil || p.skill == "" { // of another host than GitHub
			continue
		}
		out = append(out, directorySkill{URL: at, Page: &at, Repository: x.Source, Name: cut(x.Name, 100), Installs: x.Installs})
	}
	return out, nil
}

func readSkillsMP(b []byte) ([]directorySkill, error) {
	var in struct {
		Data struct {
			Skills *[]struct {
				Name, Description, GithubURL, SkillURL string
				Stars                                  *int64
			} `json:"skills"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &in); err != nil || in.Data.Skills == nil {
		return nil, errors.Join(err, errPlace)
	}
	out := []directorySkill{}
	for _, x := range *in.Data.Skills {
		p, err := parsePlace(x.GithubURL)
		if err != nil {
			continue
		}
		k := directorySkill{URL: p.String(), Repository: p.owner + "/" + p.repo, Name: cut(x.Name, 100), Stars: x.Stars}
		if x.Description != "" {
			d := cut(x.Description, 500)
			k.Description = &d
		}
		if strings.HasPrefix(x.SkillURL, "https://skillsmp.com/") {
			k.Page = &x.SkillURL
		}
		out = append(out, k)
	}
	return out, nil
}

type foundSkill struct {
	URL         string  `json:"url"`
	Path        string  `json:"path"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Problem     *string `json:"problem"`
}

func (s *Server) findSkills(w http.ResponseWriter, r *http.Request) error {
	if err := pluginGuard(r); err != nil {
		return err
	}
	var in struct {
		URL string `json:"url"`
	}
	if err := readJSON(r, smallBody, &in); err != nil {
		return err
	}
	p, err := parsePlace(in.URL)
	if err != nil {
		return err
	}
	l, err := s.listing(r.Context(), p)
	if err != nil {
		return err
	}
	dirs, files := skillsIn(l, p.dir)
	if p.skill != "" {
		d, err := s.named(r.Context(), l, p.skill)
		if err != nil {
			return err
		}
		dirs = []string{d}
	}
	more := l.truncated || len(dirs) > maxFound
	dirs = dirs[:min(len(dirs), maxFound)]
	heads := make([]repoFile, len(dirs))
	for i, d := range dirs {
		heads[i] = files[d]
	}
	texts, err := s.contents(r.Context(), l, heads)
	if err != nil {
		return err
	}
	out := []foundSkill{}
	for i, d := range dirs {
		x := foundSkill{URL: p.at(d).String(), Path: d, Name: path.Base("/" + d)}
		if d == "" {
			x.Name = p.repo
		}
		k, issues := plugin.ReadSkill(texts[i])
		if k.Name != "" {
			x.Name = k.Name
		}
		x.Description = k.Description
		if len(issues) > 0 {
			x.Problem = &issues[0].Message
		}
		out = append(out, x)
	}
	writeJSON(w, 200, map[string]any{"items": out, "truncated": more})
	return nil
}

func (s *Server) installSkill(w http.ResponseWriter, r *http.Request) error {
	if err := pluginGuard(r); err != nil {
		return err
	}
	var in struct {
		MachineID   uuid.UUID  `json:"machine_id"`
		Replace     *uuid.UUID `json:"replace"`
		URL         string     `json:"url"`
		Name        string     `json:"name"`
		Description string     `json:"description"`
		Text        string     `json:"text"`
	}
	if err := readJSON(r, 1<<20, &in); err != nil {
		return err
	}
	if (in.URL == "") == (strings.TrimSpace(in.Text) == "") {
		return badRequest("Give the address of a skill, or its text.")
	}
	if len(in.Text) > plugin.MaxDocBytes-4096 { // what is longer could not be read back whole
		return invalidField("text", "The text is too long")
	}
	cmd := plugin.Command{Op: plugin.OpImport}
	if err := s.newVersion(r.Context(), in.MachineID, in.Replace, &cmd); err != nil {
		return err
	}
	var b []byte
	var err error
	source := skillFromPage
	if in.URL != "" {
		b, source, err = s.skillFromRepo(r.Context(), in.URL)
	} else {
		b, err = skillFromText(in.Name, in.Description, in.Text)
	}
	if err != nil {
		return err
	}
	refuse := func(issues []plugin.Issue, ignored []string) error {
		writeJSON(w, 200, map[string]any{"plugin": nil, "issues": issues, "ignored": orEmpty(ignored)})
		return nil
	}
	k := plugin.ReadZip(b) // the machine does the same; here only to answer at once
	switch {
	case !k.OK():
		return refuse(k.Issues, k.Ignored)
	case !k.Manifest.IsSkill():
		return refuse([]plugin.Issue{{Code: plugin.SkillInvalid, Path: plugin.SkillFile, Message: "This is a plugin with a tool server and not only a skill. Copy its folder into the plugin folder."}}, nil)
	}
	if in.Replace != nil {
		x, err := s.GetPlugin(r.Context(), *in.Replace)
		if err != nil {
			return err
		}
		if !x.Manifest.IsSkill() {
			return invalidField("replace", "This is a plugin and not a skill")
		}
		if x.Digest == k.Digest && x.Status != plugin.Changed { // nothing new, and its approval stays
			if _, err := s.pool.Exec(r.Context(), `UPDATE plugins SET source = $2 WHERE id = $1`, x.ID, source); err != nil {
				return err
			}
			x.Source = source
			writeJSON(w, 200, map[string]any{"plugin": x, "issues": []plugin.Issue{}, "ignored": orEmpty(k.Ignored), "same": true})
			return nil
		}
	}
	name, err := s.keepBytes(b)
	if err != nil {
		return err
	}
	defer os.Remove(name)
	sum := sha256.Sum256(b)
	cmd.Digest = hex.EncodeToString(sum[:])
	x := pluginJobOf(r, in.MachineID, cmd, map[string]any{"replace": cmd.Replace, "source": source})
	x.bundle, x.source = name, source
	return s.sendImport(w, r, x)
}

func (s *Server) keepBytes(b []byte) (string, error) {
	if s.cfg.DataDir == "" {
		return "", errNoData
	}
	dir := filepath.Join(s.cfg.DataDir, "plugins")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "*.zip") // 0600
	if err != nil {
		return "", err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func (s *Server) skillFromRepo(ctx context.Context, raw string) (b []byte, source string, err error) {
	p, err := parsePlace(raw)
	if err != nil {
		return nil, "", err
	}
	l, err := s.listing(ctx, p)
	if err != nil {
		return nil, "", err
	}
	if p.skill != "" {
		d, err := s.named(ctx, l, p.skill)
		if err != nil {
			return nil, "", err
		}
		p = p.at(d)
	} else if dirs, files := skillsIn(l, p.dir); files[p.dir].Path == "" {
		if len(dirs) != 1 {
			return nil, "", invalidField("url", "There is not exactly one skill at this address. Give the folder that has the SKILL.md")
		}
		p = p.at(dirs[0])
	}
	if b, err = s.packSkill(ctx, l, p.dir); err != nil {
		return nil, "", err
	}
	return b, p.String(), nil
}

// skillFromText makes a skill of what the person wrote. A text that begins with a head of its
// own is a whole SKILL.md.
func skillFromText(name, description, text string) ([]byte, error) {
	text = strings.TrimPrefix(strings.ReplaceAll(text, "\r\n", "\n"), "\ufeff")
	if !strings.HasPrefix(text, "---\n") {
		head, err := yaml.Marshal(struct {
			Name        string `yaml:"name"`
			Description string `yaml:"description"`
		}{strings.TrimSpace(name), strings.TrimSpace(description)})
		if err != nil {
			return nil, err
		}
		text = "---\n" + string(head) + "---\n\n" + strings.TrimSpace(text) + "\n"
	}
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, err := w.Create(plugin.SkillFile)
	if err != nil {
		return nil, err
	}
	if _, err := io.WriteString(f, text); err != nil {
		return nil, err
	}
	err = w.Close()
	return b.Bytes(), err
}
