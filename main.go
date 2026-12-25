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
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sobafuchs/sandy/internal"
)

func main() {
	cfg, err := sandy.ParseArgs(os.Args[1:])
	if errors.Is(err, sandy.ErrHelp) {
		fmt.Println(sandy.Usage)
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		fmt.Fprintln(os.Stderr, sandy.Usage)
		os.Exit(2)
	}

	host := osHost{}
	if runtime.GOOS == "darwin" && os.Getenv("_SANDY_SANDBOXED") != "1" {
		err = runSandboxed(host, cfg)
	} else {
		engine, engineErr := newSDKEngine(host)
		if engineErr != nil {
			err = engineErr
		} else {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
			defer stop()
			err = sandy.Execute(ctx, cfg, host, engine)
		}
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

// runSandboxed claims the bridge port, creates the read-blocking canaries, then
// re-executes sandy under sandbox-exec on macOS. The parent stays unprofiled so
// it can clean up the canary folder after the child exits.
func runSandboxed(host sandy.Host, cfg sandy.Config) error {
	sandboxExec, err := exec.LookPath("sandbox-exec")
	if err != nil {
		return errors.New("sandbox-exec not found, can't keep .env files out of the VM")
	}
	assetsDir, err := sandy.AssetsDir(host)
	if err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	cacheDir, err := sandy.CacheDir(host)
	if err != nil {
		return err
	}
	bridgeRoot := filepath.Join(cacheDir, "plannotator-browser")
	opencodePortCheck := 0
	if cfg.Agent == sandy.AgentOpencode {
		opencodePortCheck = sandy.OpencodeGuestPort
	}
	claim, err := sandy.ClaimPort(host, bridgeRoot, opencodePortCheck)
	if err != nil {
		return err
	}
	defer claim.Cleanup(host)

	argv := []string{sandboxExec, "-f", filepath.Join(assetsDir, "deny-secrets.sb"), executable}
	argv = append(argv, os.Args[1:]...)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(),
		"_SANDY_SANDBOXED=1",
		"_SANDY_CLAIM_PORT="+strconv.Itoa(claim.Port),
		"_SANDY_CLAIM_OPENCODE_PORT="+strconv.Itoa(claim.OpencodePort),
		"_SANDY_BRIDGE_ROOT="+claim.BridgeRoot,
		"_SANDY_BRIDGE_DIR="+claim.BridgeDir,
		"_SANDY_PID_FILE="+claim.PIDFile,
	)
	if err := cmd.Start(); err != nil {
		return err
	}

	sigCh := make(chan os.Signal, 4)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigCh)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for {
		select {
		case sig := <-sigCh:
			_ = cmd.Process.Signal(sig)
		case err := <-done:
			return err
		}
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
	cmd := browserCommand(url)
	if cmd == nil {
		fmt.Printf("Plannotator: %s\n", url)
		return
	}
	if err := cmd.Start(); err != nil {
		fmt.Printf("Plannotator: %s\n", url)
		return
	}
	go func() {
		if err := cmd.Wait(); err != nil {
			fmt.Printf("Plannotator: %s\n", url)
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
