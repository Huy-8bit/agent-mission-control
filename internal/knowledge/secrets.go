package knowledge

import (
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"missioncontrol/internal/redact"
)

// plain takes accents away, also decomposed ones: "Mật khẩu" becomes "Mat khau".
func plain(s string) string {
	if ascii(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < utf8.RuneSelf {
			b.WriteByte(byte(r))
			continue
		}
		if int(r) >= len(plainRunes()) || plainRunes()[r] == odd {
			return plainSlow(s)
		}
		b.WriteString(plainRunes()[r])
	}
	return b.String()
}

// plainRunes has the result for each character that it does not depend on its neighbours for.
var plainRunes = sync.OnceValue(func() *[0x2100]string { // a pointer, because each call would copy the table
	t := new([0x2100]string)
	for r := range rune(len(t)) {
		if t[r] = plainSlow(string(r)); norm.NFKD.PropertiesString(string(r)).CCC() != 0 && !unicode.Is(unicode.Mn, r) {
			t[r] = odd
		}
	}
	return t
})

const odd = "\xff"

func plainSlow(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == 'đ':
			return 'd'
		case r == 'Đ':
			return 'D'
		case unicode.Is(unicode.Mn, r):
			return -1
		case r == '\u00a0':
			return ' '
		}
		return r
	}, norm.NFKD.String(s))
}

func ascii(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

const gap = `[\s_.+-]*`

var secretNames = []struct {
	detail string
	re     *regexp.Regexp // on the plain, lower-case name
}{
	{"environment file", regexp.MustCompile(`^\.env|\.env$`)},
	{"access token", regexp.MustCompile(`^\.?github` + gap + `token|^\.?(?:git|npm|pypi|vault)` + gap + `token(?:s)?(?:\.[a-z]+)?$`)},
	{"access token", regexp.MustCompile(`^tokens?(?:\.(?:txt|json))?$|^(?:[a-z0-9]+[\s_.-]+)*(?:access|auth|api|refresh|bot|secret|private|personal|deploy)` + gap + `(?:token|key)s?(?:\.(?:txt|json|csv|ya?ml|conf|ini))?$`)},
	{"password file", regexp.MustCompile(`(?:^|[^a-z0-9])mat` + gap + `khau`)},
	{"password file", regexp.MustCompile(`^(?:passwords?|passwd|\.htpasswd|\.netrc|_netrc|\.npmrc|\.pypirc|\.pgpass|pgpass\.conf|\.my\.cnf)(?:\.[a-z]+)?$`)},
	{"credentials", regexp.MustCompile(`credential`)},
	{"login information", regexp.MustCompile(`thong` + gap + `tin` + gap + `dang` + gap + `nhap`)},
	{"key file", regexp.MustCompile(`\.(?:pem|key|p12|pfx|jks|keystore|kdbx?|ppk|p8|asc|gpg)$|^id_(?:rsa|dsa|ecdsa|ed25519)`)},
	{"cluster access", regexp.MustCompile(`^\.?kube` + gap + `config`)},
	{"secrets file", regexp.MustCompile(`^\.?secrets?(?:\.|$)`)},
	{"bot settings", regexp.MustCompile(`telegram[\w.-]*\.(?:json|ya?ml|toml|ini|conf|cfg|properties)$|telegram` + gap + `(?:bot` + gap + `)?(?:token|config|secret)`)},
}

// SecretName reports a name that says it holds a secret, in any segment of the path.
func SecretName(rel string) (detail string, bad bool) {
	for _, s := range strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' }) {
		s = strings.TrimSpace(strings.ToLower(plain(s)))
		for _, n := range secretNames {
			if n.re.MatchString(s) {
				return n.detail, true
			}
		}
	}
	return "", false
}

// SecretContent searches the content for secrets. Detail names the kind and the line.
func SecretContent(name string, b []byte) (detail string, bad bool) {
	detail, bad, _ = Scan(name, b)
	return detail, bad
}

// HideSecrets replaces every line that SecretContent would find by a mark. The other lines
// stay as they are, without bytes that are no text. details names the kinds and lines, never the values.
func HideSecrets(text string) (out string, details []string) {
	text = strings.ReplaceAll(strings.ToValidUTF8(text, "\uFFFD"), "\x00", "")
	lines := strings.Split(text, "\n")
	for range 8 { // a line can become the first of its kind when another is gone
		found := hits("text.md", strings.TrimPrefix(strings.Join(lines, "\n"), "\uFEFF"))
		if len(found) == 0 {
			return strings.Join(lines, "\n"), details
		}
		for _, h := range found {
			details = append(details, fmt.Sprintf("%s, line %d", h.kind, h.from+1))
			for i := h.from; i <= h.to; i++ {
				end := ""
				if strings.HasSuffix(lines[i], "\r") {
					end = "\r"
				}
				lines[i] = "[REDACTED:" + h.kind + "]" + end
			}
		}
	}
	return "[REDACTED:secret]", append(details, "secret, whole text")
}

// hit is a run of lines, counted from 0, that hold one secret.
type hit struct {
	from, to int
	kind     string
}

const (
	kindPassword = "password"
	kindLabel    = "labelled-secret"
	kindBot      = "telegram-token"
	kindLone     = "lone-token"
)

// stems are texts of which every secret with a name or a known shape has one on its line.
// They keep the slow patterns away from ordinary text.
var stems = func() *[1 << 16][]string {
	t := &[1 << 16][]string{}
	for _, s := range append(redact.Hints(), "pass", "pw", "mk", "pin", "token", "key", "secret", "kh", "bi m", "b\u00ed m", "bi\u0301 m", "user", "account", "login", "tk",
		"identified by", "curl", "mysql", "mariadb", "redis-cli", "\xef\xbc", "\xef\xbd") {
		i := int(s[0])<<8 | int(s[1])
		if !slices.Contains(t[i], s) {
			t[i] = append(t[i], s)
		}
	}
	return t
}()

func lower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

func hot(l string) bool {
	digits := 0
	for i := 0; i+1 < len(l); i++ {
		c := lower(l[i])
		if c == ':' && digits >= 6 {
			return true // perhaps the token of a bot
		}
		if '0' <= c && c <= '9' {
			digits++
		} else {
			digits = 0
		}
	next:
		for _, s := range stems[int(c)<<8|int(lower(l[i+1]))] {
			if len(l)-i < len(s) {
				continue
			}
			for j := 2; j < len(s); j++ {
				if lower(l[i+j]) != s[j] {
					continue next
				}
			}
			return true
		}
	}
	return false
}

// hits lists all secrets of a text in the order of their lines.
func hits(name, s string) []hit {
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	warm := make([]bool, len(lines))
	any := false
	for i, l := range lines {
		warm[i] = hot(l)
		any = any || warm[i]
	}
	var out []hit
	if t := strings.TrimSpace(s); len(t) <= 4096 && !strings.ContainsAny(t, " \t\r\n") && random(t) {
		for i, l := range lines {
			if strings.TrimSpace(l) != "" {
				out = append(out, hit{i, i, kindLone})
			}
		}
	}
	if !any {
		return out
	}
	kept, k := make([]bool, len(lines)), newKeeper()
	for i, l := range lines {
		kept[i] = k.next(l, warm[i])
	}
	out = append(out, shapes(lines, kept)...)
	out = append(out, htmlTables(s)...)
	out = append(out, labels(name, lines, warm)...)
	slices.SortStableFunc(out, func(a, b hit) int { return a.from - b.from })
	return out
}

// keeper chooses the lines that shapes looks at: the warm ones and what follows directly.
type keeper struct{ line, until int }

func newKeeper() keeper { return keeper{until: -1} }

func (k *keeper) next(l string, warm bool) bool {
	i := k.line
	k.line++
	if warm {
		k.until = max(k.until, i+2)
		if up := strings.ToUpper(l); strings.Contains(up, "PRIVATE KEY") {
			if strings.Contains(up, "BEGIN") && !strings.Contains(up, "END ") {
				k.until = max(k.until, i+keyLines)
			} else {
				k.until = i + 2
			}
		}
	}
	return i <= k.until
}

// keyLines is how far the end of a private key may be.
const keyLines = 400

// shapes applies the patterns that look at more than one line to the lines that are kept.
func shapes(lines []string, kept []bool) []hit {
	var l []string
	var origin []int
	for i, x := range lines {
		if kept[i] {
			l, origin = append(l, x), append(origin, i)
		}
	}
	out, _, _ := shapesOf(l, origin)
	return out
}

// gapLine is the number of a line that only keeps two others apart.
const gapLine = -1

// shapesOf does it for lines of which origin has the numbers. Two in a row with the same number
// are parts of one line. open says for each hit that it touches the end: with more text behind
// it could be another one. first is where the first of these begins, or -1.
func shapesOf(lines []string, origin []int) (out []hit, open []bool, first int) {
	first = -1
	if len(lines) == 0 {
		return nil, nil, first
	}
	var b strings.Builder
	var starts, from, index []int
	for i, l := range lines {
		if i > 0 && (origin[i] != origin[i-1] || origin[i] == gapLine) {
			b.WriteByte('\n')
			if origin[i] != origin[i-1]+1 && origin[i] != gapLine && origin[i-1] != gapLine {
				starts, from, index = append(starts, b.Len()), append(from, gapLine), append(index, i)
				b.WriteString(";\n") // nothing may match across the gap
			}
		}
		starts, from, index = append(starts, b.Len()), append(from, origin[i]), append(index, i)
		b.WriteString(l)
	}
	b.WriteByte('\n')
	s := b.String()
	at := func(pos int) int {
		n, ok := slices.BinarySearch(starts, pos)
		if !ok {
			n--
		}
		return n
	}
	keep := func(start, end int, kind string) {
		for start < end && strings.IndexByte(" \t\r\n", s[start]) >= 0 {
			start++ // a pattern may begin with the line break before it
		}
		a, z := at(start), at(max(start, end-1))
		if from[a] < 0 {
			return
		}
		h := hit{from[a], from[a], kind}
		for i := a; i <= z && from[i] >= 0; i++ {
			h.to = from[i]
		}
		out, open = append(out, h), append(open, end >= len(s)-1)
		if end >= len(s)-1 && (first < 0 || index[a] < first) {
			first = index[a]
		}
	}
	for _, m := range redact.Find(s) {
		if real(m, s) {
			keep(m.Start, m.End, m.Kind)
		}
	}
	if mayBot(s) {
		for _, m := range botToken.FindAllStringSubmatchIndex(s, -1) {
			if v := s[m[2]:m[3]]; !filler.MatchString(v) && mixed(v) {
				keep(m[2], m[3], kindBot)
			}
		}
	}
	// The patterns are slow, so each is tried only if the text has what it cannot do without.
	low := strings.ToLower(s)
	tags := strings.Contains(s, "</")
	for _, p := range []struct {
		re  *regexp.Regexp
		can bool
	}{{element, tags}, {attribute, strings.Contains(low, "value") || strings.Contains(low, "content")}, {named, tags}} {
		if !p.can {
			continue
		}
		re := p.re
		for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
			n, v := plain(s[m[2]:m[3]]), html.UnescapeString(strings.TrimSpace(s[m[4]:m[5]]))
			if w := secretWord.FindStringSubmatch(n); w != nil && (strong(clean(v)) || passOnly.MatchString(w[1]) && lonely(v)) {
				keep(m[0], m[5], kindPassword)
			}
		}
	}
	if strings.Contains(s, "IDENTIFIED") {
		for _, m := range identified.FindAllStringSubmatchIndex(s, -1) {
			if strong(clean(s[m[2]:m[3]])) {
				keep(m[2], m[3], kindPassword)
			}
		}
	}
	for _, c := range commands {
		if !slices.ContainsFunc(c.need, func(n string) bool { return strings.Contains(low, n) }) {
			continue
		}
		for _, m := range c.re.FindAllStringSubmatchIndex(s, -1) {
			if v := clean(s[m[2]:m[3]]); lonely(v) || strong(v) {
				keep(m[2], m[3], kindPassword)
			}
		}
	}
	return out, open, first
}

// mayBot says whether six digits and a colon are anywhere in a text, as in every botToken.
func mayBot(s string) bool {
	for at := 0; ; at++ {
		n := strings.IndexByte(s[at:], ':')
		if n < 0 {
			return false
		}
		at += n
		digits := 0
		for digits < 6 && at-digits > 0 && s[at-digits-1] >= '0' && s[at-digits-1] <= '9' {
			digits++
		}
		if digits == 6 {
			return true
		}
	}
}

var (
	botToken = regexp.MustCompile(`(?:^|[^A-Za-z0-9])(?:bot)?(\d{6,12}:[A-Za-z0-9_-]{35})(?:$|[^A-Za-z0-9_-])`)
	keyBody  = regexp.MustCompile(`-----(?:\\n|\\r|[\s>|"'+,]|[A-Za-z-]+: [^\n]*\n)*[A-Za-z0-9+/=]{40,}`)

	// <password>..</password>, <add key="password" value="..">, <string name="password">..<
	element   = regexp.MustCompile(`<(?:[\w-]+:)?([\w.-]{1,80})(?:\s[^<>]{0,500})?>([^<]{1,500})</`)
	attribute = regexp.MustCompile(`(?i)\b(?:key|name|id)\s*=\s*["']([^"'\n]{1,80})["']\s+(?:value|content)\s*=\s*["']([^"'\n]{1,500})["']`)
	named     = regexp.MustCompile(`(?i)<[\w.:-]+\s[^<>]{0,300}?\b(?:key|name)\s*=\s*["']([^"'\n]{1,80})["'][^<>]{0,300}>([^<]{1,500})</`)

	// identified is SQL whose beginning is on another line. In lower case it may be a sentence.
	identified = regexp.MustCompile(`\bIDENTIFIED\s+(?:WITH\s+\S+\s+)?BY\s+(?:PASSWORD\s+)?["']([^\n"']+)["']`)

	// commands take a password as an argument.
	commands = []struct {
		need []string
		re   *regexp.Regexp
	}{
		{[]string{"identified"}, regexp.MustCompile(`(?i)\b(?:create|alter)\s+(?:user|role)\b[^\n;]{0,400}?\bidentified\s+(?:with\s+\S+\s+)?by\s+(?:password\s+)?["']?([^\s"';]+)`)},
		{[]string{"curl", "wget"}, regexp.MustCompile(`\b(?:curl|wget)\b[^\n;|]{0,400}?\s(?:-u|--user)[ =]*["']?[^\s:"'<$]+:([^\s"']+)`)},
		{[]string{"sshpass"}, regexp.MustCompile(`\bsshpass\s+-p[ =]*["']?([^\s"']+)`)},
		{[]string{"mysql", "mariadb"}, regexp.MustCompile(`\b(?:mysql\w*|mariadb[\w-]*)\b[^\n;|]{0,400}?\s-p["']?([^\s"']{4,})`)},
		{[]string{"redis-cli"}, regexp.MustCompile(`\bredis-cli\b[^\n;|]{0,400}?\s-a\s+["']?([^\s"']+)`)},
	}

	// filler is what documents write in place of a secret.
	filler = regexp.MustCompile(`(?i)^$|^[<\[{(]|^\$|^%[a-z_]*%?$|\$\{|\{\{|^@[a-z-]+$|x{4,}|\*{3,}|\.{3}|…|•{2,}|_{3,}|-{4,}|example|placeholder|redacted|dummy|` +
		`^change[-_ ]?(?:me|it|this)|^your?[-_.]|^your[a-z]*$|^my[-_]?(?:super[-_]?)?(?:pass|secret|token|key)[a-z-]*$|^(?:insert|enter|put|replace)[-_]|[-_]here$|^x+$|^\?+$|^\.+$`)
	// words are values that describe a secret instead of being one.
	words = regexp.MustCompile(`(?i)^(?:str|uuid(?:v\d)?|object|any|null|nil|none|undefined|true|false|yes|no|n/?a|tbd|todo|bool(?:ean)?|date|datetime|timestamp|json|` +
		`required|optional|mandatory|hidden|masked|encrypted|hashed|hash|plain(?:text)?|random|generated|unset|empty|blank|default|same|see|unknown|missing|invalid|expired|disabled|enabled|` +
		`password|passwd|pass|pwd|secret|token|tokens|key|apikey|credentials?|user|username|admin/password|user/pass(?:word)?|role|note|notes|description|type|value|` +
		`base(?:32|64)url|hex|bearer|basic|digest|ldap|sso|saml|oidc|jwt|jwe|jws|totp|hotp|otp|mfa|hmac|bcrypt|scrypt|` +
		`co|khong|bat|tat|bat-?buoc|tuy-?chon|xem|chua|dang|da|neu|la|do|se|duoc|phai|can|trong|theo|rong|an|moi|cu|dung|lien|hoi|doi|gui)$`)
	// kinds are types of data, also with a length: char64, varchar(255), bigint.
	kinds = regexp.MustCompile(`(?i)^(?:n?var|big|small|tiny|medium|long|u)?(?:char|character|int|integer|text|binary|string|bytes?|float|number|numeric|decimal|raw|blob|clob)\d*(?:\(.*)?$`)
	// norms are names of standards and algorithms, also with words after them:
	// SHA256-hashed, OAuth2-based, RFC6749, AES-256-GCM.
	norms = regexp.MustCompile(`(?i)^(?:sha|md|aes|rsa|dsa|ecdsa|ed|curve|secp|oauth|openid|rfc|iso|base|argon|pbkdf|hmac[-_]?sha|utf|tls|ssl|x\.?|http|[rhep]s|pkcs|fips|crc|ntlm|wpa|des|chacha|poly|bcrypt|hs|v|ver|version|otp|2fa|3des|jwt|p)[-_]?\d+[a-z]{0,2}(?:[-_/:.+](?:\d+|[a-z]+\d{0,4}))*$`)
	// amounts are lengths and times: 12-character, 32-byte, 3600s.
	amounts = regexp.MustCompile(`(?i)^\d+(?:[.,]\d+)?[-_+ ]?(?:ms|s|secs?|seconds?|m|h|d|w|y|min|mins|minutes?|hours?|days?|weeks?|months?|years?|phut|gio|ngay|thang|nam|lan|ky(?:-?tu)?|chu(?:-?so)?|so|chars?|characters?|letters?|digits?|bytes?|bits?|b|kb|mb|gb|words?|times?|x)(?:[-_/][a-z]+)*$`)
	// headers are names of HTTP headers: X-Api-Key-V2.
	headers = regexp.MustCompile(`^X(?:-[A-Z][A-Za-z]*\d{0,2}|-V\d+)+$`)
	// packages are versions of programs, node@20.1.0, and resources names such as k8s/my-app.
	packages  = regexp.MustCompile(`^@?[a-z][\w./-]*@[v^~]?\d+(?:\.\d+)+[\w.-]*$`)
	resources = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*(?:/[a-z][a-z0-9]*(?:-[a-z0-9]+)*)+$`)
	email     = regexp.MustCompile(`^[\w.+-]+@[\w-]+(?:\.[\w-]+)*\.[A-Za-z]{2,}$`)
	code      = regexp.MustCompile(`^[A-Za-z_][\w-]*(?:(?:\.|::|->)[A-Za-z_][\w-]*)+$|^[A-Za-z_][\w.]*\(|^[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+$|=>|^\+\d*$|^![a-z_.]+$|&&|\|\|`)
	place     = regexp.MustCompile(`(?i)^(?:https?://|\.{0,2}/|~/|file:)|\.(?:md|txt|json|ya?ml|pdf|docx?|xlsx?|env|pem|html?)$`)
	reference = regexp.MustCompile(`(?i)(?:name|names|url|uri|endpoint|path|dir|file|files|type|types|id|ids|header|field|length|size|limit|count|usage|ttl|expiry|expires\w*|lifetime|policy|provider|store|manager|` +
		`service|ref|reset|rotation|prefix|suffix|format|hash|stdin|tokens|version|status|required|enabled|min|max|\b(?:screen|page|form|algorithm|hashing|rules?|method|table|column|man hinh|thuat toan|chinh sach|buoc))\s*["']?\s*[:=]?\s*["']?$`)
	fixedKind = map[string]bool{"aws-key": true, "github-token": true, "slack-token": true, "google-key": true, "npm-token": true, "jwt": true}
)

const (
	quotes  = "`\"'*"
	special = "@#$%^&*!"
)

func clean(v string) string {
	v = strings.TrimSpace(v)
	v = strings.Trim(v, quotes)
	v = strings.TrimRight(v, ".,;)")
	return strings.Trim(v, quotes)
}

func has(s string, f func(rune) bool) bool { return strings.IndexFunc(s, f) >= 0 }

// mixed says that a text is more than words: it has digits, or upper case after lower.
func mixed(v string) bool {
	if has(v, unicode.IsDigit) && has(v, unicode.IsLetter) {
		return true
	}
	low := false
	for _, r := range v {
		if low && unicode.IsUpper(r) {
			return true
		}
		low = unicode.IsLower(r)
	}
	return false
}

// about says that a value only describes a secret or stands in its place.
func about(v string) bool {
	p := plain(v)
	if len(p) > 200 {
		return filler.MatchString(p) || place.MatchString(p)
	}
	for _, re := range []*regexp.Regexp{filler, words, kinds, norms, amounts, headers, packages, resources, email, code, place} {
		if re.MatchString(p) {
			return true
		}
	}
	if !has(v, unicode.IsDigit) && !strings.ContainsAny(v, special) {
		// Such as "db-password" or "the_secret". With a digit it may be a real one.
		low := strings.ToLower(p)
		return strings.Contains(low, "password") || strings.Contains(low, "secret") || strings.Contains(low, "token") || strings.Contains(low, "matkhau")
	}
	return false
}

const brackets = "<>(){}"

// strong says that a value looks like a password or a key and not like a word.
func strong(v string) bool {
	if len(v) < 6 || strings.ContainsAny(v, brackets+" \t\n") || about(v) {
		return false
	}
	letter, digit, sign := has(v, unicode.IsLetter), has(v, unicode.IsDigit), strings.ContainsAny(v, special)
	return letter && digit || sign && (letter || digit) && !strings.HasSuffix(v, "%")
}

// vivid is a password that is seen as one in the middle of a sentence.
func vivid(v string) bool {
	return strong(v) && has(v, unicode.IsLetter) && has(v, unicode.IsDigit) && strings.ContainsAny(v, "@#$%^*!") && !strings.ContainsAny(v[:1], "#@")
}

// random is a long value without words: hexadecimal, base64 and the like.
func random(v string) bool {
	if len(v) < 16 || !strings.ContainsFunc(v, unicode.IsDigit) || about(v) {
		return false
	}
	digits, letters, turns, last := 0, 0, 0, 0
	for i := range len(v) {
		c, kind := lower(v[i]), 0
		switch {
		case '0' <= c && c <= '9':
			digits, kind = digits+1, 1
		case 'a' <= c && c <= 'z':
			letters, kind = letters+1, 2
		case strings.IndexByte("+/=_-.", c) < 0:
			return false
		}
		if kind != 0 && last != 0 && kind != last {
			turns++
		}
		if kind != 0 {
			last = kind
		}
	}
	return digits >= 3 && letters >= 3 && turns >= 5
}

// lonely is the one word after "password:", which is one whatever it looks like.
func lonely(v string) bool {
	v = clean(v)
	return len(v) >= 3 && !strings.ContainsAny(v, brackets+"[]| \t\n") && !about(v)
}

// real decides whether a match of a redaction pattern is a secret. Redaction may take
// too much away; here a wrong match would keep a whole document out.
func real(m redact.Match, s string) bool {
	v := clean(m.Value)
	cut := strings.HasPrefix(s[m.End:], "...") || strings.HasPrefix(s[m.End:], "…")
	switch {
	case m.Kind == "private-key":
		return keyBody.MatchString(m.Value) && !strings.Contains(m.Value, "...")
	case fixedKind[m.Kind]:
		return !filler.MatchString(v) && !cut
	case m.Kind == "url-credentials":
		v = strings.TrimSuffix(m.Value, "@")
		user, pass, ok := strings.Cut(v, ":")
		if !ok {
			return !about(user) && mixed(user)
		}
		host := s[m.End:]
		local := strings.HasPrefix(host, "localhost") || strings.HasPrefix(host, "127.0.0.1")
		return len(pass) > 2 && !about(pass) && !(pass == user && local)
	case m.Kind == "cookie":
		for _, c := range strings.Split(m.Value, ";") {
			if k, x, ok := strings.Cut(c, "="); ok && len(x) >= 12 && !strings.ContainsAny(strings.TrimSpace(k), " \t") && strong(clean(x)) {
				return true
			}
		}
		return false
	case m.Kind == "secret":
		name := strings.ToLower(strings.TrimSpace(m.Name))
		if reference.MatchString(name) {
			return false
		}
		if !strings.HasPrefix(name, "--") && (strings.Contains(name, "pass") || strings.Contains(name, "pwd")) && len(v) >= 4 && lonely(v) {
			return true
		}
		return strong(v)
	default: // the shapes that ordinary names can have too
		return len(v) >= 12 && !cut && !filler.MatchString(v) && !words.MatchString(v) && !norms.MatchString(v) && mixed(v)
	}
}

const (
	passWords  = `mat[ _-]?khau|passwords?|passwd|passphrase|passcode|pwd|mk`
	otherWords = `pass|pw|ma pin|pin|api[ _-]?key|client[ _-]?secret|secret(?:[ _-]?key)?|access[ _-]?(?:key|token)|(?:bot[ _-]?)?token|khoa bi mat|ma bi mat`
	anyWord    = `(?i:` + passWords + `|` + otherWords + `)`
	deco       = `[*_\x60"' ]*`
)

var (
	passOnly = regexp.MustCompile(`(?i)^(?:` + passWords + `|pass|pw)$`)
	surePass = regexp.MustCompile(`(?i)^(?:` + passWords + `)$`)
	// secretWord is a name that ends with a word for a secret: DB_PASS, mat_khau, dbPass.
	secretWord = regexp.MustCompile(`^(?:.*[^\pL\pN]|.*[a-z])??(` + anyWord + `)$`)
	// word finds such a word in a line. signs is what may follow it, up to the sign before the value.
	word  = regexp.MustCompile(`(?:^|[^\pL\pN])(` + anyWord + `)|[a-z](Pass|Password|Pwd|Pw|Token|Secret|ApiKey)`)
	signs = regexp.MustCompile(`(?i)^["'*_\x60]*((?: +[\pL\pN@._-]+){0,10}?)(?: *\([^()]{0,40}\))?` + deco + `(:|=|->|=>|→|\bla\b|\bis\b)(?: *(?:[:=]))?`)
	// dash is the other sign: "Mật khẩu - ...". It also joins sentences.
	dash = regexp.MustCompile(`^["'*_\x60]*(?: +[\pL\pN._]+){0,5}?(?: *\([^()]{0,40}\))?` + deco + ` [-–—] +(\S+)`)
	// header is a cell of a table, or a line, that only names a secret.
	header    = regexp.MustCompile(`(?i)^` + deco + `(?:[\pL\pN]+[ /_-]+){0,3}(?:` + passWords + `|` + otherWords + `)(?: +[\pL\pN]+){0,3}` + deco + `(?:\([^()]*\))?` + deco + `:?` + deco + `$`)
	person    = regexp.MustCompile(`(?i)\b(?:user|username|account|login|email|host|server|ip|url|tai khoan|ten|nguoi dung|may|he thong|dang nhap|tk|stt|ung dung|moi truong)\b`)
	rule      = regexp.MustCompile(`^[\s|:+-]+$`)
	pair      = regexp.MustCompile(`(?i)(?:tai khoan|account|user(?:name)?|login|tk|dang nhap)[^:=|]{0,30}[:=][ *_\x60"']*([^\s/]+) */ *(\S+)`)
	title     = regexp.MustCompile(`^#{1,6} +`)
	marks     = regexp.MustCompile(`^(?:[-*+] +|\d+[.)] +)`)
	env       = regexp.MustCompile(`(?i)^["']?(?:name|key)["']?\s*[:=]\s*["']?([\w.-]+)["']?,?$`)
	yamlBlock = regexp.MustCompile(`:\s*[|>][+-]?$`) // the value is on the next line
	envVal    = regexp.MustCompile(`(?i)^["']?value["']?\s*[:=]\s*`)

	tagCell = regexp.MustCompile(`(?i)</t[dh]>`)
	tagName = regexp.MustCompile(`(?i)</(?:dt|label)>`)
	tag     = regexp.MustCompile(`(?i)</?(?:b|i|u|em|strong|p|br|span|div|code|pre|kbd|td|th|tr|table|tbody|thead|li|ul|ol|dl|dt|dd|label|a|font|h[1-6]|small|mark|html|body)(?:\s[^<>]*)?/?>`)
)

func untag(l string) string {
	if strings.IndexByte(l, '<') < 0 {
		return l
	}
	l = tagName.ReplaceAllString(tagCell.ReplaceAllString(l, " | "), ": ")
	return html.UnescapeString(tag.ReplaceAllString(l, " "))
}

// valued looks for a secret in what stands after a label. How much it takes for one depends
// on how clearly the label announces it.
func valued(value string, how int) bool {
	if len(value) > longValue {
		return valuedLong(value, how)
	}
	value = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(value), "*_ "))
	if value == "" {
		return false
	}
	if q := value[0]; q == '"' || q == '\'' || q == '`' {
		if in, _, ok := strings.Cut(value[1:], string(q)); ok && !strings.ContainsAny(in, " \t") {
			value = in + " " + value[len(in)+2:]
		}
	}
	list := strings.Fields(value[:min(len(value), 4096)])
	if len(list) == 0 {
		return false
	}
	v := clean(list[0])
	if a, b, ok := strings.Cut(v, "/"); ok && a != "" && strong(b) { // admin/password
		v = b
	} else if len(list) > 2 && list[1] == "/" {
		v = clean(list[2])
	}
	switch how {
	case only:
		if len(strings.Fields(strings.Trim(value, " ,;}]"))) == 1 && lonely(v) {
			return true
		}
		fallthrough
	case told:
		if strong(v) {
			return true
		}
	case vague, said:
		if how == said && strong(v) && wordDigit.MatchString(v) {
			return true
		}
		if vivid(v) || random(v) || len(v) >= 8 && wordNumber.MatchString(v) && !about(v) {
			return true
		}
	}
	for _, x := range list[1:min(len(list), 10)] {
		if x = clean(x); len(x) >= 8 && vivid(x) || len(x) >= 20 && random(x) {
			return true
		}
	}
	return false
}

// longValue is far more than what valued looks at, but for the question whether the value is
// one word up to the end of the line.
const longValue = 16 << 10

func valuedLong(value string, how int) bool {
	rest := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(value), "*_ "))
	if how == only {
		word := strings.IndexFunc(rest, unicode.IsSpace)
		// Another word follows, so it is not the one word after "password:".
		if word >= 0 && strings.ContainsFunc(rest[word:], func(r rune) bool { return !unicode.IsSpace(r) && !strings.ContainsRune(",;}]", r) }) {
			how = told
		} else if word < 0 && lonely(rest) {
			return true
		}
	}
	return valued(strings.ToValidUTF8(rest[:min(len(rest), longValue-8)], ""), how)
}

// How clearly a label announces a value.
const (
	vague = iota // "the token is ..."
	said         // "the password is ..."
	told         // "password of the server: ..."
	only         // "password: ..."
)

// wordDigit is a word with a digit in it, such as Hunter2zz. Names of methods and versions
// are taken out before.
var wordDigit = regexp.MustCompile(`^[A-Za-z\d]*[A-Za-z]\d[A-Za-z\d]*$`)

var wordNumber = regexp.MustCompile(`^[A-Za-z]{3,}\d{2,}[A-Za-z0-9]*$`)

// table follows the rows of a table.
type table struct {
	open bool
	cols []int        // columns whose header names a secret
	sure map[int]bool // those of them that hold passwords and nothing else
}

var (
	number = regexp.MustCompile(`^\d{4,}$`)
	// surely is a cell that names passwords, and counted one that names numbers about them.
	surely  = regexp.MustCompile(`(?i)\b(?:` + passWords + `|pin)\b`)
	counted = regexp.MustCompile(`(?i)\b(?:resets?|chang\w*|forg\w*|fail\w*|wrong|weak|expir\w*|attempts?|users?|lan|so|luot|doi|quen|sai|het|do dai|length|min|max|count|total|tong|ngay|days?|years?|nam)\b`)
)

func surePasswords(head string) bool { return surely.MatchString(head) && !counted.MatchString(head) }

func digits(cell string) bool { return number.MatchString(clean(cell)) }

// cellsLook is what a row says without the rows above it.
type cellsLook struct {
	heads []int // cells that name a secret
	who   bool  // one names a person or a machine
	hit   int   // a secret next to its name, or -1
}

func lookAt(cells []string) cellsLook {
	x := cellsLook{hit: -1}
	for n, c := range cells {
		if !mayName(c) {
			continue
		}
		c = strings.TrimSpace(c)
		if len(c) > 200 || !header.MatchString(c) || reference.MatchString(c) {
			continue
		}
		x.heads = append(x.heads, n)
		for k := n + 1; k < len(cells); k++ {
			if v := strings.TrimSpace(cells[k]); v != "" {
				if valued(v, told) || digits(v) && len(cells) <= 3 && strings.TrimSpace(strings.Join(cells[k+1:], "")) == "" && surePasswords(c) {
					x.hit = k
					return x
				}
				break
			}
		}
	}
	for n := 0; len(x.heads) > 0 && n < len(cells) && !x.who; n++ {
		c := strings.TrimSpace(cells[n])
		x.who = len(c) < 40 && person.MatchString(c) && !slices.Contains(x.heads, n)
	}
	return x
}

// row returns the first cell that holds a secret, or -1.
func (t *table) row(cells []string, x cellsLook) int {
	first, heads, who := !t.open, x.heads, x.who
	t.open = true
	if x.hit >= 0 {
		return x.hit
	}
	for _, k := range t.cols {
		if k < len(cells) && !slices.Contains(heads, k) && (valued(cells[k], told) || t.sure[k] && digits(cells[k])) {
			return k
		}
	}
	// Rows above the header, such as a title, must not hide it.
	if len(heads) > 0 && (first || who && len(t.cols) == 0) {
		t.cols, t.sure = heads, map[int]bool{}
		for _, k := range heads {
			t.sure[k] = surePasswords(strings.TrimSpace(cells[k]))
		}
	}
	return -1
}

var (
	cellTag = regexp.MustCompile(`(?i)<t[dh]\b[^>]*>`)
	anyTag  = regexp.MustCompile(`<[^<>]*>`)
)

// htmlTables reads tables whose cells are on lines of their own.
func htmlTables(s string) []hit {
	if !strings.Contains(s, "<t") && !strings.Contains(s, "<T") {
		return nil
	}
	var h htmlRows
	h.feed(s, true)
	return h.out
}

// htmlRows takes a text in parts of any size and keeps only the row that is open.
type htmlRows struct {
	t    table
	open bool   // buf begins with a row
	buf  string // from there, or the last bytes if none is open
	line int    // of its beginning
	seen int    // bytes of buf without the begin of another row
	lost bool   // a row was too large to be searched
	out  []hit
}

// maxRow is how much of one row is looked at.
const maxRow = 4 << 20

func (h *htmlRows) feed(s string, last bool) {
	if !h.open && !last && strings.IndexByte(s, '<') < 0 {
		h.drop(len(h.buf))
		h.line += strings.Count(s, "\n")
		return
	}
	h.buf += s
	for {
		at := rowTag(h.buf, h.seen, last)
		if at < 0 {
			break
		}
		if h.open {
			h.row(h.buf[:at])
		}
		h.drop(at)
		if h.open = h.buf[1] != '/'; !h.open {
			h.t = table{}
		}
		h.seen = 1
	}
	switch {
	case last && h.open:
		h.row(h.buf)
	case !h.open:
		h.drop(max(0, len(h.buf)-8)) // perhaps the begin of a tag
		h.seen = 0
	case len(h.buf) > maxRow: // what follows in the same row is left out
		if n := h.row(h.buf[:maxRow]); len(h.t.cols) > 0 && n <= slices.Max(h.t.cols) {
			h.lost = true
		}
		h.drop(len(h.buf) - 8)
		h.open, h.seen = false, 0
	default:
		h.seen = max(1, len(h.buf)-8)
	}
}

func (h *htmlRows) drop(n int) {
	h.line += strings.Count(h.buf[:n], "\n")
	h.buf = h.buf[n:]
}

// rowTag finds "<tr" as a whole word and "</table". Without last it leaves out what may go on
// after the end of s.
func rowTag(s string, from int, last bool) int {
	for i := from; ; i++ {
		n := strings.IndexByte(s[min(i, len(s)):], '<')
		if n < 0 {
			return -1
		}
		i += n
		switch tag := s[i:]; {
		case len(tag) < 8 && !last:
			return -1
		case len(tag) >= 7 && strings.EqualFold(tag[:7], "</table"):
			return i
		case len(tag) >= 3 && strings.EqualFold(tag[:3], "<tr") && (len(tag) == 3 || !wordByte(tag[3])):
			return i
		}
	}
}

func wordByte(c byte) bool {
	c = lower(c)
	return 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '_'
}

// row looks at one row and returns the number of its cells.
func (h *htmlRows) row(seg string) int {
	at := cellTag.FindAllStringIndex(seg, -1)
	cells := make([]string, len(at))
	for k, c := range at {
		stop := len(seg)
		if k+1 < len(at) {
			stop = at[k+1][0]
		}
		cells[k] = strings.Join(strings.Fields(plain(html.UnescapeString(anyTag.ReplaceAllString(seg[c[1]:stop], " ")))), " ")
	}
	if k := h.t.row(cells, lookAt(cells)); k >= 0 {
		stop := len(seg)
		if k+1 < len(at) {
			stop = at[k+1][0]
		}
		line := h.line + strings.Count(seg[:at[k][1]], "\n")
		h.out = append(h.out, hit{line, line + strings.Count(strings.TrimRight(seg[at[k][1]:stop], " \t\r\n"), "\n"), kindPassword})
	}
	return len(at)
}

// labels finds what a person writes: "Mật khẩu: ...", also in tables and with the value
// on the next line. It looks at every label of a line.
func labels(name string, lines []string, warm []bool) (out []hit) {
	x := newLabeler(name, lines[0])
	for i, raw := range lines {
		if kind := x.next(raw, warm[i], nil); kind != "" {
			out = append(out, hit{i, i, kind})
		}
	}
	return out
}

// labeler follows a text line by line.
type labeler struct {
	sep     string // between the cells of a file that is one table
	t       table
	waiting int  // lines that may still bring the value of a label
	section bool // the label is a heading
	lost    bool // a table went on in a line that was too long to be searched whole
}

func newLabeler(name, first string) *labeler {
	x := &labeler{sep: map[string]string{".csv": ",", ".tsv": "\t"}[ext(name)]}
	if x.sep == "," && strings.Count(first, ";") > strings.Count(first, ",") {
		x.sep = ";"
	}
	return x
}

// lineLook is what a line says without the lines above it.
type lineLook struct {
	l       string // the line as plain text; empty if there is nothing to look at
	cells   []string
	rule    bool // the line under the header of a table
	row     cellsLook
	kind    string // of a secret in it
	waiting int    // it is a label whose value may follow
	section bool
	part    bool // of a line that is too long
}

func (x *labeler) look(raw string) *lineLook {
	raw = strings.TrimRight(raw, "\r ")
	full := strings.TrimLeft(untag(plain(raw)), " >")
	o := &lineLook{l: strings.TrimSpace(full)}
	if o.l != "" && strings.IndexByte("|>+-", o.l[len(o.l)-1]) >= 0 {
		o.l = yamlBlock.ReplaceAllString(o.l, ":")
	}
	if fence.MatchString(o.l) {
		o.l = ""
	}
	l := o.l
	if l == "" {
		return o
	}
	switch {
	case x.sep != "":
		o.cells = strings.Split(full, x.sep)
	case strings.IndexByte(l, '|') >= 0:
		o.cells = strings.Split(strings.TrimPrefix(l, "|"), "|")
	case strings.IndexByte(l, '\t') >= 0:
		o.cells = strings.Split(full, "\t")
	}
	if o.cells != nil {
		if o.rule = rule.MatchString(l); o.rule {
			return o
		}
		o.row = lookAt(o.cells)
	}
	if strings.ContainsAny(l, ":=") && strings.IndexByte(l, '/') >= 0 {
		if m := pair.FindStringSubmatch(l); m != nil && vivid(clean(m[2])) {
			o.kind = kindPassword
			return o
		}
	}
	if !mayName(l) {
		return o
	}
	if m := env.FindStringSubmatch(marks.ReplaceAllString(l, "")); m != nil && secretWord.MatchString(m[1]) {
		o.waiting = 1
		return o
	}
	bare := title.ReplaceAllString(marks.ReplaceAllString(l, ""), "")
	if o.cells == nil && len(bare) < 100 && header.MatchString(bare) && !reference.MatchString(strings.TrimRight(bare, ": ")) {
		if o.kind, _ = inLine(bare, false); o.kind != "" { // "The password is Hunter2zz"
			return o
		}
		if o.waiting, o.section = 1, title.MatchString(l); o.section {
			o.waiting = 5
		}
		return o
	}
	kind, wait := inLine(l, o.cells != nil)
	if o.kind = kind; kind == "" && wait {
		o.waiting = 1
	}
	return o
}

// next returns the kind of the secret that the line holds, or "". o is the look at the line,
// if somebody had it already.
func (x *labeler) next(raw string, warm bool, o *lineLook) string {
	if !warm && x.waiting == 0 && len(x.t.cols) == 0 {
		raw = strings.TrimRight(raw, "\r ")
		if l := strings.TrimLeft(raw, " \t>"); l != "" {
			x.t.open = x.sep != "" || strings.IndexByte(l, '|') >= 0 || strings.IndexByte(l, '\t') >= 0
		}
		return ""
	}
	if o == nil {
		o = x.look(raw)
	}
	l := o.l
	if l == "" {
		return ""
	}
	if x.waiting > 0 {
		x.waiting--
		v := envVal.ReplaceAllString(marks.ReplaceAllString(l, ""), "")
		few := len(strings.Fields(v)) <= 5
		switch {
		case x.section && title.MatchString(l):
			x.waiting = 0
		case !strings.ContainsAny(clean(v), " \t") && strong(clean(v)), x.section && few && valued("- "+v, vague):
			x.waiting = 0
			return kindPassword
		case !x.section:
			x.waiting = 0
		}
	}
	switch {
	case o.cells == nil:
		x.t = table{}
	case o.rule:
		return ""
	case o.part:
		x.lost = x.lost || len(x.t.cols) > 0
		if o.row.hit >= 0 {
			return kindPassword
		}
	case x.t.row(o.cells, o.row) >= 0:
		return kindPassword
	}
	if o.waiting > 0 {
		x.waiting, x.section = o.waiting, o.section
	}
	return o.kind
}

// mayName says whether a plain text can have one of the words for a secret.
func mayName(s string) bool {
	for i := 0; i+1 < len(s); i++ {
		n := ""
		switch c := lower(s[i]); c {
		case 'k':
			n = "khau"
		case 'b':
			n = "bi mat"
		case 'm':
			n = "mk"
		case 's':
			n = "secret"
		case 't':
			n = "token"
		case 'a':
			if n = "access"; lower(s[i+1]) == 'p' {
				n = "api"
			}
		case 'p':
			switch lower(s[i+1]) {
			case 'a':
				n = "pass"
			case 'w':
				n = "pw"
			case 'i':
				n = "pin"
			}
		}
		if n != "" && len(s)-i >= len(n) && strings.EqualFold(s[i:i+len(n)], n) {
			return true
		}
	}
	return false
}

// inLine looks at every label of one line. wait says that the value may be on the next one.
func inLine(l string, inTable bool) (kind string, wait bool) {
	if !mayName(l) {
		return "", false
	}
	for _, m := range word.FindAllStringSubmatchIndex(l, -1) {
		a, b := m[2], m[3]
		if a < 0 {
			a, b = m[4], m[5]
		}
		tail := l[b:]
		if surely.MatchString(l[a:b]) || passOnly.MatchString(l[a:b]) {
			if d := dash.FindStringSubmatch(tail[:min(len(tail), 300)]); d != nil && vivid(clean(d[1])) {
				return kindPassword, false
			}
		}
		s := signs.FindStringSubmatchIndex(tail[:min(len(tail), 300)])
		if s == nil {
			continue
		}
		label, more, sign, value := l[a:b], strings.TrimSpace(tail[s[2]:s[3]]), strings.ToLower(tail[s[4]:s[5]]), tail[s[1]:]
		if inTable {
			value, _, _ = strings.Cut(value, "|")
		}
		joined := a > 0 && (l[a-1] == '_' || l[a-1] == '-' || m[2] < 0)
		sure := surePass.MatchString(label) || joined && passOnly.MatchString(label)
		kind = kindLabel
		if sure {
			kind = kindPassword
		}
		if strings.TrimSpace(strings.Trim(value, "*_\"'` ")) == "" {
			wait = !inTable && sign != "is" && sign != "la" && b+s[1] <= len(l)
			continue
		}
		how := told
		switch {
		case sure && (sign == "is" || sign == "la") && !reference.MatchString(more):
			how = said
		case sign != ":" && sign != "=" || len(strings.Fields(more)) > 4 || more != "" && reference.MatchString(more):
			how = vague
		case sure && more == "":
			how = only
		}
		if valued(value, how) {
			return kind, false
		}
	}
	return "", wait
}
