package claudecode

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

func TestModeSwitch(t *testing.T) {
	p := &parser{c: newTest(t).convo(testEnv, event.SourceStream), spec: testSpec}
	ask := func(mode string) uuid.UUID {
		t.Helper()
		id := uuid.New()
		b, err := p.EncodeMode(contracts.ModeChange{ID: id, Mode: mode})
		if want := `{"type":"control_request","request_id":"` + id.String() + `","request":{"subtype":"set_permission_mode","mode":"` + mode + `"}}` + "\n"; err != nil || string(b) != want {
			t.Fatalf("%q %v", b, err)
		}
		return id
	}
	read := func(l string) []contracts.ModeResult {
		t.Helper()
		if ev, err := p.ParseLine(context.Background(), []byte(l)); err != nil || len(ev) != 0 {
			t.Fatalf("%v %v", ev, err)
		}
		return p.ModeResults()
	}
	ok := func(id uuid.UUID, mode string) string {
		return `{"type":"control_response","response":{"subtype":"success","request_id":"` + id.String() + `","response":{"mode":"` + mode + `"}}}`
	}
	one := func(r []contracts.ModeResult, id uuid.UUID, want string) {
		t.Helper()
		if len(r) != 1 || r[0].ID != id || (want == "") != (r[0].Error == "") || !strings.Contains(r[0].Error, want) {
			t.Errorf("want %q: %+v", want, r)
		}
	}
	a, b, c, d := ask("acceptEdits"), ask("manual"), ask("auto"), ask("plan")
	one(read(ok(a, "acceptEdits")), a, "")
	one(read(ok(b, "default")), b, "") // the provider's name of manual
	one(read(ok(c, "default")), c, `"manual" instead`)
	one(read(`{"type":"control_response","response":{"subtype":"error","request_id":"`+d.String()+`","error":"no such mode","error_code":"invalid_mode"}}`), d, "no such mode")
	e := ask("auto")
	one(read(`{"type":"control_response","response":{"subtype":"error","request_id":"`+e.String()+`"}}`), e, "without a reason")
	for _, l := range []string{ok(a, "acceptEdits"), ok(uuid.New(), "auto"), `{"type":"control_response"}`,
		`{"type":"control_response","response":{"subtype":"success","request_id":"x"}}`,
		`{"type":"system","subtype":"status","permissionMode":"acceptEdits","session_id":"` + testSession + `"}`} {
		if r := read(l); len(r) != 0 {
			t.Errorf("%s gave %+v", l, r)
		}
	}
	if ids, turn := p.Signals(); len(ids) != 0 || turn {
		t.Error("an answer to a mode is no message and no turn")
	}
	// The writer and the reader of a run are two goroutines.
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 100 {
			_, _ = p.EncodeMode(contracts.ModeChange{ID: uuid.New(), Mode: "auto"})
		}
	})
	for range 100 {
		read(ok(uuid.New(), "auto"))
	}
	wg.Wait()
}

func TestWithdrawnDecision(t *testing.T) {
	var out struct {
		Hook struct {
			Decision struct{ Behavior, Message string }
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(newTest(t).EncodeDecision(event.ApprovalWithdrawn, "x"), &out); err != nil {
		t.Fatal(err)
	}
	d := out.Hook.Decision
	if d.Behavior != "deny" || strings.Contains(d.Message, "Rejected") || !strings.Contains(d.Message, "changed the permission mode") || !strings.Contains(d.Message, "do it again now") {
		t.Errorf("%+v", d)
	}
}
