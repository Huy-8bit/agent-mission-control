package knowledge

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

func TestSecretName(t *testing.T) {
	t.Parallel()
	for _, n := range []string{".env", ".env.local", "prod.env", "a/.ENV", "githubtoken.txt", "GithubToken.txt", "github-token.txt", "mat-khau.md", "docs/mat-khau-server.txt", "mat_khau.md",
		"Mật khẩu.docx", norm.NFD.String("Mật khẩu.docx"), "danh sách mật khẩu/a.md", "MẬT_KHẨU.md", "matkhau.txt", "My Credentials.pdf", "aws-credential.json", "docs/migration-t24/00-thong-tin-dang-nhap.md",
		"Thông tin đăng nhập.md", norm.NFD.String("Thông tin đăng nhập.md"), "a.pem", "server.KEY", "x.p12", "x.pfx", "x.jks", "x.keystore", "id_rsa", "id_rsa.pub", "id_ed25519", ".netrc", ".npmrc", ".pgpass",
		"kubeconfig", "kube-config.yaml", "secrets.yaml", "secrets/a.md", "secret.json", "telegram.json", "telegram-bot.yaml", "telegram_config.md",
		"token.txt", "a/Tokens.txt", "access-token.txt", "api-key.txt", "API_KEY.txt", "refresh token.json", "prod-api-key.txt"} {
		if _, bad := SecretName(n); !bad {
			t.Errorf("%s was not found", n)
		}
	}
	for _, n := range []string{"README.md", "docs/architecture.md", "docs/environment.md", "format-khau-phan.md", "telegram.md", "docs/telegram-setup.md", "keyboard.md", "docs/tokens.md", "secretary.md", "keys.md",
		"docs/password-policy.md", "token.md", "keyboard.txt", "thong-tin-chung.md", "monkey.md"} {
		if d, bad := SecretName(n); bad {
			t.Errorf("%s was taken for a secret: %s", n, d)
		}
	}
}

// The values are made up. They are put together here so that no scanner takes this file
// for a leak.
var (
	fakeBot = "123456789:" + "AAHk3jD9fLq2mZx7vB1nC5tR8wY4pE6sU0a"
	fakeGH  = "ghp" + "_" + "a1B2c3D4e5F6g7H8i9J0k1L2m3N4o5P6q7R8"
	fakePEM = "-----BEGIN RSA PRIVATE KEY-----\n" + strings.Repeat("MIIEowIBAAKCAQEA1x", 4) + "\n-----END RSA PRIVATE KEY-----"
)

func TestSecretContent(t *testing.T) {
	t.Parallel()
	for text, line := range map[string]string{
		"# A\n\nMật khẩu: Hoa@2024":                           "line 3",
		norm.NFD.String("Mật khẩu: xyz"):                      "line 1",
		"- **Mật khẩu:** `Abc12345`":                          "line 1",
		"mat khau: abcxyz":                                    "line 1",
		"Mật khẩu đăng nhập VPN: Hoa@2024 (đổi sau)":          "line 1",
		"mật khẩu là Hoa@2024 nhé":                            "line 1",
		"Tài khoản/Mật khẩu: admin/Hoa@2024":                  "line 1",
		"user\nPassword: hunter22":                            "line 2",
		"Password: 12345678":                                  "line 1",
		"Mật khẩu:\n\n```\nHoa@2024\n```":                     "line 4",
		"| Máy | Mật khẩu |\n|---|---|\n| app01 | Hoa@2024 |": "line 3",
		"| Mật khẩu | Hoa@2024 |":                             "line 1",
		"API key: 9f8e7d6c5b4a39281706":                       "line 1",
		"x\ny " + fakeBot:                                     "line 2",
		"https://api.telegram.org/bot" + fakeBot + "/getMe":   "line 1",
		"token " + fakeGH:                                     "line 1",
		"a\n\n" + fakePEM:                                     "line 3",
		"DB_PASSWORD=s3cr3tValue9":                            "line 1",
		"PASSWORD=" + "Password123!":                          "line 1",
		`{"password": "Tr0ub4dor"}`:                           "line 1",
		"psql postgres://app:Tr0ub4dor@db.example.net/x":      "line 1",
		"Authorization: Bearer 9f8e7d6c5b4a392817060504":      "line 1",
		"key " + "AKIA" + "Z7Q2M4N6P8R1T3V5":                  "line 1",
		"redis://:p4ssw0rdLong@cache/0":                       "line 1",
		"\r\n\r\nclient_secret: 9f8e7d6c5b4a39281706\r\n":     "line 3",
	} {
		d, bad := SecretContent("a.md", []byte(text))
		if !bad || !strings.HasSuffix(d, line) {
			t.Errorf("%q: %v %q, want %s", text, bad, d, line)
		}
		for _, v := range []string{"Hoa", "2024", "hunter", "AAHk", "ghp", "MII", "s3cr", "Tr0u", "9f8e"} {
			if strings.Contains(d, v) {
				t.Errorf("the detail shows the secret: %q", d)
			}
		}
	}
	if _, bad := SecretContent("a.csv", []byte("host,password\napp01,Hoa@2024\n")); !bad {
		t.Error("a table of passwords was not found")
	}
	u := utf16.Encode([]rune("Mật khẩu: Hoa@2024"))
	b := []byte{0xFF, 0xFE}
	for _, x := range u {
		b = binary.LittleEndian.AppendUint16(b, x)
	}
	if _, bad := SecretContent("a.txt", b); !bad {
		t.Error("UTF-16 hides a password")
	}
}

func TestNoSecretContent(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"Mật khẩu: <password>", "password: ${DB_PASSWORD}", "PASSWORD=$DB_PASSWORD", "Password: xxx", "Password: ***", "Mật khẩu: ********", "password=changeme", "API_KEY=your-api-key", "token: your_token_here",
		"Mật khẩu phải dài ít nhất 8 ký tự và có số.", "Mật khẩu: phải có ít nhất 8 ký tự", "Mật khẩu: tối thiểu 12 ký tự, đổi mỗi 90 ngày", "Mật khẩu tối thiểu: 8 ký tự", "Mật khẩu được mã hóa bằng bcrypt.",
		"Password: required", "Mật khẩu: bắt buộc", "Mật khẩu: không", "Password: bcrypt", "Password: SHA-256", "Token: JWT", "Token: OAuth2", "Token: 3600s", "password: string", "password: string;", "accessToken: string | null",
		"| Trường | Kiểu |\n|---|---|\n| Mật khẩu | string |\n| Password | varchar(255) |", "| Tên | Mật khẩu | Vai trò |\n|---|---|---|\n| admin | (xem két) | quản trị |",
		"| Mật khẩu | Quyền |\n|---|---|", "Forgot password? Reset the password under Settings.", "The token is rotated every 30 days.", "Mật khẩu là bí mật, không chia sẻ.",
		"password = user.password", "token = getToken()", "const token = req.headers.authorization", "max_tokens=4096", "token_url=https://auth.internal/oauth2/token2", "secretName: my-app-tls-2024x",
		"postgres://user:password@localhost:5432/db", "postgres://postgres:postgres@localhost:5432/db", "https://<user>:<token>@host/", "Authorization: Bearer <token>", "Authorization: Bearer eyJhbGciOi...",
		"Authorization: required for all calls", "-----BEGIN PRIVATE KEY-----\n...\n-----END PRIVATE KEY-----", "The file begins with `-----BEGIN PRIVATE KEY-----`.", "AKIAIOSFODNN7EXAMPLE", "sk-learn-pipeline-for-classification",
		"amc_collector_state_directory_name", "Cookie: được dùng để giữ phiên đăng nhập", "Test pass: 12/15", "Time 12:30, id 123456789:short", "password: DB_PASSWORD", "mật khẩu: xem [két](vault.md)",
		"--password-stdin docker", "amc login --token <token>", "Mật khẩu:\n\n- dài 12 ký tự\n- có số", "Password: see docs/vault2.md", "passwordHash: 9f8e7d6c5b4a39281706",
	} {
		if d, bad := SecretContent("a.md", []byte(text)); bad {
			t.Errorf("%q was taken for a secret: %s", text, d)
		}
	}
}

func docx(t *testing.T, text string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, err := z.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(`<w:document xmlns:w="w"><w:body><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`))
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestScanBinary(t *testing.T) {
	t.Parallel()
	if _, bad, un := Scan("a.docx", docx(t, "Mật khẩu: Hoa@2024")); !bad || un {
		t.Error("the text of a Word file was not searched")
	}
	if _, bad, un := Scan("a.docx", docx(t, "Kế hoạch")); bad || un {
		t.Error("a clean Word file")
	}
	for _, n := range []string{"a.pdf", "a.png", "broken.docx"} {
		if _, bad, un := Scan(n, []byte("%PDF-1.7")); bad || !un {
			t.Errorf("%s must be marked as not searched", n)
		}
	}
}

// What was not read as text must never look like a clean file.
func TestScanFailsSafe(t *testing.T) {
	t.Parallel()
	const doc, notes = "word/document.xml", "word/comments.xml"
	hello := wordText("hello")
	for name, b := range map[string][]byte{
		"latin.txt":   []byte("M\xe2t kh\xe2u"),
		"nul.md":      []byte("a\x00b"),
		"odd.txt":     {0xFF, 0xFE, 'a', 0, 'b'},
		"unknown.bin": {0x7F, 'E', 'L', 'F', 0, 0xFF},
		"empty.docx":  nil,
		"other.docx":  officeFile(t, "a.txt", "x"),
		"main.docx":   officeFile(t, doc, "<d><p>"),
		"broken.docx": officeFile(t, doc, hello, notes, "<c><p>"),
		"twice.docx":  officeFile(t, doc, hello, notes, hello, notes, hello),
	} {
		if d, bad, unscanned := Scan(name, b); bad || !unscanned {
			t.Errorf("%s: %v %q, unscanned %v", name, bad, d, unscanned)
		}
	}
	for name, b := range map[string][]byte{"a.md": []byte("Kế hoạch"), "empty.md": nil, "a.docx": officeFile(t, doc, hello, notes, hello)} {
		if d, bad, unscanned := Scan(name, b); bad || unscanned {
			t.Errorf("%s: %v %q, unscanned %v", name, bad, d, unscanned)
		}
	}
	// Nothing is too long to be searched to its end.
	const last = "<p><t>Password: Abc@12345</t></p>"
	long := strings.Repeat("<p><t>0123456789 word word</t></p>", 4<<20/26)
	for name, b := range map[string][]byte{
		"long.docx":     officeFile(t, doc, hello, notes, "<d>"+long+last+"</d>"),
		"longmain.docx": officeFile(t, doc, "<d>"+long+last+"</d>"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, bad := SecretContent(name, b); !bad {
				t.Error("it was not searched to its end")
			}
		})
	}
	// A small file that unpacks to too much is refused, not marked. Package extract tests each
	// of its limits; here is one that is reached soon.
	bomb := "<c><!--" + strings.Repeat(" ", 33<<20) + "--></c>"
	for part, b := range map[string][]byte{doc: officeFile(t, doc, bomb), notes: officeFile(t, doc, hello, notes, bomb)} {
		t.Run("bomb in "+part, func(t *testing.T) {
			t.Parallel()
			if _, bad, _, err := ScanFile(t.Context(), "bomb.docx", bytes.NewReader(b), int64(len(b))); bad || !errors.Is(err, ErrUnfinished) {
				t.Errorf("%d bytes: %v %v", len(b), bad, err)
			}
		})
	}
	// A secret is found next to what cannot be read.
	for name, b := range map[string][]byte{
		"s.txt":   []byte("\xff\nPassword: Abc@12345"),
		"s1.docx": officeFile(t, doc, "<d><p>", notes, wordText("Password: Abc@12345")),
		"s2.docx": officeFile(t, doc, hello, notes, wordText("Password: Abc@12345"), "word/header1.xml", "<h><p>"),
	} {
		if _, bad := SecretContent(name, b); !bad {
			t.Errorf("%s was not found", name)
		}
	}
}

// The table of plain must give the same as the slow way, also next to loose accents.
func TestPlain(t *testing.T) {
	t.Parallel()
	for r := range rune(0x3100) {
		for _, s := range []string{string(r), "a" + string(r) + "\u0323b", "\u0301" + string(r) + "\u00e9"} {
			if got, want := plain(s), plainSlow(s); got != want {
				t.Fatalf("%U: %q, want %q", r, got, want)
			}
		}
	}
}

func officeFile(t testing.TB, parts ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i < len(parts); i += 2 {
		w, err := z.Create(parts[i])
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(parts[i+1]))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func wordText(s string) string {
	return `<w:x xmlns:w="w"><w:p><w:r><w:t>` + s + `</w:t></w:r></w:p></w:x>`
}

// Forms that a person or a program writes, all with a made-up value.
var hiddenForms = [][2]string{
	{"a.md", "DB_PASS=Abc12345"}, {"a.md", "DB_PASS: Abc@12345"}, {"a.yaml", "db_pass: Abc@12345"}, {"a.md", "SMTP_PW=Abc@12345"}, {"a.md", "ACCESS_KEY=Abc12345xyz"},
	{"a.yaml", "spring:\n  datasource:\n    password: Abc@12345"}, {"a.json", `{"pass":"Abc@12345"}`}, {"a.json", `{"mat_khau":"Abc@12345"}`}, {"a.json", `{"password":"Abc@12345"}`},
	{"a.xml", "<server><username>deploy</username><password>Abc@12345</password></server>"}, {"a.html", "<tr><td>Password</td><td>Abc@12345</td></tr>"},
	{"a.html", "<table>\n<tr>\n<td>Password</td>\n<td>Abc@12345</td>\n</tr>\n</table>"}, {"a.html", "<p><b>Mật khẩu:</b> Abc@12345</p>"},
	{"a.md", "Mật khẩu cũ: đã huỷ, mật khẩu mới: Abc@12345"}, {"a.md", "Token: không có; Mật khẩu: Abc@12345"}, {"a.md", "Password: see below. New password: Abc@12345"},
	{"a.md", "Mật khẩu đăng nhập hệ thống core banking T24 là: Abc@12345"}, {"a.md", "Mật khẩu mặc định: dùng Abc@12345"},
	{"a.md", "## Mật khẩu\n\nAbc@12345\n"}, {"a.md", "## Password\n`Abc@12345`\n"}, {"a.md", "Tài khoản: admin / Abc@12345"},
	{"a.md", "User | Password\n---|---\nadmin | Abc@12345"}, {"a.md", "User\tPassword\nadmin\tAbc@12345"}, {"a.md", "Mật khẩu \t| Abc@12345"},
	{"a.md", "sshpass -p Abc@12345 ssh root@h"}, {"a.md", "mysql -uroot -pAbc@12345"}, {"a.md", "curl -u admin:Abc@12345 https://x"},
	{"a.md", "The password is Abc2zz"}, {"a.md", "Mật khẩu máy chủ là Abc5zz."}, {"a.md", "The password of the server is `Abc2zz`"},
	{"a.sql", "CREATE USER x IDENTIFIED BY 'Abc@12345';"}, {"a.sql", "ALTER USER x IDENTIFIED BY Abc12345;"}, {"a.sql", "CREATE USER x\n  IDENTIFIED BY 'Abc@12345'"}, {"a.sql", "create user x identified by 'Abcdef'"},
	{"a.md", "Mật khẩu - Abc@12345"}, {"a.md", "Mật khẩu – Abc@12345"}, {"a.md", "- **Mật khẩu** (UAT) — `Abc@12345`"}, {"a.yaml", "password: >-\n  Abc12345"},
	{"a.md", "Authorization: Basic YWRtaW46QWJjQDEyMzQ1"},
}

func officeForms(t testing.TB) [][2]string {
	const doc, wrap = "word/document.xml", `<w:document xmlns:w="w"><w:tbl><w:tr><w:tc><w:p><w:r><w:t>Mật khẩu</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>Abc@12345</w:t></w:r></w:p></w:tc></w:tr></w:tbl></w:document>`
	cell := func(s string) string { return `<c t="inlineStr"><is><t>` + s + `</t></is></c>` }
	out := [][2]string{
		{"table.docx", string(officeFile(t, doc, wrap))},
		{"table.xlsx", string(officeFile(t, "xl/workbook.xml", `<workbook xmlns:r="r"><sheets><sheet name="S" r:id="r1"/></sheets></workbook>`, "xl/_rels/workbook.xml.rels", `<R><Relationship Id="r1" Target="worksheets/sheet1.xml"/></R>`,
			"xl/worksheets/sheet1.xml", "<w><sheetData><row>"+cell("User")+cell("Password")+"</row><row>"+cell("admin")+cell("Abc@12345")+"</row></sheetData></w>"))},
	}
	for _, part := range []string{"word/comments.xml", "word/header1.xml", "word/footer2.xml", "word/footnotes.xml", "word/endnotes.xml", "docProps/core.xml"} {
		out = append(out, [2]string{part + ".docx", string(officeFile(t, doc, wordText("hello"), part, wordText("Password: Abc@12345")))})
	}
	return append(out, [2]string{"notes.pptx", string(officeFile(t, "ppt/slides/slide1.xml", wordText("hello"), "ppt/notesSlides/notesSlide1.xml", wordText("Password: Abc@12345")))})
}

func TestSecretForms(t *testing.T) {
	t.Parallel()
	for _, c := range append(officeForms(t), hiddenForms...) {
		d, bad := SecretContent(c[0], []byte(c[1]))
		if !bad {
			t.Errorf("%s %.80q was not found", c[0], c[1])
		}
		if strings.Contains(d, "Abc") {
			t.Errorf("the detail shows the secret: %s", d)
		}
	}
	picture := officeFile(t, "word/document.xml", wordText("hello"), "word/media/image1.png", "x")
	if _, bad, unscanned := Scan("a.docx", picture); bad || !unscanned {
		t.Error("a picture in a Word file was not searched, and nobody says so")
	}
}

func TestDescribedNotSecret(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"The token is 32-byte random.", "Password is base64-encoded in transit.", "Password: 12-character minimum", "The password is needed", "The password is at least 12 characters long", "Password is SHA256", "The password is hashed with pbkdf2", "The secret key is Base64Url", "Mật khẩu là mã OTP6", "Mật khẩu là bắt buộc", "The password policy is section4a", "Secret key = 256-bit", "The API key is SHA256-hashed before storage.", "Mật khẩu: SHA256 + salt",
		"PIN: 6 chữ số", "Access token: JWT, RS256", "Refresh token: 30d", "Token is OAuth2-based", "Mật khẩu là tối thiểu 8 ký tự", "POST /api/v1/token -> 200", "Bước 2: đổi mật khẩu -> OTP2 screen", "| password | VARCHAR2(255) |",
		"| token | char64 | mã phiên |", "| Mật khẩu | AES256 |", "- PIN: AES-256-GCM", "api_key: X-Api-Key-V2", "Token: v2", "mật khẩu -> bước3", "mật khẩu = user.password1", "Password: see section4.2", "Token = RFC6749", "Key: value",
		"## Mật khẩu\n\nMật khẩu dài ít nhất 12 ký tự.\n", "User\tPassword\nadmin\t(xem két)"} {
		if d, bad := SecretContent("a.md", []byte(s)); bad {
			t.Errorf("%q was taken for a secret: %s", s, d)
		}
	}
}

func TestHideSecrets(t *testing.T) {
	t.Parallel()
	in := "# Máy chủ\r\nTên: app01\r\nMật khẩu: Abc@12345\r\n\r\n| Máy | Mật khẩu |\n|---|---|\n| a | Abc@12345 |\n| b | (xem két) |\n" + fakePEM + "\nend\n"
	out, details := HideSecrets(in)
	want := "# Máy chủ\r\nTên: app01\r\n[REDACTED:password]\r\n\r\n| Máy | Mật khẩu |\n|---|---|\n[REDACTED:password]\n| b | (xem két) |\n" + strings.Repeat("[REDACTED:private-key]\n", 3) + "end\n"
	if out != want {
		t.Errorf("got  %q\nwant %q", out, want)
	}
	if strings.Join(details, "; ") != "password, line 3; password, line 7; private-key, line 9" {
		t.Errorf("%q", details)
	}
	if out, details := HideSecrets("nothing\r\nhere"); out != "nothing\r\nhere" || details != nil {
		t.Errorf("a clean text was changed: %q %q", out, details)
	}
	all := ""
	for _, c := range hiddenForms {
		if out, d := HideSecrets(c[1]); strings.Contains(out, "Abc") || len(d) == 0 {
			t.Errorf("%q became %q", c[1], out)
		}
		all += c[1] + "\n\n"
	}
	out, _ = HideSecrets(all)
	if d, bad := SecretContent("a.md", []byte(out)); bad || strings.Contains(out, "Abc") {
		t.Errorf("still a secret: %s\n%s", d, out)
	}
}

func FuzzHideSecrets(f *testing.F) {
	for _, c := range hiddenForms {
		f.Add(c[1])
	}
	f.Add("Mật khẩu 0\x00:A00000")
	f.Add("\uFEFFMật khẩu\nAbc@12345")
	f.Add(fakePEM + "\n" + fakeGH + "\nMật khẩu:\n\nAbc@12345")
	f.Fuzz(func(t *testing.T, s string) {
		out, details := HideSecrets(s)
		if d, bad := SecretContent("text.md", []byte(out)); bad {
			t.Errorf("%q became %q: %s", s, out, d)
		}
		if len(details) == 0 && utf8.ValidString(s) && !strings.Contains(s, "\x00") && out != s {
			t.Errorf("%q was changed to %q", s, out)
		}
	})
}

// A slow search would stop an export. The limits are far above what it takes.
func TestScanSpeed(t *testing.T) {
	t.Parallel()
	for name, s := range map[string]string{
		"labels": strings.Repeat("password: x\n", 20_000),
		"words":  strings.Repeat("Quy trình của token và mật khẩu được mô tả trong tài liệu, key và secret.\n", 2_500),
		"line":   strings.Repeat("a", 10<<20),
		"rows":   strings.Repeat("| token | char64 |\t", 10_000),
	} {
		begin := time.Now()
		Scan("a.md", []byte(s))
		first := time.Since(begin)
		if begin = time.Now(); first > time.Minute {
			t.Errorf("%s: %v", name, first)
		}
		if Scan("b.md", []byte(s)); time.Since(begin) > first/2+100*time.Millisecond {
			t.Errorf("%s: the same content was searched twice", name)
		}
	}
}

// A password of digits only is one under a header that says so, and nowhere else.
func TestDigitsInTables(t *testing.T) {
	t.Parallel()
	cell := func(s string) string { return `<w:tc><w:p><w:r><w:t>` + s + `</w:t></w:r></w:p></w:tc>` }
	word := officeFile(t, "word/document.xml", `<w:document xmlns:w="w"><w:tbl><w:tr>`+cell("Tài khoản")+cell("Mật khẩu")+`</w:tr><w:tr>`+cell("INPUTT")+cell("123456")+`</w:tr></w:tbl></w:document>`)
	cell = func(s string) string { return `<c t="inlineStr"><is><t>` + s + `</t></is></c>` }
	number := `<c><v>123456</v></c>`
	sheet := officeFile(t, "xl/workbook.xml", `<workbook xmlns:r="r"><sheets><sheet name="S" r:id="r1"/></sheets></workbook>`, "xl/_rels/workbook.xml.rels", `<R><Relationship Id="r1" Target="worksheets/sheet1.xml"/></R>`,
		"xl/worksheets/sheet1.xml", "<w><sheetData><row>"+cell("User")+cell("Password")+"</row><row>"+cell("INPUTT")+number+"</row></sheetData></w>")
	for name, text := range map[string]string{"a.docx": string(word), "a.xlsx": string(sheet), "a.csv": "user,password\nINPUTT,123456\n", "a.md": "| Hệ thống | Tài khoản | Mật khẩu |\n|---|---|---|\n| T24 | INPUTT | 123456 |",
		"b.md": "| Mật khẩu | 123456 |", "c.md": "| User | Default password (UAT) |\n|---|---|\n| a | `1234` |"} {
		if _, bad := SecretContent(name, []byte(text)); !bad {
			t.Errorf("%s was not found", name)
		}
	}
	for _, text := range []string{"| Team | Password resets | Year |\n|---|---|---|\n| A | 1200 | 2024 |", "| Password length | 4096 |", "| Suite | Pass | Fail |\n|---|---|---|\n| unit | 1200 | 3 |", "| Số lần đổi mật khẩu | 1200 |",
		"| Field | Type | Max |\n|---|---|---|\n| password | varchar | 1024 |", "| Tháng | Lượt quên mật khẩu |\n|---|---|\n| 1 | 1234 |", "| Model | Tokens |\n|---|---|\n| a | 200000 |", "| User | Password |\n|---|---|\n| a | 12 |"} {
		if d, bad := SecretContent("a.md", []byte(text)); bad {
			t.Errorf("%q was taken for a secret: %s", text, d)
		}
	}
}

// Rules of a workspace go through HideSecrets, which must leave them as they are.
func TestHideSecretsKeepsRules(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"Never put a password in the code: use a secret store.",
		"Không ghi mật khẩu vào log.",
		"Mật khẩu: không được ghi vào tài liệu",
		"Password rules: at least 12 characters, one digit",
		"Use token: $GITHUB_TOKEN",
		"API key: ask the admin",
		"Read DB_PASS from the environment",
		"DB_PASS=${DB_PASS}",
		"Password hashing is argon2id",
		"The password algorithm is SHA256 with salt",
		"Thuật toán băm mật khẩu là SHA-256",
		"Mật khẩu là bcrypt12",
		"The password policy is ISO27001 compliant",
		"Reset password: POST /api/v1/reset",
		"Token budget: 200000",
		"Max tokens: 4096",
		"Key: value",
		"password field is input2 on the form",
		"The password screen is T24.LOGIN2",
		"Password screen is Screen2",
		"Mật khẩu: tối thiểu 8 ký tự",
		"Mã PIN: 6 chữ số",
		"Secret: xem Vault",
		"Token usage: 50%",
		"API key: sk-...",
		"## Mật khẩu\n\nNgười dùng đổi mật khẩu sau 90 ngày.",
		"## Token\n\nBước 1: gọi API v2",
		"| Trường | Bắt buộc |\n|---|---|\n| password | Có |",
		"password: string (8..64)",
		"Session token: UUIDv4",
		"Token type: Bearer",
		"Primary key: customer_id2",
		"Public key: see docs/keys2.md",
		"Access key: F5",
		"Hot key: Ctrl+Shift+P",
		"Foreign key: ACCT_ID1",
		"Token: ERC20",
		"Password expires after: 90days",
		"pin: node@20.1.0",
		"Pin versions: react@18.2.0",
		"secret: k8s/my-app-secret",
		"Token => user123",
		"Users are identified by customer_id2.", "Mật khẩu - đổi sau 90 ngày", "Password – see docs/vault2.md", "The password length is 12-characters", "The password service is http://auth:8080/v1", "The password hash is argon2id"} {
		if out, details := HideSecrets(s); out != s {
			t.Errorf("%q became %q: %v", s, out, details)
		}
	}
}
