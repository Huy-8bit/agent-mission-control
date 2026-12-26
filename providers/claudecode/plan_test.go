package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"missioncontrol/providers/contracts"
)

const planReport = `{"type":"system","subtype":"init"}
{"type":"assistant","message":{"content":[]},"usage_report":{"rate_limits":{"limits":[
{"kind":"session","percent":26,"resets_at":"2030-01-01T05:40:00+00:00","scope":null},
{"kind":"weekly_all","percent":58.5,"resets_at":"2030-01-04T08:00:00+00:00","scope":null},
{"kind":"weekly_scoped","percent":0,"resets_at":null,"scope":{"model":{"display_name":"Big"},"surface":null}},
{"kind":"new_kind","percent":null,"resets_at":null}]}}}
{"type":"result","credential_expires_at":"2030-02-01T00:00:00Z"}`

func TestParsePlan(t *testing.T) {
	lines := strings.Split(planReport, "\n")
	report := lines[0] + "\n" + strings.Join(lines[1:6], "") + "\n" + lines[6]
	l, reason := parsePlan([]byte(report))
	b, _ := json.Marshal(l)
	want := `[{"kind":"session","used_percent":26,"resets_at":"2030-01-01T05:40:00Z"},{"kind":"weekly","used_percent":58.5,"resets_at":"2030-01-04T08:00:00Z"},` +
		`{"kind":"weekly_model","scope":"Big","used_percent":0,"resets_at":null},{"kind":"other","scope":"new_kind","used_percent":null,"resets_at":null}]`
	if reason != "" || string(b) != want {
		t.Errorf("%q %s", reason, b)
	}
	for in, want := range map[string]string{
		`{"usage_report":{"rate_limits":null}}`:        contracts.PlanNoLimits,
		`{"usage_report":{"rate_limits":{}}}`:          contracts.PlanNoLimits,
		`{"type":"result","result":"Unknown command"}`: contracts.PlanFailed,
		``: contracts.PlanFailed,
	} {
		if l, got := parsePlan([]byte(in)); got != want || l != nil {
			t.Errorf("%s: %q %v", in, got, l)
		}
	}
}

func TestPlanNeedsVersion(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	script := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo \"$V\"; exit; fi\ntouch '" + dir + "/asked'\necho '{\"usage_report\":{\"rate_limits\":null}}'\n"
	for v, want := range map[string]string{"2.1.272 (Test)": contracts.PlanOldVersion, "2.1.358 (Test)": contracts.PlanNoLimits} {
		if err := os.WriteFile(bin, []byte(strings.Replace(script, "$V", v, 1)), 0o700); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(Config{ClaudePath: bin, ConfigDir: filepath.Join(dir, "config")})
		a, err := New(raw)
		if err != nil {
			t.Fatal(err)
		}
		os.Remove(filepath.Join(dir, "asked"))
		if _, got := a.PlanUsage(t.Context()); got != want {
			t.Errorf("%s: %q", v, got)
		}
		if _, err := os.Stat(filepath.Join(dir, "asked")); (err == nil) == (want == contracts.PlanOldVersion) {
			t.Errorf("%s: asked = %v", v, err == nil)
		}
	}
}
