package picture

import (
	"bytes"
	"context"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestClean(t *testing.T) {
	m := image.NewGray(image.Rect(0, 0, 30, 20))
	var p, j, g bytes.Buffer
	_ = png.Encode(&p, m)
	_ = jpeg.Encode(&j, m, nil)
	_ = gif.Encode(&g, m, nil)
	for _, x := range []struct {
		in  []byte
		ext string
	}{{append(p.Bytes(), "secret"...), ".png"}, {append(j.Bytes(), "secret"...), ".jpg"}, {g.Bytes(), ""}, {[]byte("A=1"), ""}, {p.Bytes()[:40], ""}, {make([]byte, MaxSize+1), ""}, {nil, ""}} {
		out, ext, size, err := Clean(x.in)
		if ext != x.ext || (err == nil) != (x.ext != "") || bytes.Contains(out, []byte("secret")) || err == nil && size != image.Pt(30, 20) {
			t.Errorf("%.20q: %q %v %v", x.in, ext, size, err)
		}
	}
	// 100000 × 100000 in a few bytes
	bomb := append([]byte{}, p.Bytes()...)
	copy(bomb[16:24], []byte{0, 1, 0x86, 0xa0, 0, 1, 0x86, 0xa0})
	if _, _, _, err := Clean(bomb); err == nil {
		t.Error("a huge picture was opened")
	}
}

func TestCheckPath(t *testing.T) {
	for _, p := range []string{"/w/a.png", "/w/Overview 1.JPG", "/w/.claude/shot.jpeg", "/w/keyboard.png"} {
		if err := CheckPath(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	for _, p := range []string{"/w/.env", "/w/.env.png", "/w/githubtoken.png", "/w/My Credentials.png", "/w/mat-khau.jpg", "/w/mật khẩu.png", "/w/id_rsa", "/w/server.pem", "/h/.ssh/a.png", "/w/a.txt", "/w/a.svg", "/w/a"} {
		if CheckPath(p) == nil {
			t.Errorf("%s was accepted", p)
		}
	}
}

// TestPage uses the browser of this machine, if there is one.
func TestPage(t *testing.T) {
	if _, err := findBrowser(); err != nil {
		if os.Getenv("AMC_REQUIRE_BROWSER") != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/overview" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`<!doctype html><meta name=viewport content="width=device-width"><body style="margin:0"><main><div id=s style="height:100vh;overflow-y:auto"><h1>x</h1><i class="bg-line motion-safe:animate-pulse"></i></div></main>
<script>setTimeout(() => { s.innerHTML = "<h1>x</h1><div style='height:1500px'></div>" }, 400)</script>`))
	}))
	defer ts.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	b, err := Page(ctx, ts.URL, "overview", "vi")
	if err != nil {
		t.Fatal(err)
	}
	if c, err := png.DecodeConfig(bytes.NewReader(b)); err != nil || c.Width != 2*430 || c.Height < 2*1500 {
		t.Errorf("picture: %+v %v", c, err)
	}
	if _, err := Page(ctx, ts.URL, "../etc", "vi"); err == nil {
		t.Error("another page was opened")
	}
}
