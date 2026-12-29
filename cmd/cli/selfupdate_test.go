package main

import "testing"

// The database is in the answer too, because the server depends on it.
func TestServerImage(t *testing.T) {
	const config = `{"name":"mission-control","services":{"db":{"image":"postgres:17-alpine"},"server":{"build":{"context":"."},"depends_on":{"db":{}},"image":"mission-control-server:dev"}}}`
	if got, err := serverImage([]byte(config)); err != nil || got != "mission-control-server:dev" {
		t.Errorf("%q %v", got, err)
	}
	for _, bad := range []string{`{}`, `{"services":{"db":{"image":"postgres:17-alpine"}}}`, `x`} {
		if got, err := serverImage([]byte(bad)); err == nil {
			t.Errorf("%s: %q", bad, got)
		}
	}
}
