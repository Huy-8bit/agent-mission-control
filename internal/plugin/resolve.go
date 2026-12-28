package plugin

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxValue  = 4000
	maxSecret = 64 << 10
)

// scalar brings a value of the configuration into one of the forms string, float64, bool.
func scalar(v any) (any, bool) {
	var f float64
	switch x := v.(type) {
	case string:
		return x, utf8.ValidString(x)
	case bool:
		return x, true
	case float64:
		f = x
	case int:
		f = float64(x)
	case int64:
		f = float64(x)
	default:
		return nil, false
	}
	if f == 0 {
		f = 0 // no negative zero
	}
	return f, !math.IsNaN(f) && !math.IsInf(f, 0)
}

// check returns the clean value for the field, or why it does not fit. The reason never
// repeats the value.
func (f *ConfigField) check(v any) (any, string) {
	v, ok := scalar(v)
	if !ok {
		return nil, "it must be one text, number or true or false."
	}
	switch f.Type {
	case TypeNumber:
		n, ok := v.(float64)
		switch {
		case !ok:
			return nil, "it must be a number."
		case f.Min != nil && n < *f.Min:
			return nil, "it must be at least " + number(*f.Min) + "."
		case f.Max != nil && n > *f.Max:
			return nil, "it must be at most " + number(*f.Max) + "."
		}
		return n, ""
	case TypeBoolean:
		if _, ok := v.(bool); !ok {
			return nil, "it must be true or false."
		}
		return v, ""
	}
	s, ok := v.(string)
	switch {
	case !ok:
		return nil, "it must be text."
	case len(s) > maxValue:
		return nil, fmt.Sprintf("it must have at most %d bytes.", maxValue)
	case !cleanText(s, false):
		return nil, "it must have no line breaks, control characters or invisible characters."
	case len(f.Options) > 0 && !slices.Contains(f.Options, s):
		return nil, "it must be one of: " + strings.Join(f.Options, ", ") + "."
	case (f.Type == TypeFile || f.Type == TypeDirectory) && s != "" && !filepath.IsAbs(s):
		return nil, "it must be a full path."
	}
	return s, ""
}

func number(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// CheckConfig checks the values that the person gave and returns them in their clean form.
// Empty ones are left out, so that the default counts. The path of an issue is the name of
// the setting.
func (m *Manifest) CheckConfig(config map[string]any) (clean map[string]any, issues []Issue) {
	clean = map[string]any{}
	for _, name := range sortedKeys(config) {
		f, v := m.Field(name), config[name]
		switch {
		case f == nil:
			issues = append(issues, Issue{UnknownConfigKey, short(name), "The plugin has no such setting."})
			continue
		case f.Sensitive:
			issues = append(issues, Issue{FieldInvalid, name, "This is a secret. Send it as a secret and not in the configuration."})
			continue
		case v == nil || v == "":
			continue
		}
		c, why := f.check(v)
		if why != "" {
			issues = append(issues, Issue{FieldInvalid, name, "The value does not fit: " + why})
			continue
		}
		if s, _ := c.(string); name == m.Server.External && isRunner(s) {
			issues = append(issues, Issue{CommandNotAllowed, name, "This program starts or fetches other programs. Choose the program that runs the plugin itself, for example the python of an environment."})
			continue
		}
		clean[name] = c
	}
	return clean, issues
}

// isRunner looks also behind links, because the name of a link can be anything.
func isRunner(program string) bool {
	if runners.MatchString(filepath.Base(program)) {
		return true
	}
	real, err := filepath.EvalSymlinks(program)
	return err == nil && runners.MatchString(filepath.Base(real))
}

// CheckSecrets checks changes of secrets. An issue never repeats a value.
func (m *Manifest) CheckSecrets(s Secrets) (issues []Issue) {
	for _, name := range sortedKeys(s) {
		f, v := m.Field(name), s[name]
		switch {
		case f == nil || !f.Sensitive:
			issues = append(issues, Issue{UnknownConfigKey, short(name), "The plugin has no such secret."})
		case v == nil:
		case *v == "":
			issues = append(issues, Issue{FieldInvalid, name, "A secret must not be empty. Remove it instead."})
		case len(*v) > maxSecret || strings.ContainsRune(*v, 0) || !utf8.ValidString(*v):
			issues = append(issues, Issue{FieldInvalid, name, "The secret is too long, or it is no text."})
		}
	}
	return issues
}

// CheckAllow checks the tools that shall run without a question: only declared ones that
// the author calls read-only.
func (m *Manifest) CheckAllow(allow []string) (issues []Issue) {
	for _, name := range allow {
		if !slices.ContainsFunc(m.Tools, func(t Tool) bool { return t.Name == name && t.ReadOnly }) {
			issues = append(issues, Issue{ToolInvalid, short(name), "Only a tool that the plugin declares as read_only can run without a question."})
		}
	}
	return issues
}

// Missing returns the required settings without a value. With any, the status is
// NEEDS_CONFIG.
func (m *Manifest) Missing(config map[string]any, secretsSet []string) (names []string) {
	for _, f := range m.UserConfig {
		v := config[f.Name]
		if f.Required && (f.Sensitive && !slices.Contains(secretsSet, f.Name) || !f.Sensitive && f.Default == nil && (v == nil || v == "")) {
			names = append(names, f.Name)
		}
	}
	return names
}

// Launch is how to start the server. Env holds secrets.
type Launch struct {
	Command string   `json:"command"` // a full path, or python3 or node to be looked up
	Args    []string `json:"args"`
	Dir     string   `json:"dir"`
	// Env has only what the plugin declares and CLAUDE_PLUGIN_*. The caller adds PATH, HOME
	// and the like.
	Env Env `json:"env"`
}

// Resolve fills in the placeholders. root is the folder with the checked files, data the
// writable folder of the plugin. A setting without a value becomes an empty text. Values
// are put in once and never read again as placeholders. An error names settings, never
// values.
func (m *Manifest) Resolve(root, data string, config map[string]any, secrets map[string]string) (*Launch, error) {
	if !filepath.IsAbs(root) || !filepath.IsAbs(data) {
		return nil, errors.New("the folders of the plugin must be full paths")
	}
	clean, issues := m.CheckConfig(config)
	if len(issues) > 0 {
		return nil, issues[0]
	}
	var set []string
	for name, v := range secrets {
		if v != "" {
			set = append(set, name)
		}
	}
	if l := m.Missing(clean, set); len(l) > 0 {
		return nil, fmt.Errorf("these settings have no value: %s", strings.Join(l, ", "))
	}
	fill := func(s string, secret bool) (string, error) {
		parts, err := split(s)
		if err != nil {
			return "", err
		}
		var b strings.Builder
		for _, p := range parts {
			switch p.ref {
			case rootVar:
				b.WriteString(root)
			case dataVar:
				b.WriteString(data)
			case configVar:
				f := m.Field(p.config)
				if f == nil {
					return "", fmt.Errorf("the setting %s is not declared", p.config)
				}
				if f.Sensitive {
					if !secret {
						return "", fmt.Errorf("the setting %s is a secret and must not be in the command or its arguments", p.config)
					}
					if strings.ContainsRune(secrets[p.config], 0) {
						return "", fmt.Errorf("the setting %s is no text", p.config)
					}
					b.WriteString(secrets[p.config])
					continue
				}
				v, ok := clean[p.config]
				if !ok {
					v = f.Default
				}
				switch x := v.(type) {
				case string:
					b.WriteString(x)
				case float64:
					b.WriteString(number(x))
				case bool:
					b.WriteString(strconv.FormatBool(x))
				}
			default:
				b.WriteString(p.lit)
			}
		}
		return b.String(), nil
	}
	l := &Launch{Args: []string{}, Dir: data, Env: Env{}}
	var err error
	if l.Command, err = fill(m.Server.Command, false); err != nil {
		return nil, err
	}
	if flags[l.Command] == nil && !filepath.IsAbs(l.Command) {
		return nil, errors.New("the command of the plugin is no full path")
	}
	for _, a := range m.Server.Args {
		v, err := fill(a, false)
		if err != nil {
			return nil, err
		}
		l.Args = append(l.Args, v)
	}
	for k, a := range m.Server.Env {
		if l.Env[k], err = fill(a, true); err != nil {
			return nil, err
		}
	}
	l.Env["CLAUDE_PLUGIN_ROOT"], l.Env["CLAUDE_PLUGIN_DATA"] = root, data
	l.Env["PYTHONDONTWRITEBYTECODE"] = "1" // __pycache__ would change the digest
	return l, nil
}
