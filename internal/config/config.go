// Package config reads the server configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type Server struct {
	Addr         string   // AMC_ADDR, default 127.0.0.1:7410
	PublicURL    *url.URL // AMC_PUBLIC_URL, default http://localhost:7410
	AllowedHosts []string // AMC_ALLOWED_HOSTS, extra Host header values
	DatabaseURL  string   // AMC_DATABASE_URL, required
	MaxConns     int32    // AMC_DB_MAX_CONNS, default 16
	LogLevel     string   // AMC_LOG_LEVEL, default info
	// NoLogin (AMC_LOGIN=off) treats every local browser as the admin. It is only
	// possible while the server answers to names of this machine alone.
	NoLogin bool
	// DataDir (AMC_DATA_DIR) holds the files that people attach. Empty: no uploads.
	DataDir       string
	MaxUploadSize int64 // AMC_MAX_UPLOAD_MB, default 25
	Telegram      Telegram
}

// Telegram connects a bot. Without a token there is none.
type Telegram struct {
	Token    string  // TELEGRAM_BOT_TOKEN, a secret
	Chat     int64   // TELEGRAM_CHAT_ID, the only chat that the bot listens to
	People   []int64 // TELEGRAM_USER_IDS, who may give orders; default: the owner of the chat
	Language string  // TELEGRAM_LANGUAGE, vi or en
	API      string  // for tests
}

func telegram() (t Telegram, err error) {
	t = Telegram{Token: strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")), Language: env("TELEGRAM_LANGUAGE", "vi")}
	if t.Token == "" {
		return t, nil
	}
	if t.Chat, err = strconv.ParseInt(strings.TrimSpace(os.Getenv("TELEGRAM_CHAT_ID")), 10, 64); err != nil || t.Chat == 0 {
		return t, errors.New("TELEGRAM_CHAT_ID must be the number of the chat")
	}
	for _, x := range strings.FieldsFunc(os.Getenv("TELEGRAM_USER_IDS"), func(r rune) bool { return r == ',' || r == ' ' }) {
		n, err := strconv.ParseInt(x, 10, 64)
		if err != nil || n <= 0 {
			return t, errors.New("TELEGRAM_USER_IDS must be numbers, separated by commas")
		}
		t.People = append(t.People, n)
	}
	return t, nil
}

func Load() (Server, error) {
	c := Server{Addr: env("AMC_ADDR", "127.0.0.1:7410"), DatabaseURL: os.Getenv("AMC_DATABASE_URL"), LogLevel: env("AMC_LOG_LEVEL", "info")}
	if c.DatabaseURL == "" {
		return c, errors.New("AMC_DATABASE_URL is required")
	}
	u, err := url.Parse(env("AMC_PUBLIC_URL", "http://localhost:7410"))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return c, errors.New("AMC_PUBLIC_URL must be an http or https URL")
	}
	c.PublicURL = u
	for _, h := range strings.Split(os.Getenv("AMC_ALLOWED_HOSTS"), ",") {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			c.AllowedHosts = append(c.AllowedHosts, h)
		}
	}
	n, err := strconv.Atoi(env("AMC_DB_MAX_CONNS", "16"))
	if err != nil || n < 4 || n > 200 {
		return c, fmt.Errorf("AMC_DB_MAX_CONNS must be a number from 4 to 200")
	}
	c.MaxConns = int32(n)
	c.DataDir = os.Getenv("AMC_DATA_DIR")
	mb, err := strconv.Atoi(env("AMC_MAX_UPLOAD_MB", "25"))
	if err != nil || mb < 1 || mb > 200 {
		return c, fmt.Errorf("AMC_MAX_UPLOAD_MB must be a number from 1 to 200")
	}
	c.MaxUploadSize = int64(mb) << 20
	if c.Telegram, err = telegram(); err != nil {
		return c, err
	}
	switch v := env("AMC_LOGIN", "on"); v {
	case "on":
	case "off":
		for _, h := range append([]string{c.PublicURL.Host}, c.AllowedHosts...) {
			if !loopback(h) {
				return c, fmt.Errorf("AMC_LOGIN=off works on this machine only, but %q is another address. Set AMC_LOGIN=on", h)
			}
		}
		c.NoLogin = true
	default:
		return c, errors.New("AMC_LOGIN must be on or off")
	}
	return c, nil
}

func loopback(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

func env(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}
