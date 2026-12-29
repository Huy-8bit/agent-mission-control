package collector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/ipc"
	"missioncontrol/internal/collector/spool"
	"missioncontrol/internal/event"
	"missioncontrol/internal/gitinfo"
	kb "missioncontrol/internal/knowledge"
	"missioncontrol/internal/plugin"
	"missioncontrol/internal/redact"
	"missioncontrol/providers/contracts"
)

// Version is set at build time.
var Version = "dev"

// Options are the parts that the program supplies.
type Options struct {
	Config   Config
	StateDir string
	Adapters []contracts.Adapter
	// Reserved are the IDs of all built-in providers, also those that are switched off.
	Reserved []string
	Log      *slog.Logger
	// ConfigPath is the file that keeps a folder the person allows. Empty: only in memory.
	ConfigPath string
	// ChooseFolder replaces the folder window of the system, for tests.
	ChooseFolder func(ctx context.Context, prompt, start string) (string, error)
	// ConfirmPlugin replaces the window that asks about a plugin, for tests.
	ConfirmPlugin func(ctx context.Context, text, language string) (bool, error)
	// CapturePage replaces the browser that takes pictures of pages, for tests.
	CapturePage func(ctx context.Context, base, page, language string) ([]byte, error)
	// Instructions are names of files that providers read as instructions, also of providers
	// that are switched off. Knowledge never writes them.
	Instructions []string
	// PluginFolder is where people put plugins and skills. Empty: there is none.
	PluginFolder string
	// Power puts the machine to sleep or switches it off. Without it the daemon refuses.
	Power PowerSystem
	// Zero values mean the normal timing. Tests use shorter ones.
	Heartbeat, InboxPoll, GraceInterrupt, GraceTerminate, CommandWait, ConfirmMode time.Duration
}

// Daemon is one running collector.
type Daemon struct {
	cfg      Config
	opt      Options
	state    string
	log      *slog.Logger
	adapters map[string]contracts.Adapter
	order    []string
	reserved map[string]bool
	env      contracts.Env
	git      gitinfo.Cache
	api      *api
	spool    *spool.Spool
	pipe     *pipeline
	sender   *sender
	runner   *runner
	lock     *lockFile
	stores   map[string]*fileState
	started  time.Time
	choosing atomic.Bool
	// one browser at a time
	capturing atomic.Bool
	stop      context.CancelFunc
	power     *powerState
	knowledge *knowledge
	search    *knowledgeSearch
	plugins   *plugins

	mu        sync.Mutex
	lastError string
	rss       int64
	rssAt     time.Time
	inFolder  *plugin.Folder // the last look at the plugin folder

	sourceMu  sync.Mutex
	sourceNow *sourceState
	sourceAt  time.Time

	planMu sync.Mutex
	plans  map[string]planUsage // by provider
}

func or(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// New opens the state directory and takes its lock. Call Run or Close next.
func New(opt Options) (*Daemon, error) {
	c := opt.Config
	if opt.Log == nil {
		opt.Log = slog.Default()
	}
	state, err := filepath.Abs(opt.StateDir)
	if err != nil {
		return nil, err
	}
	for _, d := range []string{state, ipc.InboxDir(state), filepath.Join(state, "runs")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	red, err := redact.New(c.Capture, c.Redact)
	if err != nil {
		return nil, err
	}
	lock, err := acquireLock(filepath.Join(state, "collector.lock"))
	if err != nil {
		return nil, err
	}
	d := &Daemon{cfg: c, opt: opt, state: state, log: opt.Log, lock: lock, started: time.Now(),
		power: newPowerState(), knowledge: newKnowledge(opt.Adapters, opt.Instructions), plugins: newPlugins(state),
		adapters: map[string]contracts.Adapter{}, reserved: map[string]bool{}, stores: map[string]*fileState{}, plans: map[string]planUsage{}}
	if d.spool, err = spool.Open(filepath.Join(state, "spool"), c.SpoolMaxBytes); err != nil {
		lock.release()
		return nil, err
	}
	for _, id := range opt.Reserved {
		d.reserved[id] = true
	}
	for _, a := range opt.Adapters {
		id := a.Descriptor().ID
		d.adapters[id] = a
		d.order = append(d.order, id)
		if d.stores[id], err = openState(filepath.Join(state, "adapter-"+id+".json")); err != nil {
			d.Close()
			return nil, err
		}
	}
	sort.Strings(d.order)
	d.env = contracts.Env{MachineID: c.MachineID, Capture: c.Capture, Repository: d.repository}
	d.api = newAPI(c.ServerURL, c.Token)
	d.pipe = newPipeline(c, d.spool, red, d.log)
	d.sender = &sender{api: d.api, spool: d.spool, log: d.log, retry: backoff{min: 500 * time.Millisecond, max: time.Minute}, report: d.report}
	d.runner = &runner{policy: c.Execution, machine: c.MachineID, dir: filepath.Join(state, "runs"), state: state, config: opt.ConfigPath,
		amc: d.findAMC, adapters: d.adapters, env: d.env, pipe: d.pipe, red: red, log: d.log,
		graceInt: or(opt.GraceInterrupt, 10*time.Second), graceTerm: or(opt.GraceTerminate, 5*time.Second), confirm: or(opt.ConfirmMode, confirmMode),
		active: map[uuid.UUID]*run{}, done: newRecent(1000), modes: newRecent(1000), files: &files{root: filepath.Join(state, "files"), api: d.api}, plugins: d.plugins.store}
	d.search = d.newKnowledgeSearch()
	return d, nil
}

// repository looks up the repository of a directory. The folder of the assistant is none.
func (d *Daemon) repository(ctx context.Context, dir string) *event.Repository {
	if own, err := assistantDir(d.state); err == nil && dir == own {
		return nil
	}
	return d.git.Get(ctx, dir)
}

// Close releases the state directory of a daemon that is not running.
func (d *Daemon) Close() error {
	var errs []error
	if d.search != nil {
		d.search.close()
	}
	for _, s := range d.stores {
		errs = append(errs, s.flush())
	}
	errs = append(errs, d.spool.Close())
	d.lock.release()
	return errors.Join(errs...)
}

func (d *Daemon) report(err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	msg := ""
	if err != nil {
		msg = redact.Cut(err.Error(), 300)
	}
	if msg != d.lastError && msg != "" {
		d.log.Warn("cannot reach the server; events are kept on disk", "error", msg)
	} else if msg == "" && d.lastError != "" {
		d.log.Info("the server answers again")
	}
	d.lastError = msg
}

// findAMC locates the command that hooks of managed runs call.
func (d *Daemon) findAMC() (string, error) {
	if d.cfg.AMCPath != "" {
		return d.cfg.AMCPath, nil
	}
	name := "amc"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if self, err := os.Executable(); err == nil {
		if p := filepath.Join(filepath.Dir(self), name); fileExists(p) {
			return p, nil
		}
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return "", errors.New("the amc command was not found; set amc_path in the collector configuration")
	}
	return filepath.Abs(p)
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// Run works until ctx ends, then stops managed runs, tries to deliver what is left and
// closes the state directory.
func (d *Daemon) Run(ctx context.Context) error {
	defer d.Close()
	ctx, d.stop = context.WithCancel(ctx)
	defer d.stop()
	l, path, err := d.listen()
	if err != nil {
		return fmt.Errorf("local socket: %w", err)
	}
	d.runner.socket = path
	defer os.Remove(path)
	d.preparePlugins() // before the first event, so that no secret of a plugin gets out
	d.runner.recover(ctx)
	d.scanPlugins() // after the runs of before, which can still use an old version
	d.repairKnowledge()
	go func() {
		for d.runner.cleanFiles(); sleep(ctx, 24*time.Hour); {
			d.runner.cleanFiles()
		}
	}()

	// Two groups: sources stop first, then managed runs, then delivery.
	sources, stopSources := context.WithCancel(context.Background())
	delivery, stopDelivery := context.WithCancel(context.Background())
	defer stopSources()
	defer stopDelivery()
	var src, del sync.WaitGroup
	local := &http.Server{Handler: d.handler(), ReadHeaderTimeout: 5 * time.Second, ErrorLog: slog.NewLogLogger(d.log.Handler(), slog.LevelDebug)}
	served := make(chan error, 1)
	go func() { served <- local.Serve(l) }()

	src.Go(func() { d.every(sources, or(d.opt.InboxPoll, 3*time.Second), func() { d.drainInbox(sources) }) })
	del.Go(func() {
		d.every(delivery, time.Second, func() {
			for id, s := range d.stores {
				if err := s.flush(); err != nil {
					d.log.Error("cannot store adapter state", "provider", id, "error", err)
				}
			}
		})
	})
	for _, id := range d.order {
		if w, ok := d.adapters[id].(contracts.Watcher); ok {
			src.Go(func() { d.watch(sources, id, w) })
		}
	}
	src.Go(func() { d.every(sources, planEvery, func() { d.readPlans(sources) }) })
	registered := make(chan struct{})
	del.Go(func() {
		if d.register(delivery) {
			close(registered)
			d.sender.run(delivery)
		}
	})
	afterRegister := func(ctx context.Context, f func()) func() {
		return func() {
			select {
			case <-ctx.Done():
			case <-registered:
				f()
			}
		}
	}
	src.Go(afterRegister(sources, func() {
		d.every(sources, or(d.opt.Heartbeat, 10*time.Second), func() { d.heartbeat(sources) })
	}))
	src.Go(afterRegister(sources, func() { d.commands(sources) }))
	d.log.Info("collector started", "version", Version, "machine", d.cfg.MachineID, "server", d.cfg.ServerURL,
		"providers", d.order, "execution", d.cfg.Execution.Enabled, "socket", path)

	select {
	case <-ctx.Done():
	case err = <-served:
		d.log.Error("the local socket failed", "error", err)
	}
	d.log.Info("collector is stopping")
	stopSources()
	src.Wait()
	// A countdown ends at once; a command that has begun is short.
	d.power.work.Wait()
	d.search.close()        // before the next line, so that no question waits for the index
	d.knowledge.work.Wait() // a change ends whole or not at all
	d.plugins.work.Wait()
	d.runner.close() // the socket is still open for the last hooks of the runs
	shut, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if local.Shutdown(shut) != nil {
		local.Close()
	}
	stopDelivery()
	del.Wait()
	select {
	case <-registered:
		last, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if ferr := d.sender.flush(last); ferr != nil {
			d.log.Info("undelivered events stay on disk", "events", d.spool.Stats().Events)
		}
	default:
	}
	return err
}

func (d *Daemon) every(ctx context.Context, t time.Duration, f func()) {
	for {
		f()
		if !sleep(ctx, t) {
			return
		}
	}
}

func (d *Daemon) watch(ctx context.Context, id string, w contracts.Watcher) {
	retry := backoff{min: time.Second, max: time.Minute}
	for {
		began := time.Now()
		err := w.Watch(ctx, d.env, d.stores[id], d.pipe.emitSlow)
		if ctx.Err() != nil || err == nil {
			return
		}
		d.log.Error("a watcher stopped; it starts again", "provider", id, "error", err)
		if time.Since(began) > time.Minute {
			retry.reset()
		}
		if !sleep(ctx, retry.next()) {
			return
		}
	}
}

func (d *Daemon) register(ctx context.Context) bool {
	host, _ := os.Hostname()
	in := map[string]any{"machine_id": d.cfg.MachineID, "hostname": host, "os": runtime.GOOS, "arch": runtime.GOARCH, "version": Version}
	retry := backoff{min: 500 * time.Millisecond, max: 30 * time.Second}
	for {
		err := d.api.call(ctx, 15*time.Second, http.MethodPost, "/register", in, nil)
		if err == nil {
			d.report(nil)
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		d.report(fmt.Errorf("register: %w", err))
		if !sleep(ctx, retry.next()) {
			return false
		}
	}
}

// Health is the CollectorHealth schema.
type Health struct {
	QueuedEvents      int64    `json:"queued_events"`
	QueuedBytes       int64    `json:"queued_bytes"`
	DroppedEvents     int64    `json:"dropped_events"`
	SentEvents        int64    `json:"sent_events"`
	RSSBytes          int64    `json:"rss_bytes,omitempty"`
	UptimeSec         int64    `json:"uptime_sec"`
	RunningExecutions int      `json:"running_executions"`
	MaxExecutions     int      `json:"max_executions"`
	ExecutionEnabled  bool     `json:"execution_enabled"`
	AllowedRoots      []string `json:"allowed_roots"`
	Capture           string   `json:"capture"`
	LastError         string   `json:"last_error,omitempty"`
	// AppDir is the source of Mission Control, if it is on this machine.
	AppDir string       `json:"app_dir,omitempty"`
	Update *ipc.Update  `json:"update,omitempty"`
	Source *sourceState `json:"source,omitempty"`
	// PlanUsage has the providers that can report the limits of their plan.
	PlanUsage []planUsage `json:"plan_usage,omitempty"`
	// Power is absent in collectors that are too old for power actions.
	Power *PowerHealth `json:"power,omitempty"`
	// Plugins is what the last look at the plugin folder found.
	Plugins *plugin.Folder `json:"plugin_folder,omitempty"`
}

type providerState struct {
	Descriptor contracts.Descriptor `json:"descriptor"`
	Status     contracts.Status     `json:"status"`
}

// Heartbeat is the Heartbeat schema.
type Heartbeat struct {
	Version   string          `json:"version"`
	Health    Health          `json:"health"`
	Providers []providerState `json:"providers"`
	// LiveSessions is absent when no provider could list its sessions.
	LiveSessions []uuid.UUID `json:"live_sessions,omitempty"`
}

// MarshalJSON keeps an empty list that is known to be empty.
func (h Heartbeat) MarshalJSON() ([]byte, error) {
	type plain Heartbeat
	if h.LiveSessions == nil {
		return json.Marshal(plain(h))
	}
	return json.Marshal(struct {
		plain
		LiveSessions []uuid.UUID `json:"live_sessions"`
	}{plain(h), h.LiveSessions})
}

// Status describes the collector, for the heartbeat and for "status".
func (d *Daemon) Status(ctx context.Context) Heartbeat {
	st, rules := d.spool.Stats(), d.runner.rules()
	home := ipc.AppHome()
	src := d.source(ctx, home, false)
	d.mu.Lock()
	if time.Since(d.rssAt) > time.Minute {
		d.rss, d.rssAt = rssBytes(), time.Now()
	}
	h := Heartbeat{Version: Version, Providers: []providerState{}, Health: Health{
		QueuedEvents: st.Events, QueuedBytes: st.Bytes, DroppedEvents: st.Dropped + d.sender.discarded.Load(),
		SentEvents: d.sender.sent.Load(), RSSBytes: d.rss, UptimeSec: int64(time.Since(d.started).Seconds()),
		RunningExecutions: d.runner.running(), MaxExecutions: rules.MaxConcurrent,
		ExecutionEnabled: rules.Enabled, AllowedRoots: append([]string{}, rules.AllowedRoots...),
		Capture: d.cfg.Capture, LastError: d.lastError, AppDir: home, Update: ipc.ReadUpdate(d.state), Source: src, PlanUsage: d.planUsage(),
		Power: d.powerHealth(), Plugins: d.inFolder,
	}}
	d.mu.Unlock()
	for _, id := range d.order {
		a := d.adapters[id]
		sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		h.Providers = append(h.Providers, providerState{a.Descriptor(), a.Status(sctx)})
		cancel()
		if l, ok := a.(contracts.SessionLister); ok {
			if ids, ok := l.LiveSessions(); ok {
				if h.LiveSessions == nil {
					h.LiveSessions = []uuid.UUID{}
				}
				for _, s := range ids {
					h.LiveSessions = append(h.LiveSessions, event.SessionID(id, d.cfg.MachineID, s))
				}
			}
		}
	}
	if h.LiveSessions != nil {
		for _, s := range d.runner.sessions() {
			if !slices.Contains(h.LiveSessions, s) {
				h.LiveSessions = append(h.LiveSessions, s)
			}
		}
	}
	return h
}

func (d *Daemon) heartbeat(ctx context.Context) {
	if err := d.api.call(ctx, 10*time.Second, http.MethodPost, "/heartbeat", d.Status(ctx), nil); err != nil && ctx.Err() == nil {
		d.log.Debug("heartbeat failed", "error", err)
	}
}

type command struct {
	ID          uuid.UUID           `json:"id"`
	Type        string              `json:"type"`
	ExecutionID uuid.UUID           `json:"execution_id"`
	Spec        *contracts.ExecSpec `json:"spec"`
	Language    string              `json:"language"`
	Directory   string              `json:"directory"`
	Page        string              `json:"page"`
	Message     *contracts.Message  `json:"message"`
	Source      *uuid.UUID          `json:"source"` // what the person agreed to install
	// Change is the new mode of permission_mode. The command has the same ID.
	Change *contracts.ModeChange `json:"change"`
	// For power. A missing delay is not zero.
	Action    string      `json:"action"`
	Knowledge *kb.Request `json:"knowledge"`
	DelayMS   *int64      `json:"delay_ms"`
	// Plugin can hold secrets. It is never logged or stored.
	Plugin   *plugin.Command `json:"plugin"`
	received time.Time       // by the wall clock
}

func (d *Daemon) commands(ctx context.Context) {
	wait := or(d.opt.CommandWait, 25*time.Second)
	retry := backoff{min: 500 * time.Millisecond, max: 30 * time.Second}
	path := fmt.Sprintf("/commands?wait=%d", int(wait.Seconds()))
	for ctx.Err() == nil {
		var res struct {
			Commands []command `json:"commands"`
		}
		began := time.Now()
		if err := d.api.call(ctx, wait+15*time.Second, http.MethodGet, path, nil, &res); err != nil {
			if !sleep(ctx, retry.next()) {
				return
			}
			continue
		}
		retry.reset()
		received := d.power.wall()
		waiting := len(res.Commands) > 0
		for _, c := range res.Commands {
			c.received = received
			if !d.command(ctx, c) {
				waiting = false
			}
		}
		if waiting {
			sleep(ctx, queuedPause) // the server gives them at once until they are answered
		}
		if len(res.Commands) == 0 && time.Since(began) < 100*time.Millisecond {
			sleep(ctx, 100*time.Millisecond) // a server that does not hold the request
		}
	}
}

// queuedPause is the time between polls that bring only what waits already.
const queuedPause = 250 * time.Millisecond

// command carries a command out. queued says that it waits already and nothing was done.
func (d *Daemon) command(ctx context.Context, c command) (queued bool) {
	if !validID(c.ID) {
		return false
	}
	switch c.Type {
	case "run":
		if c.Spec == nil {
			d.ack(ctx, c, errors.New("the command has no spec"))
			return false
		}
		if validID(c.ExecutionID) && c.Spec.ExecutionID != c.ExecutionID {
			d.ack(ctx, c, errors.New("the command and its spec name different executions"))
			return false
		}
		x, err := d.runner.admit(*c.Spec)
		if errors.Is(err, errKnown) {
			d.ack(ctx, c, nil) // sent again because the first answer was lost
			return false
		}
		if err != nil {
			d.log.Warn("a run was refused", "execution", c.Spec.ExecutionID, "reason", err)
			d.ack(ctx, c, err)
			return false
		}
		if !d.ack(ctx, c, nil) {
			// Without the acknowledgement the server may give the run away again.
			d.runner.drop(x, false)
			return false
		}
		go d.runner.launch(x)
	case "cancel":
		if d.runner.cancel(c.ExecutionID) {
			d.ack(ctx, c, nil)
		} else {
			d.ack(ctx, c, errors.New("this run is not active on this machine"))
		}
	case "message":
		if c.Message == nil || !validID(c.Message.ID) {
			d.ack(ctx, c, errors.New("the command has no message"))
			return false
		}
		if err := d.runner.message(c.ExecutionID, *c.Message, func(err error) { d.ack(ctx, c, err) }); errors.Is(err, errQueued) {
			return true
		} else if errors.Is(err, errKnown) {
			d.ack(ctx, c, nil) // sent again because the first answer was lost
		} else if err != nil {
			d.ack(ctx, c, err)
		}
	case "permission_mode":
		if c.Change == nil || c.Change.ID != c.ID {
			d.ack(ctx, c, errors.New("the command has no change of its own ID"))
			return false
		}
		if err := d.runner.setMode(c.ExecutionID, *c.Change, func(err error) { d.ack(ctx, c, err) }); errors.Is(err, errQueued) {
			return true
		} else if errors.Is(err, errKnown) {
			d.ack(ctx, c, nil) // sent again because the first answer was lost
		} else if err != nil {
			d.log.Warn("a permission mode was refused", "execution", c.ExecutionID, "reason", err)
			d.ack(ctx, c, err)
		}
	case "choose_directory":
		go d.chooseDirectory(ctx, c)
	case "scan_directory":
		go d.scan(ctx, c)
	case "update":
		go d.update(ctx, c)
	case "power":
		d.startPower(ctx, c)
	case "knowledge":
		d.startKnowledge(ctx, c)
	case "plugin":
		d.startPlugin(ctx, c)
	case "capture_page":
		go d.capturePage(ctx, c)
	default:
		d.ack(ctx, c, fmt.Errorf("unknown command type %q", c.Type))
	}
	return false
}

// ack answers a command. It tries again for less than the 60 seconds of the lease.
func (d *Daemon) ack(ctx context.Context, c command, refused error) bool {
	in := map[string]any{"accepted": refused == nil}
	if refused != nil {
		in["reason"] = refused.Error()
	}
	return d.answer(ctx, c, in)
}

// importHistory asks every adapter that can for its old sessions.
func (d *Daemon) importHistory(ctx context.Context, age time.Duration) error {
	since := time.Now().Add(-age)
	var errs []error
	for _, id := range d.order {
		if im, ok := d.adapters[id].(contracts.HistoryImporter); ok {
			if err := im.Import(ctx, d.env, since, d.pipe.emitSlow); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", id, err))
			}
		}
	}
	return errors.Join(errs...)
}

// ImportOnce imports without a running collector. The events wait in the spool; it
// tries to send them at once.
func (d *Daemon) ImportOnce(ctx context.Context, age time.Duration) (queued int64, err error) {
	defer d.Close()
	try, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	online := d.register(try)
	done := make(chan struct{})
	sctx, stop := context.WithCancel(ctx)
	go func() {
		defer close(done)
		if online {
			d.sender.run(sctx)
		}
	}()
	err = d.importHistory(ctx, age)
	stop()
	<-done
	if online && err == nil {
		last, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		_ = d.sender.flush(last)
	}
	return d.spool.Stats().Events, err
}
