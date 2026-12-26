package server

import (
	"testing"
)

func TestChooseDirectory(t *testing.T) {
	e := newEnv(t)
	m, other := e.machine("desk", false), e.machine("other", false)
	path := "/machines/" + m.id.String() + "/choose-directory"

	ask := func(want int) chan map[string]any {
		c := make(chan map[string]any, 1)
		go func() {
			defer close(c)
			c <- e.call(e.admin, "POST", path, map[string]any{"language": "vi"}, want)
		}()
		return c
	}
	command := func() map[string]any {
		t.Helper()
		l := e.call(m.token, "GET", "/collector/commands?wait=5", nil, 200)["commands"].([]any)
		if len(l) != 1 {
			t.Fatalf("commands: %v", l)
		}
		c := l[0].(map[string]any)
		if c["type"] != "choose_directory" || c["language"] != "vi" {
			t.Fatalf("command: %v", c)
		}
		return c
	}
	ack := func(c map[string]any) string { return "/collector/commands/" + c["id"].(string) + "/ack" }

	res := ask(200)
	c := command()
	if l := e.call(m.token, "GET", "/collector/commands?wait=0", nil, 200)["commands"].([]any); len(l) != 0 {
		t.Errorf("the question was given twice: %v", l)
	}
	e.call(e.admin, "POST", path, map[string]any{}, 409) // one window at a time
	e.call(other.token, "POST", ack(c), map[string]any{"accepted": true, "directory": "/evil"}, 404)
	e.call(m.token, "POST", ack(c), map[string]any{"accepted": true, "directory": "/work/new"}, 204)
	if got := <-res; got["directory"] != "/work/new" {
		t.Errorf("answer: %v", got)
	}
	e.call(m.token, "POST", ack(c), map[string]any{"accepted": true, "directory": "/late"}, 404)

	res = ask(200)
	e.call(m.token, "POST", ack(command()), map[string]any{"accepted": false, "cancelled": true}, 204)
	if got := <-res; got["directory"] != nil {
		t.Errorf("a closed window gave %v", got)
	}
	res = ask(409)
	e.call(m.token, "POST", ack(command()), map[string]any{"accepted": false, "reason": "too wide"}, 204)
	<-res
	e.call(m.token, "POST", path, map[string]any{}, 403)
}
