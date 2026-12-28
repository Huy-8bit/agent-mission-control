package mock

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"missioncontrol/providers/contracts"
)

var toolWord = regexp.MustCompile(`\bcall tool ([a-z0-9-]+)\.([A-Za-z0-9_-]+)(?:[ \t]+(\{.*\}))?`)

const toolTime = time.Minute

// server is a tool server of a run, in the file for the scripted process.
type server struct {
	Argv  []string `json:"argv"`
	Allow []string `json:"allow"` // tools that need no question
}

func writeServers(dir string, list []contracts.ToolServer) (string, error) {
	all := map[string]server{}
	for _, t := range list {
		if _, twice := all[t.Name]; twice || len(t.Argv()) == 0 {
			return "", fmt.Errorf("the tool server %q has no command or is there twice", t.Name)
		}
		all[t.Name] = server{t.Argv(), t.AllowTools}
	}
	b, err := json.Marshal(all)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "servers.json")
	return path, os.WriteFile(path, b, 0o600)
}

// callTool starts the tool server like a real provider does, and calls one tool.
func callTool(ctx context.Context, s server, tool string, in map[string]any, stderr io.Writer) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, toolTime)
	defer cancel()
	cmd := exec.Command(s.Argv[0], s.Argv[1:]...)
	cmd.Stderr = stderr
	c, err := sdk.NewClient(&sdk.Implementation{Name: "mock-agent", Version: "1"}, nil).Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		return "", fmt.Errorf("the tool server did not start: %w", err)
	}
	defer c.Close()
	if in == nil {
		in = map[string]any{}
	}
	r, err := c.CallTool(ctx, &sdk.CallToolParams{Name: tool, Arguments: in})
	if err != nil {
		return "", err
	}
	var text strings.Builder
	for _, x := range r.Content {
		if t, ok := x.(*sdk.TextContent); ok {
			text.WriteString(t.Text)
		}
	}
	if r.IsError {
		return "", errors.New(text.String())
	}
	return text.String(), nil
}
