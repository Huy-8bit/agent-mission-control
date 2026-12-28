package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"missioncontrol/internal/assistant"
)

func TestAssistant(t *testing.T) {
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		if r.URL.Path != "/api/v1/assistant/call" || in["execution_id"] != "run" || in["tool"] != "get_overview" {
			t.Errorf("request: %s %v", r.URL, in)
		}
		_, _ = io.WriteString(w, `{"result":{}}`)
	}))
	defer h.Close()
	ctx := context.Background()
	a, b := sdk.NewInMemoryTransports()
	if _, err := NewAssistant(h.URL, "tok", "run").Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	c, err := sdk.NewClient(&sdk.Implementation{Name: "test"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if l, err := c.ListTools(ctx, nil); err != nil || len(l.Tools) != len(assistant.Tools) {
		t.Fatalf("tools: %v %v", l, err)
	}
	if r, err := c.CallTool(ctx, &sdk.CallToolParams{Name: "get_overview"}); err != nil || r.IsError {
		t.Errorf("call: %+v %v", r, err)
	}
}

func TestForwardsCallsAndErrors(t *testing.T) {
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var in struct {
			Tool      string
			Arguments map[string]any
		}
		_ = json.Unmarshal(b, &in)
		if r.Header.Get("Authorization") != "Bearer tok" || in.Tool != "create_task" {
			t.Errorf("request: %s %s", r.Header, b)
		}
		if in.Arguments["title"] == nil {
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"error":{"code":"invalid","message":"title is required"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"result":{"task_id":"x"}}`)
	}))
	defer h.Close()
	ctx := context.Background()
	a, b := sdk.NewInMemoryTransports()
	if _, err := New(h.URL, "tok").Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	c, err := sdk.NewClient(&sdk.Implementation{Name: "test"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	list, err := c.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 14 {
		t.Fatalf("tools: %v %v", list, err)
	}
	ok, err := c.CallTool(ctx, &sdk.CallToolParams{Name: "create_task", Arguments: map[string]any{"title": "x"}})
	if err != nil || ok.IsError || ok.Content[0].(*sdk.TextContent).Text != `{"task_id":"x"}` {
		t.Errorf("call: %+v %v", ok, err)
	}
	bad, err := c.CallTool(ctx, &sdk.CallToolParams{Name: "create_task", Arguments: map[string]any{}})
	if err != nil || !bad.IsError {
		t.Errorf("an error must reach the model: %+v %v", bad, err)
	}
}

func TestKnowledge(t *testing.T) {
	ctx := context.Background()
	a, b := sdk.NewInMemoryTransports()
	s := NewKnowledge(func(_ context.Context, tool string, args json.RawMessage) (json.RawMessage, error) {
		if tool != assistant.KnowledgeRead {
			return nil, errors.New("not ready")
		}
		return args, nil
	})
	if _, err := s.Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	c, err := sdk.NewClient(&sdk.Implementation{Name: "test"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	l, err := c.ListTools(ctx, nil)
	if err != nil || len(l.Tools) != 3 || !l.Tools[0].Annotations.ReadOnlyHint {
		t.Fatalf("tools: %v %v", l, err)
	}
	if r, err := c.CallTool(ctx, &sdk.CallToolParams{Name: assistant.KnowledgeRead, Arguments: map[string]any{"path": "/a"}}); err != nil || r.IsError || r.Content[0].(*sdk.TextContent).Text != `{"path":"/a"}` {
		t.Errorf("call: %+v %v", r, err)
	}
	if r, err := c.CallTool(ctx, &sdk.CallToolParams{Name: assistant.KnowledgeSearch, Arguments: map[string]any{"query": "a"}}); err != nil || !r.IsError {
		t.Errorf("an error must reach the model: %+v %v", r, err)
	}
}
