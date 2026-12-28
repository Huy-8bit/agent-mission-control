package collector

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"missioncontrol/internal/redact"
)

// The power actions. There is no way back from here: nobody can wake the machine remotely.
const (
	PowerSleep    = "sleep"
	PowerShutdown = "shutdown"
	PowerRestart  = "restart"
)

// Why a machine offers no power actions.
const (
	PowerUnsupported = "unsupported"
	PowerDisabled    = "disabled"
)

// The server and its clients know these texts.
var (
	ErrPowerNotAllowed = errors.New("macOS did not allow it. On that computer open System Settings > Privacy & Security > Automation and allow System Events for the program that started the collector.")
	ErrPowerNoAnswer   = errors.New("The computer did not answer the permission question in time. Answer it on that computer, then try again.")
	ErrPowerLate       = errors.New("The time for this action was over, so nothing was done.")

	errPowerUnsupported = errors.New("This machine cannot do that.")
	errPowerDisabled    = errors.New("The owner of this machine switched power actions off.")
	errPowerBusy        = errors.New("Another power action is on its way for this machine.")
)

const (
	powerMaxDelay = 60 * time.Second
	powerCheck    = 20 * time.Second // for the permission question of the system
	powerBegin    = 5 * time.Second
	powerLate     = 15 * time.Second // after the countdown the action is too old
	powerEarly    = 2 * time.Second  // more than this before its end, a clock was changed
	powerDo       = 10 * time.Second
	powerReport   = 5 * time.Minute
	powerLastWord = 3 * time.Second // for the result, once the collector stops
)

// PowerSystem carries out power actions. Only the "run" command gives the real one to a
// daemon; without one the daemon refuses them all.
type PowerSystem interface {
	// Actions are the ones that this system supports.
	Actions() []string
	// Check finds out whether the action is permitted, without doing it. It may make the
	// system ask the person at the machine.
	Check(ctx context.Context, action string) error
	Do(ctx context.Context, action string) error
}

// PowerConfig is the local choice about power actions. The server cannot change it.
type PowerConfig struct {
	Disabled bool `json:"disabled"`
}

// PowerHealth says what the server may ask for.
type PowerHealth struct {
	Actions []string `json:"actions"`
	Reason  string   `json:"reason"` // empty, unsupported or disabled
}

type powerState struct {
	work  sync.WaitGroup
	seen  *recent          // only the command loop uses it
	wall  func() time.Time // without the monotonic clock, which stands still while the machine sleeps
	begin time.Duration
	limit time.Duration // of the command itself

	mu    sync.Mutex
	drop  context.CancelFunc // ends the countdown that runs now
	doing bool
}

// take makes room for a new action. The server has one open request at a time, so a
// countdown that still runs here was cancelled there. What has begun is not replaced.
func (p *powerState) take(drop context.CancelFunc) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.doing {
		return false
	}
	if p.drop != nil {
		p.drop()
	}
	p.drop = drop
	return true
}

// start is the last step before the action. A dropped one does not get past it.
func (p *powerState) start(ctx context.Context) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil || p.doing {
		return false
	}
	p.doing = true
	return true
}

func (p *powerState) done() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.doing = false
}

func newPowerState() *powerState {
	return &powerState{seen: newRecent(1000), wall: func() time.Time { return time.Now().Round(0) }, begin: powerBegin, limit: powerDo}
}

func (d *Daemon) powerHealth() *PowerHealth {
	h := &PowerHealth{Actions: []string{}}
	if d.opt.Power != nil {
		for _, a := range d.opt.Power.Actions() {
			if a == PowerSleep || a == PowerShutdown || a == PowerRestart {
				h.Actions = append(h.Actions, a)
			}
		}
	}
	if len(h.Actions) == 0 {
		h.Reason = PowerUnsupported
	} else if d.cfg.Power.Disabled {
		h.Actions, h.Reason = []string{}, PowerDisabled
	}
	return h
}

// startPower takes a power command. It runs at most once: a repeated ID is ignored, and
// nothing about it is stored, so it cannot outlive this process.
func (d *Daemon) startPower(ctx context.Context, c command) {
	if d.power.seen.has(c.ID) {
		d.log.Warn("a power command came again and is ignored", "command", c.ID)
		return
	}
	d.power.seen.add(c.ID)
	pctx, drop := context.WithCancel(ctx)
	err := d.admitPower(c)
	if err == nil && !d.power.take(drop) {
		err = errPowerBusy
	}
	if err != nil {
		drop()
		d.log.Warn("a power action was refused", "action", redact.Cut(c.Action, 40), "reason", err)
		d.power.work.Go(func() { d.ack(ctx, c, err) })
		return
	}
	d.power.work.Go(func() {
		defer drop()
		report, err := d.runPower(pctx, c)
		if report {
			d.powerResult(ctx, c, err)
		}
	})
}

func (d *Daemon) admitPower(c command) error {
	h := d.powerHealth()
	switch {
	case h.Reason == PowerDisabled:
		return errPowerDisabled
	case !slices.Contains(h.Actions, c.Action):
		return errPowerUnsupported
	case c.DelayMS == nil || *c.DelayMS < 0 || *c.DelayMS > powerMaxDelay.Milliseconds():
		return ErrPowerLate
	}
	return nil
}

// runPower waits for the end of the countdown and asks the server once more. Whatever is
// unclear on the way means that nothing is done. report says that the server needs a result.
func (d *Daemon) runPower(ctx context.Context, c command) (report bool, err error) {
	log := d.log.With("action", c.Action, "command", c.ID)
	delay := time.Duration(*c.DelayMS) * time.Millisecond
	began := time.Now()
	elapsed := func() time.Duration { return d.power.wall().Sub(c.received) }
	onTime := func() bool { e := elapsed(); return e >= delay-powerEarly && e <= delay+powerLate }

	// The person may have to answer a question of the system. That has to end before the
	// countdown does.
	cctx, cancel := context.WithTimeout(ctx, min(powerCheck, (delay-elapsed())*3/4))
	err = d.opt.Power.Check(cctx, c.Action)
	cancel()
	if ctx.Err() != nil {
		return false, nil
	}
	if elapsed() > delay+powerLate {
		err = ErrPowerLate // the machine slept
	}
	if err != nil {
		err = powerError(err)
		log.Warn("a power action is not possible", "reason", err)
		d.ack(ctx, c, err)
		return false, nil
	}
	actx, cancel := context.WithTimeout(ctx, max(delay-elapsed(), 0)+powerBegin)
	ok := d.ack(actx, c, nil)
	cancel()
	if !ok {
		return false, nil
	}
	log.Info("a power action was requested", "in", (delay - elapsed()).Round(time.Second))

	// Either clock may end the wait: the wall clock can be set back.
	for {
		left := delay - max(elapsed(), time.Since(began))
		if left <= 0 {
			break
		}
		if !sleep(ctx, min(left, time.Second)) {
			log.Info("the power action is dropped: the collector stops or a new one came")
			return false, nil
		}
	}
	if !onTime() {
		log.Warn("a power action was too late")
		return true, ErrPowerLate
	}
	var res struct {
		Go bool `json:"go"`
	}
	asked := d.power.wall()
	err = d.api.call(ctx, d.power.begin, http.MethodPost, "/power/"+c.ID.String()+"/begin", nil, &res) // never again
	if statusCode(err)/100 == 4 {
		log.Info("the server called the power action off", "reason", err)
		return false, nil
	}
	if err != nil || !res.Go || d.power.wall().Sub(asked) > d.power.begin || !onTime() || !d.power.start(ctx) {
		log.Warn("a power action got no clear yes in time", "error", err)
		return true, ErrPowerLate
	}
	defer d.power.done()
	log.Warn("the power action starts now")
	// A shutdown also stops this process. That must not break off the command.
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), d.power.limit)
	defer cancel()
	err = d.opt.Power.Do(dctx, c.Action)
	if powerUnclear(err) {
		// Without a result the server shows the outcome as unknown, which it is.
		log.Error("it is not known whether the system carries the power action out", "error", err)
		return false, nil
	}
	if err != nil {
		err = powerError(err)
		log.Error("the power action failed", "error", err)
	}
	return true, err
}

// powerResult reports the end. After a sleep this can be when the machine is awake again.
func (d *Daemon) powerResult(ctx context.Context, c command, failed error) {
	in := map[string]any{"ok": failed == nil}
	if failed != nil {
		in["error"] = failed.Error()
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), powerReport)
	defer cancel()
	defer context.AfterFunc(ctx, func() { time.AfterFunc(powerLastWord, cancel) })()
	retry := backoff{min: 200 * time.Millisecond, max: 10 * time.Second}
	for {
		err := d.api.call(rctx, 10*time.Second, http.MethodPost, "/power/"+c.ID.String()+"/result", in, nil)
		if err == nil {
			return
		}
		if code := statusCode(err); code/100 == 4 && code != http.StatusTooManyRequests || !sleep(rctx, retry.next()) {
			d.log.Warn("the result of a power action could not be reported", "command", c.ID, "error", err)
			return
		}
	}
}

// powerUnclear says that a command ended without an answer of the system. It may have been
// passed on before: a program that is stopped does not take its request back, and a shutdown
// that has begun can end the program itself.
func powerUnclear(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, exec.ErrWaitDelay) || bySignal(err)
}

func bySignal(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == -1
}

// powerError gives one of the fixed texts. A timeout is one of the check.
func powerError(err error) error {
	switch {
	case errors.Is(err, ErrPowerNotAllowed), errors.Is(err, ErrPowerNoAnswer), errors.Is(err, ErrPowerLate):
		return err
	case errors.Is(err, context.DeadlineExceeded):
		return ErrPowerNoAnswer
	}
	return fmt.Errorf("The system refused the command: %s", redact.Cut(strings.Join(strings.Fields(err.Error()), " "), 200))
}

// SystemPower is the real one of this computer, or nil if there is none. Never use it in a test.
func SystemPower() PowerSystem {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return macPower{}
}

type macPower struct{}

func (macPower) Actions() []string { return []string{PowerSleep, PowerShutdown, PowerRestart} }

func (macPower) Check(ctx context.Context, action string) error {
	argv := macPowerCheck(action)
	if argv == nil {
		return nil
	}
	return macPowerRun(ctx, argv)
}

func (macPower) Do(ctx context.Context, action string) error {
	argv := macPowerCommand(action)
	if argv == nil {
		return errors.New("unknown action")
	}
	return macPowerRun(ctx, argv)
}

// macPowerCommand needs no root. An app with unsaved work can stop a shutdown; it is not forced.
func macPowerCommand(action string) []string {
	switch action {
	case PowerSleep:
		return []string{"/usr/bin/pmset", "sleepnow"}
	case PowerShutdown:
		return []string{"/usr/bin/osascript", "-e", `tell application "System Events" to shut down`}
	case PowerRestart:
		return []string{"/usr/bin/osascript", "-e", `tell application "System Events" to restart`}
	}
	return nil
}

// macPowerCheck needs the same permission as the command: macOS grants Automation for a pair
// of programs, not for one event. Counting is done by System Events itself, so an event is
// really sent; AppleScript answers some other questions, such as "is running", on its own.
// Sleep needs no permission.
func macPowerCheck(action string) []string {
	if action != PowerShutdown && action != PowerRestart {
		return nil
	}
	return []string{"/usr/bin/osascript", "-e", `tell application "System Events" to count processes`}
}

func macPowerRun(ctx context.Context, argv []string) error {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	var msg bytes.Buffer
	cmd.Stderr = &msg
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return macPowerError(err, msg.String())
}

// macPowerError reads the number of the error, because its text is in the language of the system.
func macPowerError(err error, stderr string) error {
	switch {
	case err == nil:
		return nil
	case strings.Contains(stderr, "(-1743)"):
		return ErrPowerNotAllowed
	case strings.Contains(stderr, "(-1712)"): // the Apple event timed out
		return context.DeadlineExceeded
	case bySignal(err):
		return err
	case strings.TrimSpace(stderr) != "":
		return errors.New(stderr)
	}
	return err
}
