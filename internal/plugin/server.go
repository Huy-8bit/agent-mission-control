package plugin

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"missioncontrol/internal/knowledge"
)

const (
	rootVar   = "${CLAUDE_PLUGIN_ROOT}"
	dataVar   = "${CLAUDE_PLUGIN_DATA}"
	configVar = "${user_config."
)

// part is a piece of a value: a literal text, or a placeholder.
type part struct {
	lit    string
	ref    string // "", rootVar, dataVar or configVar
	config string // the name after user_config.
}

// split takes a value apart. Anything that looks like a placeholder and is none that we
// fill in is an error, because it would reach the program as it is.
func split(s string) (out []part, err error) {
	for {
		i := strings.Index(s, "${")
		if i < 0 {
			break
		}
		end := strings.IndexByte(s[i:], '}')
		if end < 0 {
			return nil, fmt.Errorf("the placeholder %s has no }", short(s[i:]))
		}
		if i > 0 {
			out = append(out, part{lit: s[:i]})
		}
		v := s[i : i+end+1]
		switch name := strings.TrimSuffix(strings.TrimPrefix(v, configVar), "}"); {
		case v == rootVar || v == dataVar:
			out = append(out, part{ref: v})
		case strings.HasPrefix(v, configVar) && fieldRe.MatchString(name):
			out = append(out, part{ref: configVar, config: name})
		default:
			return nil, fmt.Errorf("the placeholder %s is not known. Known are %s, %s and ${user_config.NAME}", short(v), rootVar, dataVar)
		}
		s = s[i+end+1:]
	}
	if s != "" {
		out = append(out, part{lit: s})
	}
	return out, nil
}

// below returns the path of a value that is only a path below the folder of the plugin.
func below(parts []part) (rel string, ok bool) {
	if len(parts) == 2 && parts[0].ref == rootVar && strings.HasPrefix(parts[1].lit, "/") {
		return parts[1].lit[1:], true
	}
	return "", false
}

// runners start another program or fetch one, so the digest would not cover what runs.
var runners = regexp.MustCompile(`(?i)^(?:(?:ba|z|da|k|c|tc|fi|a)?sh|pwsh|powershell|cmd|env|busybox|npx|npm|pnpm|pnpx|yarn|bunx?|deno|uvx?|pipx?[0-9.]*|docker|podman|nerdctl|sudo|doas|xargs|nohup|osascript|curl|wget)(?:\.exe|\.cmd|\.bat)?$`)

// flags of the interpreters that change nothing about which program runs.
var flags = map[string][]string{
	"python3": {"-u", "-B", "-E", "-s", "-S", "-I", "-O", "-OO"},
	"node":    {"--no-warnings", "--no-deprecation", "--enable-source-maps"},
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// reservedEnv are set by Mission Control, or make a program load code from elsewhere.
var reservedEnv = regexp.MustCompile(`^(?:PATH|HOME|USER|LOGNAME|SHELL|TMPDIR|LANG|LC_.*|CLAUDE_.*|AMC_.*|LD_.*|DYLD_.*|NODE_OPTIONS|PYTHONSTARTUP|PYTHONHOME|PYTHONINSPECT|PYTHONUSERBASE|PYTHONEXECUTABLE|PYTHONBREAKPOINT|PYTHONWARNINGS|PYTHONDONTWRITEBYTECODE|PYTHONPYCACHEPREFIX|BASH_ENV|ENV|IFS|SHELLOPTS|BASHOPTS|PERL5OPT|PERL5LIB|RUBYOPT|RUBYLIB|JAVA_TOOL_OPTIONS|_JAVA_OPTIONS|JDK_JAVA_OPTIONS)$`)

func (p *parser) server() {
	f, ok := p.files[ServerFile]
	if !ok {
		p.issue(ServerInvalid, ServerFile, "The plugin has no .mcp.json. Add it with exactly one server below mcpServers.")
		return
	}
	n, err := parseJSON(f.Data)
	if err != nil {
		p.issue(ServerInvalid, ServerFile, "This is no valid JSON: %v.", err)
		return
	}
	if n.kind != '{' || n.obj["mcpServers"] == nil || n.obj["mcpServers"].kind != '{' || len(n.obj["mcpServers"].keys) != 1 {
		p.issue(ServerInvalid, inServers+"mcpServers", "There must be an object mcpServers with exactly one server.")
		return
	}
	name := n.obj["mcpServers"].keys[0]
	at, x := inServers+"mcpServers."+short(name), n.obj["mcpServers"].obj[name]
	if !toolRe.MatchString(name) {
		p.issue(ServerInvalid, at, "The name of the server may have only letters, digits, _ and -, and at most 64 characters.")
	}
	if x.kind != '{' {
		p.issue(ServerInvalid, at, "A server must be an object with command, args and env.")
		return
	}
	if t := x.obj["type"]; x.obj["url"] != nil || t != nil && (t.kind != 's' || t.str != "stdio") {
		p.issue(ServerInvalid, at, "Only a server on stdin and stdout is supported. Remove url and type, and give a command.")
		return
	}
	p.only(ServerInvalid, at, x, "type", "command", "args", "env")
	s := &p.m.Server
	*s = Server{Name: name, Args: []string{}, Env: map[string]string{}}
	s.Command = p.text(ServerInvalid, at+".command", x.obj["command"], true, maxText, false)
	if a := x.obj["args"]; a != nil && a.kind != '[' {
		p.issue(ServerInvalid, at+".args", "args must be a list of texts.")
	} else if a != nil && len(a.arr) > maxArgs {
		p.issue(ServerInvalid, at+".args", "There are too many arguments. Use at most %d.", maxArgs)
	} else if a != nil {
		for i, v := range a.arr {
			at := fmt.Sprintf("%s.args[%d]", at, i)
			s.Args = append(s.Args, p.text(ServerInvalid, at, v, false, maxText, false))
			p.value(at, s.Args[i], true)
		}
	}
	if s.Command != "" {
		p.command(at)
	}
	e := x.obj["env"]
	if e == nil {
		return
	}
	if e.kind != '{' || len(e.keys) > maxTools {
		p.issue(ServerInvalid, at+".env", "env must be an object with at most %d texts.", maxTools)
		return
	}
	for _, k := range e.keys {
		p.env(at+".env."+short(k), k, e.obj[k])
	}
}

// value checks the placeholders of one value. nil means that it has an issue.
func (p *parser) value(at, s string, argument bool) []part {
	parts, err := split(s)
	if err != nil {
		p.issue(ServerInvalid, at, "This value is not valid: %v.", err)
		return nil
	}
	good := true
	for i, x := range parts {
		switch {
		case x.ref == configVar && !p.fields[x.config]:
			p.issue(UnknownConfigKey, at, "The setting %s is not declared. Add it to userConfig in plugin.json.", x.config)
			good = false
		case x.ref == configVar && argument && p.secrets[x.config]:
			p.issue(SecretInArgs, at, "The setting %s is sensitive, and every program on the machine can read arguments. Give it to the server in env.", x.config)
			good = false
		case x.ref == rootVar && i+1 < len(parts) && strings.HasPrefix(parts[i+1].lit, "/"):
			if rel := strings.TrimSuffix(parts[i+1].lit[1:], "/"); rel != "" {
				if _, err := knowledge.CleanPath(rel); err != nil {
					p.issue(UnsafePath, at, "This must stay below the folder of the plugin: %v.", err)
					good = false
				}
			}
		}
	}
	if !good {
		return nil
	}
	return parts
}

func (p *parser) isDir(rel string) bool {
	for name := range p.files {
		if strings.HasPrefix(name, strings.TrimSuffix(rel, "/")+"/") {
			return true
		}
	}
	return false
}

func (p *parser) command(server string) {
	s, at := &p.m.Server, server+".command"
	// A file that is named has to be there, or the server could never start.
	for i, a := range s.Args {
		if parts, err := split(a); err == nil {
			if rel, ok := below(parts); ok {
				if _, there := p.files[rel]; !there && !p.isDir(rel) {
					p.issue(ServerInvalid, fmt.Sprintf("%s.args[%d]", server, i), "The plugin has no file %s.", short(rel))
				}
			}
		}
	}
	parts := p.value(at, s.Command, true)
	if parts == nil {
		return
	}
	if rel, ok := below(parts); ok {
		if f, there := p.files[rel]; !there {
			p.issue(ServerInvalid, at, "The plugin has no file %s.", short(rel))
		} else if !f.Exec {
			p.issue(ServerInvalid, at, "The file %s is not executable. Run chmod +x and pack the plugin with a program that keeps this, or start it with python3 or node.", short(rel))
		}
		return
	}
	if len(parts) == 1 && parts[0].ref == configVar {
		name := parts[0].config
		f := p.m.Field(name)
		if f == nil {
			return // its declaration already has an issue
		}
		if f.Type != TypeFile || !f.Required || f.Default != nil {
			p.issue(CommandNotAllowed, at, "The setting %s chooses the program, so it must have the type file, \"required\": true and no default.", name)
		}
		s.External = name
		return
	}
	known := flags[s.Command]
	if known == nil {
		why := "Use python3 or node with a file of the plugin, a file below " + rootVar + ", or ${user_config.NAME} of the type file for a program that the person chooses."
		if base := path.Base(strings.ReplaceAll(s.Command, `\`, "/")); runners.MatchString(base) {
			why = "It starts or fetches other programs, so the person could not see what runs. " + why
		}
		p.issue(CommandNotAllowed, at, "The command %s is not allowed. %s", short(s.Command), why)
		return
	}
	for i, a := range s.Args {
		at := fmt.Sprintf("%s.args[%d]", server, i)
		if slices.Contains(known, a) {
			continue
		}
		if strings.HasPrefix(a, "-") {
			p.issue(CommandNotAllowed, at, "The option %s is not allowed before the file that %s runs. Allowed are: %s.", short(a), s.Command, strings.Join(known, ", "))
			return
		}
		parts, err := split(a)
		rel, ok := below(parts)
		if _, there := p.files[rel]; err == nil && (!ok || !there && p.isDir(rel)) {
			p.issue(CommandNotAllowed, at, "%s must run a file of the plugin. Write %s/ and its name.", s.Command, rootVar)
		}
		return
	}
	p.issue(ServerInvalid, server+".args", "%s needs a file of the plugin to run. Add %s/ and its name.", s.Command, rootVar)
}

func (p *parser) env(at, name string, n *node) {
	if !envName.MatchString(name) {
		p.issue(ServerInvalid, at, "The name of a variable may have only letters, digits and _, and must not begin with a digit.")
		return
	}
	if reservedEnv.MatchString(strings.ToUpper(name)) {
		p.issue(ServerInvalid, at, "A plugin must not set this variable. Use another name.")
		return
	}
	v := p.text(ServerInvalid, at, n, true, maxText, false)
	if v == "" {
		return
	}
	p.m.Server.Env[name] = v
	parts := p.value(at, v, false)
	if parts == nil {
		return
	}
	if up := strings.ToUpper(name); up == "PYTHONPATH" || up == "NODE_PATH" {
		if _, ok := below(parts); !ok && v != rootVar {
			p.issue(ServerInvalid, at, "This may only be one folder of the plugin, such as %s/lib.", rootVar)
		}
	}
	if !looksSecret(name) {
		return
	}
	open := "" // a setting that is not sensitive
	for _, x := range parts {
		switch {
		case x.ref == rootVar || x.ref == dataVar || p.secrets[x.config]:
			return
		case x.ref == configVar:
			if f := p.m.Field(x.config); f == nil || f.Type != TypeString || len(f.Options) > 0 {
				return
			}
			open = x.config
		}
	}
	if open != "" {
		p.issue(SecretNotSensitive, at, "The name says that this is a secret, but the setting %s is not sensitive. Add \"sensitive\": true to it, or choose another name.", open)
	} else {
		p.issue(SecretNotSensitive, at, "The name says that this is a secret, and its value is in the plugin. Remove it and ask for it with a sensitive setting in userConfig.")
	}
}
