package claudecode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

func TestEncode(t *testing.T) {
	dir := t.TempDir()
	add := func(name, kind, mime, content string) contracts.Attachment {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return contracts.Attachment{ID: uuid.New(), Name: name, Kind: kind, MIME: mime, Size: int64(len(content)), Path: p}
	}
	png, pdf, src, office := add("a.png", "image", "image/png", "PNG"), add("b.pdf", "pdf", "application/pdf", "%PDF-"), add("c.go", "text", "text/plain", "package c"), add("d.docx", "office", "x", "zip")
	office.TextPath = add("d.txt", "text", "text/plain", "words of the document").Path
	big, bmp := png, png
	big.Size, bmp.MIME = maxNativeImage+1, "image/bmp"
	all := []contracts.Attachment{png, pdf, src, office, big, bmp}
	for _, c := range []struct {
		assistant bool
		want      []string
	}{
		{false, []string{contracts.NativeImage, contracts.NativeDocument, contracts.FileReference, contracts.ExtractedText, contracts.FileReference, contracts.FileReference}},
		{true, []string{contracts.NativeImage, contracts.NativeDocument, contracts.ExtractedText, contracts.ExtractedText, "", ""}},
	} {
		spec := testSpec
		spec.Assistant = c.assistant
		id := uuid.New()
		b, files, err := (&parser{spec: spec}).Encode(contracts.Message{ID: id, Text: "Look at these", Attachments: all})
		if err != nil || strings.Count(string(b), "\n") != 1 {
			t.Fatalf("%v: %q", err, b)
		}
		for i, f := range files {
			if f.Mechanism != c.want[i] || (f.Status == event.DeliveryUnsupported) != (c.want[i] == "") {
				t.Errorf("assistant %v, %s: %+v", c.assistant, all[i].Name, f)
			}
		}
		var l inputLine
		if err := json.Unmarshal(b, &l); err != nil || l.UUID != id || len(l.Message.Content) != 3 || l.Message.Content[1]["type"] != "document" {
			t.Fatalf("%v %s", err, b)
		}
		text := l.Message.Content[2]["text"].(string)
		if !strings.HasPrefix(text, "Look at these\n\n"+contextOpen) || strings.Contains(text, src.Path) == c.assistant || strings.Contains(text, "words of the document") != c.assistant {
			t.Errorf("text: %s", text)
		}
	}
}

func TestLiveMessage(t *testing.T) {
	a := newTest(t)
	hook := func(id, text string) (n int, key uuid.UUID) {
		b, _ := json.Marshal(map[string]any{"session_id": testSession, "hook_event_name": "UserPromptSubmit", "prompt_id": id, "prompt": text})
		ev, err := a.NormalizeHook(context.Background(), testEnv, contracts.HookInput{ReceivedAt: time.Now(), Body: b})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range ev {
			if e.Type == event.MessageUser {
				n, key = n+1, e.EventID
			}
		}
		return n, key
	}
	_, one := hook("p1", "Build it")
	n, two := hook("p1", "Also say hello")
	_, again := hook("p1", "Also say hello")
	if n != 1 || one == two || two != again {
		t.Error("a message inside a turn must be an event of its own")
	}
	p := &parser{c: a.convo(testEnv, event.SourceStream), spec: testSpec}
	id := uuid.New()
	for _, l := range []string{`{"type":"user","isReplay":true,"uuid":"` + id.String() + `","session_id":"` + testSession + `","message":{"role":"user","content":[{"type":"text","text":"x"}]}}`,
		`{"type":"result","subtype":"success","session_id":"` + testSession + `","result":"ok"}`} {
		if _, err := p.ParseLine(context.Background(), []byte(l)); err != nil {
			t.Fatal(err)
		}
	}
	if ids, turn := p.Signals(); len(ids) != 1 || ids[0] != id || !turn {
		t.Error(ids, turn)
	}
	if ids, turn := p.Signals(); len(ids) != 0 || turn {
		t.Error("signals must be given once")
	}
}
