package ops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Service starts and stops the server.
type Service interface {
	Active(context.Context) (bool, error)
	Start(context.Context) error
	Stop(context.Context) error
	// Logs returns the last output of the server, to explain a failed start.
	Logs(context.Context) string
}

// Systemd is a systemd unit.
type Systemd struct{ Unit string }

func (s Systemd) ctl(ctx context.Context, args ...string) error {
	out, err := exec.CommandContext(ctx, "systemctl", append(args, s.Unit)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %w: %s", args[0], err, bytes.TrimSpace(out))
	}
	return nil
}

func (s Systemd) Active(ctx context.Context) (bool, error) {
	out, err := exec.CommandContext(ctx, "systemctl", "is-active", s.Unit).Output()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return false, err
	}
	switch strings.TrimSpace(string(out)) {
	case "active", "activating", "reloading":
		return true, nil
	}
	return false, ctx.Err()
}

func (s Systemd) Start(ctx context.Context) error {
	// A unit that crashed too often refuses to start until it is reset.
	exec.CommandContext(ctx, "systemctl", "reset-failed", s.Unit).Run()
	return s.ctl(ctx, "start")
}

func (s Systemd) Stop(ctx context.Context) error { return s.ctl(ctx, "stop") }

func (s Systemd) Logs(ctx context.Context) string {
	out, _ := exec.CommandContext(ctx, "journalctl", "-u", s.Unit, "-n", "15", "--no-pager", "-o", "cat").Output()
	return string(out)
}

// Process runs the server as a child, for machines without systemd. It is only
// used to try a new version out; Active is true only for its own child.
type Process struct {
	Path     string
	Args     []string
	UID, GID int // user to run as; ignored when negative

	cmd  *exec.Cmd
	done chan struct{}
	out  tail
}

func (p *Process) Active(context.Context) (bool, error) {
	if p.cmd == nil {
		return false, nil
	}
	select {
	case <-p.done:
		return false, nil
	default:
		return true, nil
	}
}

func (p *Process) Start(context.Context) error {
	if on, _ := p.Active(nil); on {
		return nil
	}
	p.out.reset()
	cmd := exec.Command(p.Path, p.Args...)
	cmd.Stdout, cmd.Stderr = &p.out, &p.out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // Ctrl+C is ours to handle
	setUser(cmd, p.UID, p.GID)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	p.cmd, p.done = cmd, done
	return nil
}

func (p *Process) Stop(ctx context.Context) error {
	if p.cmd == nil {
		return nil
	}
	p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(20 * time.Second):
		p.cmd.Process.Kill()
		<-p.done
	}
	p.cmd = nil
	return nil
}

func (p *Process) Logs(context.Context) string { return p.out.String() }

func setUser(cmd *exec.Cmd, uid, gid int) {
	if uid < 0 || os.Geteuid() != 0 {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Credential = &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}
}

// tail keeps the end of what is written to it.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if n := len(t.b) - 4096; n > 0 {
		t.b = append([]byte(nil), t.b[n:]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

func (t *tail) reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = nil
}

func withLogs(ctx context.Context, s Service, err error) error {
	if log := strings.TrimSpace(s.Logs(ctx)); log != "" {
		return fmt.Errorf("%w\n%s", err, log)
	}
	return err
}
