package collector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"missioncontrol/internal/collector/ipc"
	"missioncontrol/internal/picture"
)

const captureTime = 22 * time.Second // the server waits a little longer

// capturePage takes a picture of a page of the web app, at the server that this collector
// knows. The command only names the page, so the server cannot have another site opened.
func (d *Daemon) capturePage(ctx context.Context, c command) {
	b, err := func() ([]byte, error) {
		if !picture.IsPage(c.Page) {
			return nil, fmt.Errorf("there is no picture of the page %q", c.Page)
		}
		if !d.capturing.CompareAndSwap(false, true) {
			return nil, errors.New("another picture is being taken on this machine")
		}
		defer d.capturing.Store(false)
		take := d.opt.CapturePage
		if take == nil {
			take = picture.Page
		}
		ctx, cancel := context.WithTimeout(ctx, captureTime)
		defer cancel()
		return take(ctx, d.cfg.ServerURL, c.Page, c.Language)
	}()
	if err != nil {
		d.log.Warn("no picture of a page was taken", "page", c.Page, "reason", err)
		d.ack(ctx, c, err)
		return
	}
	d.answer(ctx, c, map[string]any{"accepted": true, "picture": b})
}

// sendPicture passes a picture on to the server, which asks the person before it goes out.
func (d *Daemon) sendPicture(ctx context.Context, in ipc.Picture) error {
	b, name, err := d.readPicture(in)
	if err != nil {
		return err
	}
	out := map[string]any{"name": name, "caption": d.runner.red.Text(in.Caption), "data": b}
	if in.ExecutionID != nil {
		out["execution_id"] = in.ExecutionID
	}
	err = d.api.call(ctx, 60*time.Second, http.MethodPost, "/pictures", out, nil)
	if e := new(statusError); errors.As(err, &e) {
		var a struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(e.msg), &a) == nil && a.Error.Message != "" {
			return errors.New(a.Error.Message)
		}
	}
	return err
}

// readPicture opens only pictures in the folders that agents may work in and in the
// folders for temporary files. Links are followed before the check.
func (d *Daemon) readPicture(in ipc.Picture) ([]byte, string, error) {
	if !filepath.IsAbs(in.Path) {
		return nil, "", errors.New("the path must be absolute")
	}
	if err := picture.CheckPath(in.Path); err != nil {
		return nil, "", err
	}
	path, err := filepath.EvalSymlinks(filepath.Clean(in.Path))
	if err != nil {
		return nil, "", fmt.Errorf("%s does not exist or cannot be read", in.Path)
	}
	if err := picture.CheckPath(path); err != nil {
		return nil, "", err
	}
	roots := append([]string{os.TempDir(), "/tmp"}, d.runner.rules().AllowedRoots...)
	if in.ExecutionID != nil && d.runner.get(*in.ExecutionID) == nil {
		return nil, "", errors.New("this run is not active on this machine")
	}
	inside := false
	for _, root := range roots {
		if r, err := filepath.EvalSymlinks(root); err == nil && within(path, r) {
			inside = true
		}
	}
	if own, err := filepath.EvalSymlinks(d.state); err == nil && within(path, own) {
		inside = false
	}
	if !inside {
		return nil, "", errors.New("the picture is outside the folders that agents may work in; copy it there or to /tmp")
	}
	if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() { // opening a pipe would wait
		return nil, "", errors.New("this is not a file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, picture.MaxSize+1))
	if err != nil {
		return nil, "", err
	}
	b, _, _, err = picture.Clean(b)
	return b, filepath.Base(path), err
}
