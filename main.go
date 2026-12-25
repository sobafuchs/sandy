package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"sandy/internal/sandy"
)

func main() {
	cfg, err := sandy.ParseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	if err := sandy.Execute(ctx, cfg, osHost{}); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.ExitCode())
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// osHost fulfills sandy.Host with the operating system.
type osHost struct{}

func (osHost) Getenv(key string) string { return os.Getenv(key) }

func (osHost) HomeDir() (string, error) { return os.UserHomeDir() }

func (osHost) LookPath(file string) (string, error) { return exec.LookPath(file) }

func (osHost) ReadFile(path string) ([]byte, error) { return os.ReadFile(path) }

func (osHost) WriteFile(path string, data []byte, perm fs.FileMode) error {
	return os.WriteFile(path, data, perm)
}

func (osHost) MkdirAll(path string, perm fs.FileMode) error { return os.MkdirAll(path, perm) }

func (osHost) RemoveAll(path string) error { return os.RemoveAll(path) }

func (osHost) ReadDir(path string) ([]fs.DirEntry, error) { return os.ReadDir(path) }

func (osHost) Link(oldname, newname string) error { return os.Link(oldname, newname) }

func (osHost) Stat(path string) (fs.FileInfo, error) { return os.Stat(path) }

func (osHost) Printf(format string, args ...any) { fmt.Printf(format, args...) }

func (osHost) Run(ctx context.Context, c sandy.Cmd) error {
	cmd := command(ctx, c)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func (osHost) RunNoInput(ctx context.Context, c sandy.Cmd) error {
	cmd := command(ctx, c)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func (osHost) Output(ctx context.Context, c sandy.Cmd) (string, error) {
	out, err := command(ctx, c).Output()
	return string(out), err
}

func (osHost) CombinedOutput(ctx context.Context, c sandy.Cmd) (string, error) {
	out, err := command(ctx, c).CombinedOutput()
	return string(out), err
}

func command(ctx context.Context, c sandy.Cmd) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.Path, c.Args...)
	if len(c.Env) > 0 {
		cmd.Env = append(os.Environ(), c.Env...)
	}
	return cmd
}

func (osHost) PortInUse(port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 200*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func (osHost) ProcessAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func (osHost) OpenURL(url string) {
	var opener string
	if _, err := exec.LookPath("open"); err == nil {
		opener = "open"
	} else if _, err := exec.LookPath("xdg-open"); err == nil {
		opener = "xdg-open"
	}
	if opener == "" {
		return
	}
	cmd := exec.Command(opener, url)
	if err := cmd.Start(); err == nil {
		go func() { _ = cmd.Wait() }()
	}
}

func (osHost) Sleep(d time.Duration) { time.Sleep(d) }
