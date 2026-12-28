package shell

import "testing"

func TestUnwrap(t *testing.T) {
	for in, want := range map[string]string{
		`/bin/zsh -lc 'git status'`:       "git status",
		`/bin/zsh -lc 'echo '\''a b'\'''`: "echo 'a b'",
		`bash -lc "echo \"\$X\" it's"`:    `echo "$X" it's`,
		`/bin/zsh -lc 'a' extra`:          `/bin/zsh -lc 'a' extra`,
		`/bin/zsh -lc 'open`:              `/bin/zsh -lc 'open`,
		`git status`:                      "git status",
		"":                                "",
	} {
		if got := Unwrap(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

func TestReads(t *testing.T) {
	for _, s := range []string{
		"cat a.go", "/bin/cat a.go", "sed -n '1,200p' a.go", "head -50 a.go", "tail -n 5 a.go", "nl -ba a.go", "less a.go", "awk '{print}' a.go",
		"rg -n foo", "rg foo src | head", "grep -rn foo .", "git show HEAD:a.go", "git diff", "git -C x diff --stat", "git log -p", "git log --patch -1", "git blame a",
		"git grep foo", "git -c alias.x=show x", "git stash show -p", "git add -p", "git x",
		"cd x && cat a.go", "ls; cat a.go", "ls\ncat a.go", "go test ./... ; cat log", "false || cat a", "sleep 1 & cat a", "(cd x; cat a)", "{ cat a; }",
		"cat a.go | go run .", "ls | xargs cat", "ls | xargs -n1 sh -c 'cat $0'", "find . -name '*.go' -exec cat {} +", "find . -exec /bin/cat {} \\;",
		"for f in *.go; do cat $f; done", "if true; then cat a; fi", "while read l; do echo $l; done < a.go", "echo $(cat a)", "echo \"$(<a)\"", "echo `cat a`",
		"X=1 cat a", "env X=1 cat a", "sudo -u me cat a", "timeout 5 cat a", "bash -c 'cat a'", "bash -lc \"sh -c 'cat a'\"", "zsh -lc 'cat a'",
		"/bin/zsh -lc 'cat a'", "$PAGER a", "c'a't a", "ca\\t a", "\"cat\" a", "eval 'c'at a", "alias x=cat; x a", ". ./a", "python3 -c 'print(open(\"a\").read())'",
		"python - <<'EOF'\nprint(open('a').read())\nEOF", "node -e 'x'", "perl -ne 'print' a", "ruby -pe 1 a", "python3 -m json.tool a", "python3.12 -c x",
		"docker exec x cat /a", "ssh host cat /a", "cat <<EOF\nx\nEOF", "diff a b", "jq . a.json", "base64 a", "xxd a", "sort a", "tar -xOf a.tar", "unzip -p a.zip",
		"go test ./... | cat a.go", "go test ./... | grep -r x", "go test ./... | grep x a.go", "go test ./... | tail -n 5 a", "go test | sed 'r a'", "go test | awk '{getline x < \"a\"}'",
		"ls | grep -f a", "echo 'unfinished", "echo x \\", "cat a |\n grep b", "ls 2>/dev/null; cat a 2>/dev/null", "diff <(sort a) <(sort b)", "Get-Content a", "busybox cat a",
	} {
		if !Reads(s) {
			t.Errorf("the output is kept: %s", s)
		}
	}
	for _, s := range []string{
		"", "go test ./...", "go test ./... 2>&1", "go test ./... 2>&1 | tail -20", "go test ./... | tail -n 20", "go test ./... |& grep FAIL", "npm test | grep -v ok | head -5",
		"make check", "cd web && npm run build", "npm run diff", "go test ./internal/diff", "git status --short", "git add a && git commit -m 'cat and dog'", "git log --oneline -5",
		"git -C x status", "git push origin main", "ls -la", "find . -name '*.go'", "pwd", "wc -l a.go", "echo hi", "echo 'cat a'", "echo hi > a.txt", "touch a && ls", "mkdir -p x",
		"python3 -m pytest -q", "python3 build.py", "node build.js", "pytest -q | sed -n '1,20p'", "cargo test 2>&1 | sed 's/x/y/g'", "bash scripts/test.sh", "FOO=1 go build ./...",
		"timeout 60 go test ./sort", "time go test ./...", "env X=1 go vet ./...", "go test ./... \\\n -run X", "npm test < /dev/null", "for i in 1 2; do go test ./...; done",
		"ls # cat a", "sh -c 'go test ./...'", "make lint &> /dev/null; echo $?", "test -f a && echo yes", "go test ./... |\n tail -3",
	} {
		if Reads(s) {
			t.Errorf("the output is dropped: %s", s)
		}
	}
}

func FuzzReads(f *testing.F) {
	f.Add("cat 'a' | (b && c) > d")
	f.Fuzz(func(t *testing.T, s string) {
		Reads(s)
		Unwrap(s)
		if Reads("cat a; "+s) != true {
			t.Errorf("hidden by %q", s)
		}
	})
}
