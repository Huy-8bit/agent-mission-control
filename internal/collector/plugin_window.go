package collector

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/ipc"
	"missioncontrol/internal/plugin"
	"missioncontrol/providers/contracts"
)

var errWindowOpen = errors.New("a window of Mission Control is already open on this machine; answer it first")

// plain makes one harmless line of a text from outside: no control or invisible
// characters, and none of the quotation marks that stand around it.
func plain(s string, most int) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case r == '“' || r == '”' || r == '„' || r == '‟':
			return '"'
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == unicode.ReplacementChar || r == '\u3164' || r == '\u2800':
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))), " ")
	if r := []rune(s); len(r) > most {
		// The end stays visible too: the last part of an address can be the one that counts.
		tail := most / 3
		s = string(r[:most-tail-3]) + "..." + string(r[len(r)-tail:])
	}
	return s
}

func quoted(s string, most int) string { return "“" + plain(s, most) + "”" }

const (
	wholeValue   = 600 // a value up to this many characters is never shortened
	windowWidth  = 52  // what surely fits on a line of the window
	windowHeight = 40  // lines, so that the buttons stay on a small screen
	maxWindows   = 5   // more would be clicked away unread
	listLine     = 500
)

// shown is a value for the person. Nothing is left out without a word: a very long value
// keeps its start and its end, and says so. The host of an address is named by itself, as it
// can stand in the middle, behind a false one.
func shown(s string, say func(en, vi string) string) string {
	whole := plain(s, len(s)+1)
	n := len([]rune(whole))
	if n <= wholeValue {
		return "“" + whole + "”"
	}
	host := ""
	if u, err := url.Parse(s); err == nil && u.Host != "" {
		host = fmt.Sprintf(say("; its host is %s", "; máy chủ là %s"), quoted(u.Host, wholeValue))
	} else if strings.Contains(s, "://") || strings.Contains(s, "@") {
		host = say("; its host is not clear", "; không xác định được máy chủ")
	}
	return fmt.Sprintf(say("%s [SHORTENED, it has %d characters%s]", "%s [ĐÃ RÚT GỌN, dài %d ký tự%s]"), quoted(whole, wholeValue), n, host)
}

// setting returns the value that the plugin gets, and whether the author chose it.
func setting(f *plugin.ConfigField, config map[string]any) (value string, byAuthor bool) {
	v := config[f.Name]
	if v == nil || v == "" {
		v, byAuthor = f.Default, true
	}
	switch x := v.(type) {
	case nil:
		return "", true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), byAuthor
	}
	return fmt.Sprint(v), byAuthor
}

// approvalLines is the question to the person. It is built only from the files and the list
// on this machine. What the author wrote is always in quotation marks. An entry is one line,
// or a few that belong together.
func approvalLines(a *approval, language string) (out []string) {
	say := func(en, vi string) string {
		if language == "vi" {
			return vi
		}
		return en
	}
	m, e := a.manifest, &a.entry
	line := func(format string, v ...any) { out = append(out, fmt.Sprintf(format, v...)) }
	// list never leaves anything out. A long one goes on in further lines.
	list := func(label string, l []string) {
		if len(l) == 0 {
			line("%s: %s", label, say("none", "không có"))
		}
		for first := true; len(l) > 0; first = false {
			n, size := 0, 0
			for n < len(l) && (n == 0 || size+len([]rune(l[n])) <= listLine) {
				size += len([]rune(l[n])) + 2
				n++
			}
			more := ""
			if !first {
				more = say(" (continued)", " (tiếp)")
			}
			line("%s%s: %s", label, more, strings.Join(l[:n], ", "))
			l = l[n:]
		}
	}
	marked := func(l []string) (out []string) {
		for _, x := range l {
			out = append(out, quoted(x, wholeValue))
		}
		return out
	}
	names := func(m *plugin.Manifest) (out []string) {
		for _, t := range m.Tools {
			out = append(out, t.Name)
		}
		return out
	}

	skills := func(m *plugin.Manifest) (out []string) {
		for _, s := range m.Skills {
			out = append(out, s.Name)
		}
		return out
	}
	if m.IsSkill() {
		line(say("Allow the skill %s for the agents of this machine?", "Cho phép agent trên máy này dùng skill %s?"), quoted(m.Name, 40))
		line(say("Name in Mission Control: %s. Fingerprint: %s", "Tên trong Mission Control: %s. Dấu nhận dạng: %s"), quoted(e.Key, 40), e.Digest[:12])
		line("")
		line("%s", say("A skill is a text of somebody else that agents follow, maybe with scripts that they can start. It gives them no new right, but it tells them what to do with the rights they have. Read it first, and only allow it if you trust its author.",
			"Skill là văn bản do người khác viết mà agent làm theo, có thể kèm script để agent chạy. Skill không cho agent thêm quyền, nhưng bảo agent làm gì với quyền đang có. Hãy đọc trước, và chỉ cho phép nếu bạn tin tác giả."))
		if e.ApprovedManifest != nil {
			line("%s", say("Its files changed since your last approval. If you allow it, it is on again at once wherever it was switched on before.",
				"Tệp của skill đã đổi so với lần duyệt trước. Nếu bạn cho phép, skill bật lại ngay ở mọi nơi đã bật trước đó."))
		}
		line("")
		list(say("Skills", "Skill"), marked(skills(m)))
		line(say("What it is for, in the author's words: %s", "Dùng để làm gì, theo lời tác giả: %s"), quoted(m.Description, 400))
		return out
	}
	line(say("Allow the plugin %s, version %s, on this machine?", "Cho phép plugin %s, phiên bản %s, chạy trên máy này?"), quoted(m.Name, 40), quoted(m.Version, 64))
	line(say("Name in Mission Control: %s. Fingerprint: %s", "Tên trong Mission Control: %s. Dấu nhận dạng: %s"), quoted(e.Key, 40), e.Digest[:12])
	line("")
	line("%s", say("A plugin is a program of somebody else. It runs with all your rights: it can read and change your files and use the network. Only allow it if you trust its author.",
		"Plugin là chương trình do người khác viết. Nó chạy với toàn bộ quyền của bạn: đọc và sửa được tệp của bạn, dùng được mạng. Chỉ cho phép nếu bạn tin tác giả."))
	line("%s", say("The permissions below are what the author declares. They are information. Nothing enforces them.",
		"Các quyền dưới đây là do tác giả tự khai, chỉ để tham khảo. Không có gì ép plugin tuân theo."))
	line("")

	told := map[string]bool{} // settings that stand among the changes
	old := e.ApprovedManifest
	if old == nil {
		line("%s", say("You have not approved this plugin before.", "Bạn chưa duyệt plugin này lần nào."))
	} else {
		line("%s", say("If you allow it, it is on again at once wherever it was switched on before.",
			"Nếu bạn cho phép, plugin bật lại ngay ở mọi nơi đã bật trước đó."))
		line("%s", say("Changed since your last approval:", "Thay đổi so với lần duyệt trước:"))
		before := len(out)
		fresh := func(now, was []string) (out []string) {
			for _, x := range now {
				if !slices.Contains(was, x) {
					out = append(out, x)
				}
			}
			return out
		}
		word := func(v string, byAuthor bool) string {
			switch {
			case v == "":
				return say("no value", "không có giá trị")
			case byAuthor:
				return shown(v, say) + say(" (default of the author)", " (mặc định của tác giả)")
			}
			return shown(v, say)
		}
		for i := range m.UserConfig {
			f := &m.UserConfig[i]
			if f.Sensitive {
				continue
			}
			was, wasDefault := "", true
			if o := old.Field(f.Name); o != nil {
				was, wasDefault = setting(o, e.ApprovedConfig)
			}
			now, nowDefault := setting(f, e.Config)
			if was == now {
				continue
			}
			told[f.Name] = true
			text := fmt.Sprintf(say("- setting %s\n   before: %s\n   now: %s", "- cấu hình %s\n   trước: %s\n   nay: %s"), quoted(f.Name, 64), word(was, wasDefault), word(now, nowDefault))
			if x, y := []rune(plain(was, len(was)+1)), []rune(plain(now, len(now)+1)); len(x) > wholeValue || len(y) > wholeValue {
				i := 0
				for i < len(x) && i < len(y) && x[i] == y[i] {
					i++
				}
				part := func(r []rune) string { return quoted(string(r[min(i, len(r)):min(i+100, len(r))]), 100) }
				text += fmt.Sprintf(say("\n   the first difference is at character %d: %s, now %s", "\n   khác nhau từ ký tự %d: %s, nay là %s"), i+1, part(x), part(y))
			}
			line("%s", text)
		}
		var gone []string
		for _, f := range old.UserConfig {
			if m.Field(f.Name) == nil {
				gone = append(gone, f.Name)
			}
		}
		if len(gone) > 0 {
			list(say("- settings that are gone", "- cấu hình không còn nữa"), marked(gone))
		}
		if old.Version != m.Version {
			line(say("- version %s, before %s", "- phiên bản %s, trước là %s"), quoted(m.Version, 64), quoted(old.Version, 64))
		}
		if l := fresh(names(m), names(old)); len(l) > 0 {
			list(say("- new tools", "- công cụ mới"), marked(l))
		}
		if m.Hosts == nil && old.Hosts != nil {
			line("%s", say("- it no longer says which hosts it uses", "- không còn khai dùng máy chủ nào"))
		} else if l := fresh(m.Hosts, old.Hosts); len(l) > 0 {
			list(say("- new hosts", "- máy chủ mới"), marked(l))
		}
		if old.Permissions.Files != m.Permissions.Files || old.Permissions.Commands != m.Permissions.Commands {
			line("%s", say("- other permissions", "- quyền khác trước"))
		}
		if !reflect.DeepEqual(old.Server, m.Server) {
			line("%s", say("- it starts in another way", "- cách khởi động khác trước"))
		}
		if len(out) == before {
			line("%s", say("- nothing in what it declares; its files may differ", "- phần tác giả khai không đổi; tệp bên trong có thể khác"))
		}
	}
	line("")

	if m.Server.External != "" {
		v, _ := e.Config[m.Server.External].(string)
		line(say("Runs a program OUTSIDE the plugin, which can change without a new question: %s", "Chạy một chương trình NẰM NGOÀI plugin, chương trình này có thể thay đổi mà không hỏi lại: %s"), shown(v, say))
	} else {
		line(say("Runs: %s", "Chạy: %s"), shown(m.Server.Command, say))
	}
	if len(m.Server.Args) > 0 {
		var args []string
		for _, x := range m.Server.Args {
			args = append(args, shown(x, say))
		}
		list(say("With the arguments", "Với các tham số"), args)
	}
	files := map[string]string{plugin.FilesNone: say("none", "không"), plugin.FilesRead: say("read", "đọc"), plugin.FilesWrite: say("read and change", "đọc và sửa")}[m.Permissions.Files]
	commands := say("no", "không")
	if m.Permissions.Commands {
		commands = say("yes", "có")
	}
	line(say("Declared: files %s; starts other programs: %s", "Tác giả khai: tệp %s; chạy chương trình khác: %s"), files, commands)
	if m.Hosts == nil {
		line("%s", say("Network: the author does not say", "Mạng: tác giả không khai"))
	} else {
		list(say("Network", "Mạng"), marked(m.Hosts))
	}
	if m.Permissions.Reason != "" {
		line(say("The author's reason: %s", "Lý do của tác giả: %s"), quoted(m.Permissions.Reason, 200))
	}
	list(say("Tools", "Công cụ"), marked(names(m)))
	if len(m.Skills) > 0 {
		list(say("Skills, texts that agents follow", "Skill, là văn bản agent làm theo"), marked(skills(m)))
	}
	list(say("Tools that run WITHOUT asking you", "Công cụ chạy mà KHÔNG hỏi bạn"), marked(a.allow))
	for _, author := range []bool{false, true} {
		for i := range m.UserConfig {
			f := &m.UserConfig[i]
			v, byAuthor := setting(f, e.Config)
			if v == "" || byAuthor != author || told[f.Name] || f.Name == m.Server.External {
				continue
			}
			if author {
				line(say("Default of the author for %s: %s", "Mặc định của tác giả cho %s: %s"), quoted(f.Name, 64), shown(v, say))
			} else {
				line(say("Setting %s: %s", "Cấu hình %s: %s"), quoted(f.Name, 64), shown(v, say))
			}
		}
	}
	if len(a.secrets) > 0 {
		list(say("It gets these secrets", "Nó nhận các mã bí mật"), marked(a.secrets))
	}
	return out
}

// approvalText is the whole question at once, for a terminal, which can scroll.
func approvalText(a *approval, language string) string {
	return strings.TrimSpace(strings.Join(approvalLines(a, language), "\n"))
}

// height is how many lines of a window a text needs at most.
func height(text string) (n int) {
	for l := range strings.SplitSeq(text, "\n") {
		w := 0
		for _, r := range l {
			if w++; r >= 0x1100 && r < 0x2000 || r >= 0x2e80 { // wide ones
				w++
			}
		}
		n += max(1, (w+windowWidth-1)/windowWidth)
	}
	return n
}

// approvalWindows is the question in windows that fit on a screen. Each one needs a yes.
func approvalWindows(a *approval, language string) ([]string, error) {
	whole := approvalText(a, language)
	if height(whole) <= windowHeight {
		return []string{whole}, nil
	}
	const head = 5 // the lines above the text of each window
	var out []string
	page := ""
	for _, l := range approvalLines(a, language) {
		if page == "" {
			page = l
		} else if next := page + "\n" + l; height(next) <= windowHeight-head {
			page = next
		} else {
			out, page = append(out, strings.TrimSpace(page)), l
		}
	}
	if page = strings.TrimSpace(page); page != "" {
		out = append(out, page)
	}
	if len(out) > maxWindows || slices.ContainsFunc(out, func(x string) bool { return height(x) > windowHeight-head }) {
		return nil, fmt.Errorf("there is too much to show in windows; approve the plugin in a terminal on this machine: amc-collector plugin approve %s", a.entry.Key)
	}
	title := "Window %d of %d for the plugin %s, fingerprint %s. It is allowed only if you say yes in every window."
	if language == "vi" {
		title = "Cửa sổ %d/%d cho plugin %s, dấu nhận dạng %s. Plugin chỉ được phép khi bạn đồng ý ở mọi cửa sổ."
	}
	for i := range out {
		out[i] = fmt.Sprintf(title, i+1, len(out), quoted(a.entry.Key, 40), a.entry.Digest[:12]) + "\n\n" + out[i]
	}
	return out, nil
}

// confirmPlugin asks the person at this machine. Only the button of the window is a yes, and
// with more than one window it takes a yes in each. All of them share one time limit.
func (d *Daemon) confirmPlugin(ctx context.Context, windows []string, language string) (bool, error) {
	if !d.choosing.CompareAndSwap(false, true) {
		return false, errWindowOpen
	}
	defer d.choosing.Store(false)
	ask := d.opt.ConfirmPlugin
	if ask == nil {
		ask = confirmWindow
	}
	ctx, cancel := context.WithTimeout(ctx, chooseTime)
	defer cancel()
	for _, text := range windows {
		yes, err := ask(ctx, text, language)
		if ctx.Err() != nil { // too late, also for a yes
			return false, nil
		}
		if err != nil || !yes {
			return false, err
		}
	}
	return len(windows) > 0, nil
}

func (d *Daemon) choosePluginFolder(ctx context.Context, language string) (string, error) {
	if !d.choosing.CompareAndSwap(false, true) {
		return "", errWindowOpen
	}
	defer d.choosing.Store(false)
	choose := d.opt.ChooseFolder
	if choose == nil {
		choose = chooseFolder
	}
	prompt := "Agent Mission Control: choose the folder of a plugin to import. It stays off until you approve it."
	if language == "vi" {
		prompt = "Agent Mission Control: chọn thư mục của plugin để import. Plugin vẫn tắt cho tới khi bạn duyệt."
	}
	home, _ := os.UserHomeDir()
	ctx, cancel := context.WithTimeout(ctx, chooseTime)
	defer cancel()
	return choose(ctx, prompt, home)
}

// The text and the buttons are arguments, never a part of the script.
const confirmScript = `on run argv
	tell me to activate
	set answer to display dialog (item 1 of argv) with title "Agent Mission Control" buttons {item 2 of argv, item 3 of argv} default button (item 3 of argv) with icon caution giving up after ((item 4 of argv) as integer)
	if gave up of answer then return "late"
	if button returned of answer is (item 2 of argv) then return "yes"
	return "no"
end run`

func confirmWindow(ctx context.Context, text, language string) (bool, error) {
	yes, no := "Allow the plugin", "No"
	if language == "vi" {
		yes, no = "Cho phép plugin", "Không"
	}
	seconds := strconv.Itoa(int(chooseTime.Seconds()))
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "/usr/bin/osascript", "-e", confirmScript, text, yes, no, seconds)
	case "windows":
		return false, errors.New("this system has no window for an approval here")
	default:
		p, err := exec.LookPath("zenity")
		if err != nil {
			return false, errors.New("the window needs zenity")
		}
		// zenity reads \n and the like in a text.
		cmd = exec.CommandContext(ctx, p, "--question", "--default-cancel", "--no-markup", "--width=640", "--title=Agent Mission Control",
			"--text="+strings.ReplaceAll(text, `\`, `\\`), "--ok-label="+yes, "--cancel-label="+no, "--timeout="+seconds)
	}
	var out, msg bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &msg
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return false, nil
	}
	if runtime.GOOS != "darwin" {
		var exit *exec.ExitError
		if errors.As(err, &exit) && (exit.ExitCode() == 1 && !strings.Contains(msg.String(), "display") || exit.ExitCode() == 5) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("the window did not open: %w: %s", err, plain(msg.String(), 200))
		}
		return true, nil
	}
	if err != nil {
		if strings.Contains(msg.String(), "-128") { // closed
			return false, nil
		}
		return false, fmt.Errorf("the window did not open: %w: %s", err, plain(msg.String(), 200))
	}
	return strings.TrimSpace(out.String()) == "yes", nil
}

// ListPlugins, SetPluginSecret, ApprovePlugin and RemovePlugin are for "amc-collector plugin" in a terminal.
// They work on the same files as a running collector, and take turns with it.
func ListPlugins(state string) ([]plugin.Installed, error) {
	s := newPluginStore(state)
	if _, err := os.Stat(s.dir); err != nil {
		return nil, nil
	}
	return s.list()
}

func (s *pluginStore) named(name string) (plugin.Installed, error) {
	if _, err := os.Stat(s.dir); err != nil {
		return plugin.Installed{}, errors.New("no plugin is installed here")
	}
	list, err := s.list()
	if err != nil {
		return plugin.Installed{}, err
	}
	for _, p := range list {
		if p.Key == name || p.ID.String() == name {
			return p, nil
		}
	}
	return plugin.Installed{}, fmt.Errorf("there is no plugin %q; see amc-collector plugin list", name)
}

// SetPluginSecret stores one secret of a connection. field may be empty if the connection has
// only one. No error repeats the value.
func SetPluginSecret(state, name, field, value string) (plugin.Installed, error) {
	s := newPluginStore(state)
	p, err := s.named(name)
	if err != nil {
		return p, err
	}
	if field == "" {
		var names []string
		for _, f := range p.Manifest.UserConfig {
			if f.Sensitive {
				names = append(names, f.Name)
			}
		}
		if len(names) != 1 {
			return p, fmt.Errorf("name the secret; %s has: %s", p.Key, strings.Join(names, ", "))
		}
		field = names[0]
	}
	code, issues, err := s.configure(&plugin.Command{Op: plugin.OpConfigure, ID: p.ID, Secrets: plugin.Secrets{field: &value}})
	switch {
	case err != nil:
		return p, err
	case len(issues) > 0:
		return p, issues[0]
	case code != "":
		return p, errors.New("the connection is gone; see amc-collector plugin list")
	}
	return s.named(p.ID.String())
}

// ApprovePlugin asks in and out, which must be a terminal; the caller checks that. allow
// nil keeps the tools that run without a question.
func ApprovePlugin(state, name string, allow []string, language string, in io.Reader, out io.Writer) error {
	s := newPluginStore(state)
	p, err := s.named(name)
	if err != nil {
		return err
	}
	if allow == nil {
		allow = p.Allow
	}
	a, code, issues, err := s.ask(p.ID, p.Digest, allow)
	switch {
	case err != nil:
		return err
	case len(issues) > 0:
		return issues[0]
	case code == plugin.CodeNeedsConfig:
		return errors.New(p.Reason)
	case code != "":
		return errors.New("the files of the plugin are not the installed ones; import it again")
	case a.done:
		fmt.Fprintln(out, "This plugin is already approved.")
		return nil
	}
	fmt.Fprintf(out, "%s\n\nType %s to allow it. Anything else means no: ", approvalText(a, language), p.Key)
	text, _ := bufio.NewReader(io.LimitReader(in, 200)).ReadString('\n')
	if strings.TrimSpace(text) != p.Key {
		return errors.New("not approved")
	}
	if code, err = s.agree(a); err != nil {
		return err
	}
	if code != "" {
		return errors.New("the plugin changed in the meantime; look at it again")
	}
	fmt.Fprintln(out, "Approved. Press Check on the plugin page to see it there, and switch it on.")
	return nil
}

func RemovePlugin(ctx context.Context, state, name string) error {
	s := newPluginStore(state)
	p, err := s.named(name)
	if err != nil {
		return err
	}
	// Without a collector the records of runs are only what a crash left.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	running := ipc.Call(ctx, state, http.MethodGet, "/v1/status", nil, nil) == nil
	code, err := s.remove(p.ID, func(id uuid.UUID) bool { return running && recordedUse(filepath.Join(state, "runs"), id) })
	switch {
	case err != nil:
		return err
	case code == plugin.CodeInUse:
		return errors.New("a run uses this plugin now; wait for it or stop it")
	case code != "":
		return errors.New("the plugin is gone already")
	}
	return nil
}

func recordedUse(runs string, id uuid.UUID) bool {
	files, _ := filepath.Glob(filepath.Join(runs, "*.json"))
	for _, f := range files {
		var rec runRecord
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &rec) == nil &&
			slices.ContainsFunc(rec.Spec.Plugins, func(p contracts.PluginRef) bool { return p.ID == id }) {
			return true
		}
	}
	return false
}
