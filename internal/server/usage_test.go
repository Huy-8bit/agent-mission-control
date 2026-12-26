package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"missioncontrol/internal/event"
)

// plan sends a heartbeat of a machine whose provider reports its plan.
func (m *machine) plan(level string, usage ...any) {
	m.e.t.Helper()
	m.e.call(m.token, "POST", "/collector/heartbeat", map[string]any{"version": "test", "health": map[string]any{"plan_usage": usage},
		"providers": []any{map[string]any{"descriptor": map[string]any{"id": "fake", "name": "Fake agent", "capabilities": map[string]any{"plan_usage": map[string]any{"level": level}}},
			"status": map[string]any{"installed": true}}}}, 200)
}

func TestPlanUsage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.machine("desk", true)
	f := private(t, e)
	now := time.Now().UTC()
	one := func() map[string]any {
		t.Helper()
		l := items(e.get("/usage")) // also checked against the API description
		if len(l) != 1 {
			t.Fatalf("items: %v", l)
		}
		return l[0]
	}

	// No way to report it: nothing is made up.
	if u := one(); u["supported"] != false || len(u["limits"].([]any)) != 0 || len(u["local_tokens"].([]any)) != 0 || u["read_at"] != nil {
		t.Errorf("unsupported: %v", u)
	}
	f.write(tgOwner, tgOwner, "/usage", nil)
	f.waitIn(tgOwner, "Không biết còn lại bao nhiêu: nhà cung cấp không có cách")
	m.plan("experimental", map[string]any{"provider": "fake", "checked_at": now, "read_at": nil, "reason": "no_limits", "limits": []any{}})
	if u := one(); u["reason"] != "no_limits" {
		t.Errorf("reason: %v", u)
	}

	// Numbers of the provider, next to an estimate from the logs.
	m.send(m.story("s1", now.Add(-time.Hour))...)
	x := m.event(ev{typ: event.UsageUpdated, session: "s1", at: now.Add(-30 * time.Minute), payload: event.Usage{Key: "u1", Scope: "message", InputTokens: 1200, OutputTokens: 34000}})
	m.send(x)
	limit := func(kind, scope string, used any, resets time.Time) map[string]any {
		return map[string]any{"kind": kind, "scope": scope, "used_percent": used, "resets_at": resets}
	}
	m.plan("experimental", map[string]any{"provider": "fake", "checked_at": now, "read_at": now, "limits": []any{
		limit("session", "", 26, now.Add(95*time.Minute)), limit("weekly", "", 81.5, now.Add(76*time.Hour)), limit("weekly_model", "Big", 40, now.Add(-time.Minute))}})
	u := one()
	l := u["limits"].([]any)
	if s := l[0].(map[string]any); s["used_percent"] != 26.0 || s["remaining_percent"] != 74.0 {
		t.Errorf("session: %v", s)
	}
	if s := l[2].(map[string]any); s["used_percent"] != nil || s["remaining_percent"] != nil || s["was_reset"] != true {
		t.Errorf("a limit that has reset: %v", s)
	}
	if b, _ := json.Marshal(u["local_tokens"]); !strings.Contains(string(b), `"basis":"estimated"`) || !strings.Contains(string(b), `"output_tokens":34020`) {
		t.Errorf("estimate: %s", b)
	}
	f.write(tgOwner, tgOwner, "/usage", nil)
	text := f.waitIn(tgOwner, "còn 74%")["text"].(string)
	for _, want := range []string{"đã dùng 26%", "sau 1 giờ 35 phút", "đã dùng 81.5%, <b>còn 18.5%</b>", "Tuần, Big: đã đặt lại", "Số do Fake agent báo", "≈ Ước tính từ log", "34k ra"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in %s", want, text)
		}
	}

	// Old numbers say that they are old.
	m.plan("experimental", map[string]any{"provider": "fake", "checked_at": now, "read_at": now.Add(-time.Hour), "reason": "failed", "limits": []any{limit("session", "", 26, now.Add(time.Hour))}})
	if u := one(); u["stale"] != true || u["reason"] != "failed" {
		t.Errorf("stale: %v", u)
	}
}
