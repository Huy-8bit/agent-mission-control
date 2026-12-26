package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"missioncontrol/internal/collector/ipc"
)

func init() {
	register("telegram", subcommand{summary: "Connect a Telegram bot: amc telegram --chat=<chat ID>", run: runTelegram})
}

var botToken = regexp.MustCompile(`^[0-9]{5,20}:[A-Za-z0-9_-]{30,80}$`)

func runTelegram(args []string) int {
	f := flag.NewFlagSet("telegram", flag.ContinueOnError)
	chat := f.String("chat", "", "the ID of the chat that the bot listens to")
	users := f.String("users", "", "Telegram IDs of the people who may give orders, separated by commas; default: the owner of the chat")
	if err := f.Parse(args); err != nil {
		return 2
	}
	if os.Getenv(ipc.EnvExecutionID) != "" {
		return fail(errors.New("a task cannot change the Telegram connection"))
	}
	if n, err := strconv.ParseInt(*chat, 10, 64); err != nil || n == 0 {
		return fail(errors.New("give the ID of the chat: amc telegram --chat=<chat ID>"))
	}
	dir, err := home()
	if err != nil {
		return fail(err)
	}
	token, err := readSecret("Token of the bot (it stays hidden): ")
	if err != nil {
		return fail(err)
	}
	if !botToken.MatchString(token) {
		return fail(errors.New("this is not a token of a bot; copy it from BotFather"))
	}
	name, err := botName(token)
	if err != nil {
		return fail(err)
	}
	if err := setEnv(filepath.Join(dir, ".env"), [][2]string{{"TELEGRAM_BOT_TOKEN", token}, {"TELEGRAM_CHAT_ID", *chat}, {"TELEGRAM_USER_IDS", strings.ReplaceAll(*users, " ", "")}}); err != nil {
		return fail(err)
	}
	fmt.Printf("The bot @%s is saved in .env. Starting the server again ...\n", name)
	if err := inHome(dir, false, "docker", "compose", "up", "-d", "--no-build", "--wait", "server"); err != nil {
		return fail(err)
	}
	fmt.Printf("Done. Write /help to @%s in the chat.\n", name)
	return 0
}

// readSecret reads a line without showing it, when a terminal is there.
func readSecret(ask string) (string, error) {
	if st, err := os.Stdin.Stat(); err == nil && st.Mode()&fs.ModeCharDevice != 0 && runtime.GOOS != "windows" {
		fmt.Fprint(os.Stderr, ask)
		stty := func(arg string) error {
			c := exec.Command("stty", arg)
			c.Stdin = os.Stdin
			return c.Run()
		}
		if stty("-echo") == nil {
			defer func() { _ = stty("echo"); fmt.Fprintln(os.Stderr) }()
		}
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if line = strings.TrimSpace(line); line == "" {
		return "", errors.Join(errors.New("no token was given"), err)
	}
	return line, nil
}

func botName(token string) (string, error) {
	c := http.Client{Timeout: 15 * time.Second}
	res, err := c.Get("https://api.telegram.org/bot" + token + "/getMe")
	if err != nil {
		return "", errors.New("Telegram cannot be reached") // the error itself has the token
	}
	defer res.Body.Close()
	var a struct {
		OK     bool `json:"ok"`
		Result struct {
			Username string `json:"username"`
		} `json:"result"`
	}
	if json.NewDecoder(res.Body).Decode(&a) != nil || !a.OK {
		return "", errors.New("Telegram does not accept this token")
	}
	return a.Result.Username, nil
}

// setEnv changes some variables of a .env file and keeps every other line.
func setEnv(path string, set [][2]string) error {
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var out []string
	for l := range strings.Lines(string(b)) {
		l = strings.TrimRight(l, "\r\n")
		keep := true
		for _, s := range set {
			keep = keep && !strings.HasPrefix(strings.TrimSpace(l), s[0]+"=")
		}
		if keep {
			out = append(out, l)
		}
	}
	for _, s := range set {
		if s[1] != "" {
			out = append(out, s[0]+"="+s[1])
		}
	}
	return ipc.WriteFileAtomic(path, []byte(strings.Join(out, "\n")+"\n"), 0o600)
}
