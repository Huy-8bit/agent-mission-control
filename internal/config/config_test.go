package config

import (
	"slices"
	"testing"
)

func TestLoad(t *testing.T) {
	names := []string{"AMC_ADDR", "AMC_PUBLIC_URL", "AMC_ALLOWED_HOSTS", "AMC_DATABASE_URL", "AMC_DB_MAX_CONNS", "AMC_LOG_LEVEL", "AMC_LOGIN", "AMC_DATA_DIR", "AMC_MAX_UPLOAD_MB"}
	load := func(kv ...string) (Server, error) {
		for _, n := range names {
			t.Setenv(n, "")
		}
		t.Setenv("AMC_DATABASE_URL", "postgres://x")
		for i := 0; i < len(kv); i += 2 {
			t.Setenv(kv[i], kv[i+1])
		}
		return Load()
	}
	c, err := load()
	if err != nil || c.Addr != "127.0.0.1:7410" || c.PublicURL.Host != "localhost:7410" || c.MaxConns != 16 {
		t.Errorf("defaults: %+v %v", c, err)
	}
	c, err = load("AMC_ALLOWED_HOSTS", " Amc.Example , ,b:1", "AMC_PUBLIC_URL", "https://amc.example")
	if err != nil || !slices.Equal(c.AllowedHosts, []string{"amc.example", "b:1"}) || c.PublicURL.Scheme != "https" {
		t.Errorf("%+v %v", c, err)
	}
	if c, err := load(); err != nil || c.NoLogin {
		t.Errorf("a login must be the default: %v", err)
	}
	if c, err := load("AMC_LOGIN", "off", "AMC_ALLOWED_HOSTS", "127.0.0.1:7410,[::1]:7410"); err != nil || !c.NoLogin {
		t.Errorf("no login on this machine: %v", err)
	}
	for _, kv := range [][]string{{"AMC_PUBLIC_URL", "https://amc.example"}, {"AMC_ALLOWED_HOSTS", "192.168.1.5:7410"}, {"AMC_PUBLIC_URL", "http://localhost.amc.example"}} {
		if _, err := load(append(kv, "AMC_LOGIN", "off")...); err == nil {
			t.Errorf("no login with %v", kv)
		}
	}
	for _, bad := range [][2]string{{"AMC_DATABASE_URL", ""}, {"AMC_PUBLIC_URL", "ftp://x"}, {"AMC_PUBLIC_URL", "localhost"},
		{"AMC_DB_MAX_CONNS", "1"}, {"AMC_DB_MAX_CONNS", "many"}, {"AMC_MAX_UPLOAD_MB", "0"}} {
		if _, err := load(bad[0], bad[1]); err == nil {
			t.Errorf("%s=%q is accepted", bad[0], bad[1])
		}
	}
}
