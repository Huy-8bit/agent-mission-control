package collector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"missioncontrol/providers/contracts"
)

const (
	maxFiles = 50
	maxFile  = 200 << 20
	keepFile = 30 * 24 * time.Hour
)

// files keeps private copies of what people attach. They stay for a while after a run,
// because a later message in the same conversation can speak of them again.
type files struct {
	root string
	api  *api
}

func (f *files) dir(task uuid.UUID) string { return filepath.Join(f.root, task.String()) }

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func checkFiles(list []contracts.Attachment) error {
	if len(list) > maxFiles {
		return fmt.Errorf("more than %d attached files", maxFiles)
	}
	for _, a := range list {
		if !validID(a.ID) || len(a.SHA256) != 64 || a.Size < 0 || a.Size > maxFile || len(a.Name) > 1000 {
			return errors.New("an attached file is not valid")
		}
	}
	return nil
}

var badName = regexp.MustCompile(`[^\p{L}\p{N}._ ()+-]+`)

// localName keeps the name readable and safe. The ID makes it unique.
func localName(a contracts.Attachment) string {
	n := strings.Trim(badName.ReplaceAllString(filepath.Base(strings.ReplaceAll(a.Name, `\`, "/")), "_"), " .")
	ext := filepath.Ext(n)
	if len(ext) > 12 {
		ext = ""
	}
	base := strings.TrimSuffix(n, ext)
	for len(base) > 100 {
		_, size := utf8.DecodeLastRuneInString(base)
		base = base[:len(base)-size]
	}
	return a.ID.String()[:8] + "-" + base + ext
}

// fetch gets the files of a run and sets their paths.
func (f *files) fetch(ctx context.Context, execution, task uuid.UUID, list []contracts.Attachment) error {
	if len(list) == 0 {
		return nil
	}
	dir := f.dir(task)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	now := time.Now()
	_ = os.Chtimes(dir, now, now)
	for i := range list {
		a := &list[i]
		a.Path = filepath.Join(dir, localName(*a))
		if err := f.get(ctx, execution, *a, "original", a.Path, a.SHA256); err != nil {
			return fmt.Errorf("%s: %w", a.Name, err)
		}
		if a.HasText {
			a.TextPath = a.Path + ".txt"
			if err := f.get(ctx, execution, *a, "text", a.TextPath, ""); err != nil {
				return fmt.Errorf("the text of %s: %w", a.Name, err)
			}
		}
	}
	return nil
}

func (f *files) get(ctx context.Context, execution uuid.UUID, a contracts.Attachment, part, path, sum string) (err error) {
	if h, err := os.Open(path); err == nil {
		s := sha256.New()
		_, err = io.Copy(s, h)
		_ = h.Close()
		if err == nil && (sum == "" || hex.EncodeToString(s.Sum(nil)) == sum) {
			return nil
		}
	}
	for try := range 3 {
		if try > 0 && !sleep(ctx, time.Duration(try)*time.Second) {
			return ctx.Err()
		}
		err = f.api.download(ctx, "/attachments/"+a.ID.String()+"?execution_id="+execution.String()+"&part="+part, path, sum)
		if c := statusCode(err); err == nil || c >= 400 && c < 500 {
			break
		}
	}
	return err
}

// download writes the answer to a file, which exists only if it is complete and right.
func (a *api) download(ctx context.Context, path, to, sum string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	resp, err := a.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return &statusError{code: resp.StatusCode, msg: string(b)}
	}
	t, err := os.CreateTemp(filepath.Dir(to), ".part-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(t.Name())
	s := sha256.New()
	n, err := io.Copy(io.MultiWriter(t, s), io.LimitReader(resp.Body, maxFile+1))
	if err = errors.Join(err, t.Close()); err != nil {
		return err
	}
	if n > maxFile {
		return errors.New("the file is too large")
	}
	if sum != "" && hex.EncodeToString(s.Sum(nil)) != sum {
		return errors.New("the file changed on its way")
	}
	return os.Rename(t.Name(), to)
}

// clean removes copies that no run used for a long time.
func (f *files) clean(active func(uuid.UUID) bool) {
	list, _ := os.ReadDir(f.root)
	for _, d := range list {
		id, err := uuid.Parse(d.Name())
		if err != nil || active(id) {
			continue
		}
		if st, err := d.Info(); err == nil && time.Since(st.ModTime()) > keepFile {
			_ = os.RemoveAll(filepath.Join(f.root, id.String()))
		}
	}
}

func (r *runner) cleanFiles() {
	r.files.clean(func(task uuid.UUID) bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, x := range r.active {
			if x.spec.TaskID == task {
				return true
			}
		}
		return false
	})
}
