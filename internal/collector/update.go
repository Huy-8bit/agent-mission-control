package collector

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"missioncontrol/internal/collector/ipc"
)

var errSourceChanged = errors.New("the source changed after it was shown")

// update starts the installation of the source on this machine. The work is done by a copy
// of the amc command, because this process is replaced on the way.
func (d *Daemon) update(ctx context.Context, c command) {
	err := d.startUpdate(ctx, c)
	if err != nil {
		d.log.Warn("an update was refused", "reason", err)
		if errors.Is(err, errSourceChanged) {
			d.heartbeat(ctx) // first the news, so that the person is shown what is there now
		}
	}
	d.ack(ctx, c, err)
	d.heartbeat(ctx)
}

func (d *Daemon) startUpdate(ctx context.Context, c command) error {
	home := ipc.AppHome()
	if home == "" {
		return errors.New("the source of Mission Control is not on this machine")
	}
	if u := ipc.ReadUpdate(d.state); u != nil {
		if u.ID == c.ID {
			return nil // sent again because the first answer was lost
		}
		if u.State == ipc.UpdateRunning {
			return errors.New("an update is running already")
		}
	}
	if n := d.runner.running(); n > 0 {
		return fmt.Errorf("%d tasks run now", n)
	}
	if c.Source != nil {
		if s := d.source(ctx, home, true); s == nil || s.ID != *c.Source {
			return errSourceChanged
		}
	}
	amc, err := d.findAMC()
	if err != nil {
		return err
	}
	dir := filepath.Join(d.state, "updater")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tool := filepath.Join(dir, filepath.Base(amc))
	if err := copyProgram(amc, tool); err != nil {
		return err
	}
	log, err := os.OpenFile(filepath.Join(dir, "update.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	if err := ipc.WriteUpdate(d.state, ipc.Update{ID: c.ID, State: ipc.UpdateRunning, Step: "start", StartedAt: time.Now().UTC()}); err != nil {
		return err
	}
	cmd := exec.Command(tool, "self-update", "--id", c.ID.String())
	cmd.Dir, cmd.Stdout, cmd.Stderr = home, log, log
	cmd.Env = append(os.Environ(), ipc.EnvHome+"="+home, ipc.EnvStateDir+"="+d.state)
	if d.opt.ConfigPath != "" {
		cmd.Env = append(cmd.Env, ipc.EnvConfig+"="+d.opt.ConfigPath)
	}
	ipc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		now := time.Now().UTC()
		_ = ipc.WriteUpdate(d.state, ipc.Update{ID: c.ID, State: ipc.UpdateFailed, Step: "start", Runs: ipc.RunsOld, Error: err.Error(), StartedAt: now, EndedAt: &now})
		return err
	}
	d.log.Info("an update of the app was started", "id", c.ID)
	go cmd.Wait()
	return nil
}

func copyProgram(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	next := to + ".new"
	out, err := os.OpenFile(next, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(next, to) // never writes into a program that runs
}
