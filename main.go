package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sobafuchs/sandy/internal"
)

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Printf("sandy version %s\n", currentVersion())
		return
	}
	host := osHost{}
	cfg, err := sandy.ResolveArgs(host, os.Args[1:])
	if errors.Is(err, sandy.ErrHelp) {
		fmt.Println(sandy.Usage)
		return
	}
	if errors.Is(err, sandy.ErrClean) {
		host := osHost{}
		// Clean must work without a runtime: an engine that cannot be
		// built (or resolves no runtime) still cleans stale claims.
		var engine sandy.Engine
		if sdkEngine, engineErr := newSDKEngine(host); engineErr == nil {
			engine = sdkEngine
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer stop()
		if cleanErr := sandy.Clean(ctx, host, engine); cleanErr != nil {
			fmt.Fprintln(os.Stderr, "error:", cleanErr)
			os.Exit(1)
		}
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		fmt.Fprintln(os.Stderr, sandy.Usage)
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if cfg.Doctor {
		var engine sandy.Engine
		if doctorEngine, engineErr := newSDKEngineForDoctor(host); engineErr == nil {
			engine = doctorEngine
		}
		err = sandy.RunDoctor(ctx, host, engine)
	} else if engine, engineErr := newSDKEngine(host); engineErr != nil {
		err = engineErr
	} else {
		err = sandy.Execute(ctx, cfg, host, engine)
	}

	if err != nil {
		var exitErr *sandy.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.Code)
		}
		var commandErr *exec.ExitError
		if errors.As(err, &commandErr) {
			if commandErr.ExitCode() >= 0 {
				os.Exit(commandErr.ExitCode())
			}
			if status, ok := commandErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
				os.Exit(128 + int(status.Signal()))
			}
			os.Exit(1)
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

func (osHost) PrintfErr(format string, args ...any) { fmt.Fprintf(os.Stderr, format, args...) }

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

func (osHost) OutputWithInput(ctx context.Context, c sandy.Cmd, stdin []byte) ([]byte, []byte, error) {
	cmd := command(ctx, c)
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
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

func (osHost) OpenURL(label, url string) {
	cmd := browserCommand(url)
	if cmd == nil {
		fmt.Printf("%s: %s\n", label, url)
		return
	}
	if err := cmd.Start(); err != nil {
		fmt.Printf("%s: %s\n", label, url)
		return
	}
	go func() {
		if err := cmd.Wait(); err != nil {
			fmt.Printf("%s: %s\n", label, url)
		}
	}()
}

func browserCommand(url string) *exec.Cmd {
	if browser := strings.TrimSpace(os.Getenv("BROWSER")); browser != "" {
		for _, candidate := range strings.Split(browser, ":") {
			candidate = strings.TrimSpace(candidate)
			if candidate == "" {
				continue
			}
			parts := strings.Fields(candidate)
			if len(parts) == 0 {
				continue
			}
			path, err := exec.LookPath(parts[0])
			if err != nil {
				continue
			}
			args := append(parts[1:], url)
			return exec.Command(path, args...)
		}
	}
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return nil
	}
	openers := []string{"xdg-open", "open"}
	if runtime.GOOS == "darwin" {
		openers = []string{"open", "xdg-open"}
	}
	for _, opener := range openers {
		if path, err := exec.LookPath(opener); err == nil {
			return exec.Command(path, url)
		}
	}
	return nil
}

func (osHost) Sleep(d time.Duration) { time.Sleep(d) }

func (osHost) Platform() (string, string) { return runtime.GOOS, runtime.GOARCH }

func (osHost) KVM() (bool, bool) {
	f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0)
	if err != nil {
		if _, statErr := os.Stat("/dev/kvm"); statErr == nil {
			return true, false
		}
		return false, false
	}
	_ = f.Close()
	return true, true
}
