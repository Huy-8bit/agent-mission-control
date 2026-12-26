// Command bench measures the server on this computer: ingestion over HTTP, delivery on
// the stream, and the queries of the web app with that data. It uses a throwaway database.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/config"
	"missioncontrol/internal/event"
	"missioncontrol/internal/ingest"
	"missioncontrol/internal/live"
	"missioncontrol/internal/server"
	"missioncontrol/internal/store"
)

func must[T any](v T, err error) T { check(err); return v }
func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}

func pct(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	return d[min(int(p*float64(len(d))), len(d)-1)].Round(100 * time.Microsecond)
}

func main() {
	total := flag.Int("events", 100_000, "events to send")
	machines := flag.Int("machines", 4, "collectors that send at the same time")
	batch := flag.Int("batch", 200, "events in one request")
	flag.Parse()
	ctx := context.Background()
	base := os.Getenv("AMC_TEST_DATABASE_URL")
	if base == "" {
		base = "postgres://amc:amc@127.0.0.1:55437/amc_test?sslmode=disable"
	}
	u := must(url.Parse(base))
	if !strings.HasSuffix(u.Path, "_test") {
		check(fmt.Errorf("the database name must end in _test"))
	}
	admin := must(pgx.Connect(ctx, base))
	name := "amc_bench_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8] + "_test"
	must(admin.Exec(ctx, "CREATE DATABASE "+name))
	defer func() { must(admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")) }()
	u.Path = "/" + name
	pool := must(store.Open(ctx, u.String(), 16))
	defer pool.Close()
	schema := must(store.Migrate(ctx, pool))
	hub, log := live.NewHub(), slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	in := ingest.New(pool, hub, log)
	go in.Run(ctx)
	l := must(net.Listen("tcp", "127.0.0.1:0"))
	pub := must(url.Parse("http://" + l.Addr().String()))
	s := server.New(ctx, config.Server{Addr: l.Addr().String(), PublicURL: pub}, pool, in, hub, log, schema)
	go http.Serve(l, s.Handler())

	call := func(token, method, path string, body any) ([]byte, int) {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, pub.String()+"/api/v1"+path, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+token)
		res := must(http.DefaultClient.Do(req))
		defer res.Body.Close()
		return must(io.ReadAll(res.Body)), res.StatusCode
	}
	_, adminToken, err := server.CreateToken(ctx, pool, "bench", "admin", nil)
	check(err)

	// one stream client measures the time from sending an event to receiving it
	var mu sync.Mutex
	sent := map[string]time.Time{}
	var delivery []time.Duration
	req, _ := http.NewRequest("GET", pub.String()+"/api/v1/stream", nil)
	req.Header.Set("Authorization", "Bearer "+adminToken)
	res := must(http.DefaultClient.Do(req))
	go func() {
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(nil, 4<<20)
		for sc.Scan() {
			i := strings.Index(sc.Text(), `"event_id":"`)
			if i < 0 {
				continue
			}
			id := sc.Text()[i+12 : i+48]
			mu.Lock()
			if t, ok := sent[id]; ok {
				delivery = append(delivery, time.Since(t))
			}
			mu.Unlock()
		}
	}()

	type job struct {
		token string
		body  []*event.Event
	}
	per := *total / *machines
	queues := make([][]job, *machines)
	for m := range queues {
		_, tok, err := server.CreateToken(ctx, pool, "m", "collector", nil)
		check(err)
		id := uuid.New()
		call(tok, "POST", "/collector/register", map[string]any{"machine_id": id, "hostname": fmt.Sprintf("bench-%d", m), "version": "bench"})
		var cur []*event.Event
		for i := 0; i < per; i++ {
			ext := fmt.Sprintf("s%d", i/2000) // 2000 events for one session, one of ten belongs to a sub-agent
			sid := event.SessionID("bench", id, ext)
			agent := ""
			if i/2%10 == 0 {
				agent = fmt.Sprintf("a%d", i/200)
			}
			e := &event.Event{EventID: uuid.New(), SchemaVersion: 1, Provider: "bench", MachineID: id, SessionID: &sid, AgentID: event.Ptr(event.AgentID(sid, agent)), Simulated: true,
				External: event.External{Session: ext, Agent: agent, ToolCall: fmt.Sprintf("t%d", i/2)}, Source: event.SourceMock, Basis: event.Reported, Severity: event.Info, Summary: "Read internal/server/tasks.go"}
			t := event.Tool{Name: []string{"Read", "Bash", "Edit", "Grep"}[i/2%4], Kind: "read", InputSummary: "internal/server/tasks.go", OutputExcerpt: strings.Repeat("output of the tool ", 20)}
			e.Type = event.ToolStarted
			if i%2 == 1 {
				e.Type = event.ToolCompleted
			}
			e.SetPayload(t)
			if cur = append(cur, e); len(cur) == *batch {
				queues[m] = append(queues[m], job{tok, cur})
				cur = nil
			}
		}
		if len(cur) > 0 {
			queues[m] = append(queues[m], job{tok, cur})
		}
	}
	var lat []time.Duration
	busy, stored := 0, 0
	var wg sync.WaitGroup
	start := time.Now()
	for _, q := range queues {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, j := range q {
				for _, e := range j.body {
					e.Timestamp = time.Now().UTC()
				}
				for {
					t := time.Now()
					mu.Lock()
					sent[j.body[0].EventID.String()] = t
					mu.Unlock()
					b, code := call(j.token, "POST", "/collector/events", map[string]any{"events": j.body})
					if code == 429 {
						mu.Lock()
						busy++
						mu.Unlock()
						time.Sleep(50 * time.Millisecond)
						continue
					}
					if code != 200 {
						check(fmt.Errorf("status %d: %s", code, b))
					}
					mu.Lock()
					lat = append(lat, time.Since(t))
					stored += len(j.body)
					mu.Unlock()
					break
				}
			}
		}()
	}
	wg.Wait()
	took := time.Since(start)
	time.Sleep(300 * time.Millisecond)
	fmt.Printf("%s/%s, %d CPUs, Go %s, PostgreSQL in Docker without fsync\n\n", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), runtime.Version())
	fmt.Printf("ingestion: %d events, %d collectors, batches of %d: %.1f s, %.0f events/s\n", stored, *machines, *batch, took.Seconds(), float64(stored)/took.Seconds())
	fmt.Printf("batch request: p50 %s, p95 %s, p99 %s; refused as busy: %d\n", pct(lat, .5), pct(lat, .95), pct(lat, .99), busy)
	mu.Lock()
	fmt.Printf("send to stream client: p50 %s, p95 %s (%d samples of %d batches; a slow client is dropped)\n\n", pct(delivery, .5), pct(delivery, .95), len(delivery), len(lat))
	mu.Unlock()
	must(pool.Exec(ctx, "ANALYZE"))

	b, _ := call(adminToken, "GET", "/sessions?limit=1", nil)
	var first struct{ Items []struct{ ID string } }
	check(json.Unmarshal(b, &first))
	sid := first.Items[0].ID
	for _, p := range []string{"/overview", "/analytics", "/sessions", "/tasks", "/graph?session_id=" + sid, "/tool-calls?session_id=" + sid, "/timeline?session_id=" + sid, "/events", "/events?q=tasks.go", "/system"} {
		var d []time.Duration
		size := 0
		for range 20 {
			t := time.Now()
			b, code := call(adminToken, "GET", p, nil)
			if code != 200 {
				check(fmt.Errorf("%s: %d %s", p, code, b))
			}
			d, size = append(d, time.Since(t)), len(b)
		}
		fmt.Printf("GET %-22s p50 %-8s p95 %-8s %d kB\n", strings.SplitN(p, "=", 2)[0], pct(d, .5), pct(d, .95), size/1024)
	}
	t := time.Now()
	n, err := ingest.Replay(ctx, pool, false)
	check(err)
	fmt.Printf("\nreplay: %d events in %.1f s\n", n, time.Since(t).Seconds())
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	fmt.Printf("memory of this process (server and load generator): %d MB\n", m.Sys>>20)
}
