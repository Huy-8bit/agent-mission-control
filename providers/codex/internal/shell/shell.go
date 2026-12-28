// Package shell looks at the commands that Codex runs, without running anything.
package shell

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Unwrap returns the script that a shell runs. Codex reports "/bin/zsh -lc 'git status'".
func Unwrap(command string) string {
	w, ok := words(command)
	if ok && len(w) == 3 && (w[1] == "-lc" || w[1] == "-c") && slices.Contains([]string{"sh", "bash", "zsh"}, base(w[0])) {
		return w[2]
	}
	return command
}

func base(s string) string { return s[strings.LastIndexAny(s, `/\`)+1:] }

// words splits a quoted command line as a shell does, without any expansion.
func words(s string) ([]string, bool) {
	c, ok := parse(s, false)
	if !ok || len(c) != 1 {
		return nil, false
	}
	return c[0].words, true
}

// command is one simple command of a script.
type command struct {
	words []string
	piped bool // its input is the output of the command before it
}

// parse splits a script into simple commands. With script=false, only quotes and blanks
// have a meaning. It reports false for what it does not understand.
func parse(s string, script bool) (out []command, ok bool) {
	var w strings.Builder
	var cur command
	in, quote := false, rune(0)
	word := func() {
		if in {
			cur.words = append(cur.words, w.String())
			w.Reset()
			in = false
		}
	}
	end := func(piped bool) {
		word()
		if len(cur.words) > 0 || !script {
			out = append(out, cur)
		}
		cur = command{piped: piped}
	}
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		next := byte(0)
		if i < len(s) {
			next = s[i]
		}
		switch {
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				w.WriteRune(r)
			}
		case r == '\\':
			if i >= len(s) {
				return nil, false
			}
			n, size := utf8.DecodeRuneInString(s[i:])
			i += size
			if n == '\n' && script {
				continue
			}
			if quote == '"' && !strings.ContainsRune("$`\"\\\n", n) {
				w.WriteByte('\\')
			}
			in = true
			w.WriteRune(n)
		case script && (r == '`' || r == '$' && next == '('):
			return nil, false // the output of another command
		case quote == '"':
			if r == '"' {
				quote = 0
			} else {
				w.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == ' ' || r == '\t' || r == '\n' && !script:
			word()
		case !script:
			in = true
			w.WriteRune(r)
		case r == '<':
			rest := strings.TrimLeft(s[i:], " ")
			if !strings.HasPrefix(rest, "/dev/null") {
				return nil, false // a file, a here-document or a process as the input
			}
			i = len(s) - len(rest) + len("/dev/null")
			word()
		case r == '>':
			if next == '(' {
				return nil, false
			}
			if _, err := parseFD(w.String()); in && err {
				word()
			} else { // the number of a stream, as in 2>
				w.Reset()
				in = false
			}
			for i < len(s) && strings.IndexByte(">|&", s[i]) >= 0 {
				i++
			}
		case r == '&' && next == '>':
			word()
		case r == '|':
			if next == '|' {
				i++
				end(false)
				break
			}
			if next == '&' {
				i++
			}
			end(true)
		case r == '&' || r == ';' || r == '\n' || r == '(' || r == ')':
			piped := cur.piped && len(cur.words) == 0 && !in && r != ';' // a pipe goes on in the next line or group
			end(piped)
		case r == '#' && !in:
			for i < len(s) && s[i] != '\n' {
				i++
			}
		default:
			in = true
			w.WriteRune(r)
		}
	}
	end(false)
	return out, quote == 0
}

// parseFD reports true if s is not the number of a stream.
func parseFD(s string) (string, bool) { return s, s == "" || strings.Trim(s, "0123456789") != "" }

func set(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

var (
	// readers print what is in files.
	readers = set(`cat tac bat batcat head tail nl less more most pg pr view look sed gsed awk gawk mawk nawk
		rg rga grep egrep fgrep zgrep pcregrep ag ack ug ugrep diff colordiff sdiff diff3 cmp comm delta patch cut sort uniq tr rev fold fmt
		paste join column expand unexpand strings xxd od hexdump hd base64 base32 uuencode jq yq xq dasel gron xmllint plutil
		zcat gzcat bzcat xzcat zstdcat lz4cat zless dd tee csplit pdftotext textutil pandoc glow mdcat sqlite3 vi vim nvim ed ex emacs nano
		type gc get-content select-string sls findstr alias eval source .`)
	// plain are the readers that are looked for in the arguments of any program, as in
	// "docker exec x cat file" or "find . -exec cat {} +".
	plain = set("cat bat sed awk grep egrep rg head tail less nl")
	// runners run the command in their arguments.
	runners = set("xargs env time nice nohup command builtin exec sudo doas timeout gtimeout stdbuf caffeinate setsid parallel watch script unbuffer busybox")
	shells  = set("sh bash zsh dash ksh fish")
	// inline can get their program as an argument, which can do anything.
	inline   = set("python python3 node deno bun ruby perl php lua osascript tclsh pwsh powershell rscript julia swift")
	keywords = set("if then elif else fi for while until do done case esac { } ! time select function in")
	// gitQuiet are the commands of Git that print no content of files. Others can, or can
	// be an alias.
	gitQuiet = set(`status add commit push pull fetch branch checkout switch restore merge rebase reset rev-parse remote tag init clone
		ls-files ls-tree ls-remote worktree clean rm mv describe rev-list apply cherry-pick revert gc merge-base for-each-ref symbolic-ref
		check-ignore update-index shortlog log stash version help`)

	inlineProgram = regexp.MustCompile(`^(-$|-[A-Za-z]*[ceEpr]$|--(eval|print|command|run)\b|eval$)`)
	assignment    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)
	lineRange     = regexp.MustCompile(`^(\d+|\$)?(,(\d+|\$))?[pdq]$`)
	substitute    = regexp.MustCompile(`^s(/[^/]*/[^/]*/|\|[^|]*\|[^|]*\||#[^#]*#[^#]*#|,[^,]*,[^,]*,)[gIip0-9]*$`)
)

// Reads reports whether the output of a script can be the content of files, which is not
// captured. In doubt it reports true. A filter at the end of a pipe, such as
// "go test ./... | tail -20", shows only the output of the command before it.
func Reads(script string) bool { return reads(script, 0) }

func reads(script string, depth int) bool {
	commands, ok := parse(script, true)
	if !ok || depth > 4 {
		return true
	}
	return slices.ContainsFunc(commands, func(c command) bool { return c.reads(depth) })
}

func (c command) reads(depth int) bool {
	w := c.words
	for len(w) > 0 && (keywords[w[0]] || assignment.MatchString(w[0])) {
		w = w[1:]
	}
	if len(w) == 0 {
		return false
	}
	name, args := strings.TrimSuffix(strings.ToLower(base(w[0])), ".exe"), w[1:]
	switch {
	case strings.ContainsAny(w[0], "$*?[{"):
		return true // not known before it runs
	case readers[name]:
		return !c.piped || !filters(name, args)
	case name == "git":
		return gitReads(args)
	case shells[name]:
		if i := slices.IndexFunc(args, func(a string) bool {
			return strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.HasSuffix(a, "c")
		}); i >= 0 && i+1 < len(args) {
			return reads(args[i+1], depth+1)
		}
		return len(args) == 0 || args[0] == "-s" || args[0] == "-"
	case runners[name]:
		for i, a := range args {
			n := a
			if strings.HasPrefix(a, "/") {
				n = base(a)
			}
			if readers[n] || n == "git" || shells[n] || inline[n] || runners[n] {
				if (command{words: args[i:]}).reads(depth + 1) {
					return true
				}
			}
		}
		return name == "xargs" && slices.Contains(args, "echo")
	case inline[strings.TrimRight(name, "0123456789.")] || inline[name]:
		if len(args) == 0 || slices.ContainsFunc(args, inlineProgram.MatchString) {
			return true
		}
		if i := slices.Index(args, "-m"); i >= 0 && i+1 < len(args) && !slices.Contains([]string{"pytest", "unittest", "pip", "mypy", "ruff", "black", "build", "venv", "compileall", "py_compile"}, args[i+1]) {
			return true
		}
		return false
	case name == "tar" || name == "unzip" || name == "gzip" || name == "gunzip" || name == "xz" || name == "zstd" || name == "bzip2":
		return true // some of their options print the files
	}
	return slices.ContainsFunc(args, func(a string) bool { return plain[a] || strings.HasPrefix(a, "/") && plain[base(a)] })
}

// filters reports whether a reader in a pipe works only on its input: it names no file.
func filters(name string, args []string) bool {
	var operands []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-":
		case name != "tr" && (a == "-n" || a == "-c") && (name == "head" || name == "tail"):
			i++ // the number
		case strings.HasPrefix(a, "+") && name == "tail":
		case strings.HasPrefix(a, "-"):
			if strings.HasPrefix(a, "--") && (strings.Contains(a, "file") || strings.Contains(a, "recursive")) {
				return false
			}
			if !strings.HasPrefix(a, "--") && (strings.Contains(a, "f") || strings.ContainsAny(a, "rR")) && name != "sort" && name != "tail" {
				return false // patterns from a file, or a search in directories
			}
		default:
			operands = append(operands, a)
		}
	}
	switch name {
	case "cat", "head", "tail", "nl", "less", "more", "sort", "uniq", "rev", "fold", "column":
		return len(operands) == 0
	case "tr":
		return true // it takes no files
	case "grep", "egrep", "fgrep", "rg":
		return len(operands) == 1
	case "sed", "gsed":
		return len(operands) == 1 && (lineRange.MatchString(operands[0]) || substitute.MatchString(operands[0]))
	case "awk", "gawk", "jq":
		return len(operands) == 1 && !strings.Contains(operands[0], "getline") && !strings.Contains(operands[0], "input")
	}
	return false
}

func gitReads(args []string) bool {
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "-C":
			if len(args) < 2 {
				return true
			}
			args = args[2:]
		case "--no-pager":
			args = args[1:]
		default:
			return true // -c can define an alias
		}
	}
	if len(args) == 0 {
		return false
	}
	if !gitQuiet[args[0]] || args[0] == "stash" && slices.Contains(args, "show") {
		return true
	}
	for _, a := range args[1:] {
		if a == "--" {
			break
		}
		for _, p := range []string{"--patch", "--cc", "--unified", "--word-diff", "--color-words", "--binary", "--function-context", "--diff", "--remerge-diff", "--show-current-patch", "--verbose"} {
			if strings.HasPrefix(a, p) {
				return true
			}
		}
		// A short option with a patch in it, such as -p or -vp. "-1" and "-n5" are counts.
		if len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.Trim(a[1:], "0123456789") != "" {
			switch args[0] {
			case "log", "stash", "reset":
				if a[1] != 'n' && a != "-q" {
					return true
				}
			case "add", "checkout", "restore", "commit":
				if a[1] != 'm' && strings.ContainsAny(a, "pev") {
					return true
				}
			}
		}
	}
	return false
}
