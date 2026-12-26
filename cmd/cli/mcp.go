package main

import (
	"context"
	"errors"
	"flag"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/google/uuid"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"missioncontrol/integrations/mcp"
	"missioncontrol/internal/collector"
)

func init() {
	register("mcp", subcommand{summary: "MCP server on stdin and stdout, for the Claude app and other MCP clients", run: runMCP})
}

func runMCP(args []string) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	server := fs.String("server", envOr("AMC_SERVER_URL", "http://127.0.0.1:7410"), "address of the server, or AMC_SERVER_URL")
	file := fs.String("token-file", "", "file with the mcp token; the default is the variable AMC_MCP_TOKEN")
	chat := fs.String("assistant", "", "for the collector: serve the assistant of this run")
	config := fs.String("config", "", "with --assistant: the collector's configuration file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *chat != "" {
		return runAssistant(*chat, *config)
	}
	token := os.Getenv("AMC_MCP_TOKEN")
	if *file != "" {
		b, err := os.ReadFile(*file)
		if err != nil {
			return fail(err)
		}
		token = string(b)
	}
	token = strings.TrimSpace(token) // may be empty: a server without login accepts local clients
	if u, err := url.Parse(*server); err != nil || u.Host == "" {
		return fail(errors.New("the server address is not valid"))
	}
	return serve(mcp.New(*server, token))
}

func serve(s *sdk.Server) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := mcp.Run(ctx, s); err != nil {
		return fail(err)
	}
	return 0
}

// runAssistant uses the address and the token of the collector that started the run.
func runAssistant(execution, config string) int {
	if _, err := uuid.Parse(execution); err != nil {
		return fail(errors.New("--assistant needs the ID of a run"))
	}
	path, err := collector.ConfigPath(config)
	if err != nil {
		return fail(err)
	}
	c, err := collector.LoadConfig(path)
	if err != nil {
		return fail(err)
	}
	return serve(mcp.NewAssistant(c.ServerURL, c.Token, execution))
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}
