package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/collectortest"
	"missioncontrol/internal/collector/ipc"
)

func TestPictures(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	// Folders for temporary files are allowed, so this test needs to be away from them.
	base, err := os.MkdirTemp(".", "test-pictures-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	base, _ = filepath.Abs(base)
	base, _ = filepath.EvalSymlinks(base)
	work, away, tmp := filepath.Join(base, "work"), filepath.Join(base, "away"), t.TempDir()
	put := func(content []byte, path ...string) string {
		p := filepath.Join(path...)
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, content, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := put(b.Bytes(), work, "shot.png")
	outside := put(b.Bytes(), away, "shot.png")
	secret := put([]byte("TOKEN=synthetic"), work, ".env")
	link := func(to, name string) string {
		p := filepath.Join(work, name)
		if err := os.Symlink(to, p); err != nil {
			t.Fatal(err)
		}
		return p
	}

	got := make(chan map[string]any, 10)
	srv := collectortest.New(t)
	srv.Intercept = func(w http.ResponseWriter, r *http.Request, body []byte) bool {
		if !strings.HasSuffix(r.URL.Path, "/collector/pictures") {
			return false
		}
		var in map[string]any
		_ = json.Unmarshal(body, &in)
		got <- in
		w.WriteHeader(http.StatusAccepted)
		return true
	}
	state := filepath.Join(tmp, "state")
	d := testDaemon(t, srv, state)
	d.runner.setRules(Execution{Enabled: true, AllowedRoots: []string{work}})
	pages := make(chan string, 1)
	d.opt.CapturePage = func(_ context.Context, url, page, language string) ([]byte, error) {
		pages <- url + " " + page + " " + language
		return b.Bytes(), nil
	}
	stop := start(t, func(ctx context.Context) { _ = d.Run(ctx) })
	defer stop()
	srv.WaitAck(t, srv.Capture("overview"))
	if p := <-pages; p != srv.URL+" overview vi" {
		t.Errorf("page: %s", p)
	}
	if a := srv.WaitAck(t, srv.Capture("//example.com")); a.Accepted {
		t.Error("another address was opened")
	}

	send := func(path string, ex *uuid.UUID) error {
		return ipc.Call(t.Context(), state, http.MethodPost, "/v1/picture", ipc.Picture{Path: path, Caption: "x", ExecutionID: ex}, nil)
	}
	for _, p := range []string{good, put(b.Bytes(), tmp, "shot.png")} {
		if err := send(p, nil); err != nil {
			t.Errorf("%s: %v", p, err)
		} else if in := <-got; in["name"] != "shot.png" || in["data"] == "" {
			t.Errorf("sent: %v", in)
		}
	}
	other := uuid.New()
	if send(good, &other) == nil {
		t.Error("a run that does not exist sent a picture")
	}
	for _, p := range []string{outside, filepath.Join(work, "..", "away", "shot.png"), link(outside, "out.png"), secret, link(secret, "env.png"), put([]byte("TOKEN=synthetic"), work, "text.png"),
		put(b.Bytes(), work, "my-token.png"), put(b.Bytes(), work, ".ssh", "a.png"), put(b.Bytes(), state, "a.png"), "shot.png", filepath.Join(work, "none.png")} {
		if send(p, nil) == nil {
			t.Errorf("%s was sent", p)
		}
	}
	if len(got) != 0 {
		t.Errorf("%d refused pictures reached the server", len(got))
	}
}
