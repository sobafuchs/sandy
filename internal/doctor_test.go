package sandy

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

type doctorFileInfo struct {
	name string
	size int64
	dir  bool
	mode fs.FileMode
}

func (i doctorFileInfo) Name() string       { return i.name }
func (i doctorFileInfo) Size() int64        { return i.size }
func (i doctorFileInfo) Mode() fs.FileMode  { return i.mode }
func (i doctorFileInfo) ModTime() time.Time { return time.Time{} }
func (i doctorFileInfo) IsDir() bool        { return i.dir }
func (i doctorFileInfo) Sys() any           { return nil }

type doctorDirEntry struct {
	name string
	dir  bool
}

func (e doctorDirEntry) Name() string               { return e.name }
func (e doctorDirEntry) IsDir() bool                { return e.dir }
func (e doctorDirEntry) Type() fs.FileMode          { return 0 }
func (e doctorDirEntry) Info() (fs.FileInfo, error) { return nil, nil }

type doctorTestHost struct {
	Host
	env    map[string]string
	home   string
	files  map[string][]byte
	dirs   map[string]bool
	alive  map[int]bool
	goos   string
	goarch string
	kvmPresent,
	kvmAccessible bool
	out    strings.Builder
	errOut strings.Builder
}

func newDoctorTestHost() *doctorTestHost {
	return &doctorTestHost{
		env:           map[string]string{},
		home:          "/home/u",
		files:         map[string][]byte{},
		dirs:          map[string]bool{},
		alive:         map[int]bool{},
		goos:          "linux",
		goarch:        "amd64",
		kvmPresent:    true,
		kvmAccessible: true,
	}
}

func (h *doctorTestHost) Getenv(key string) string { return h.env[key] }
func (h *doctorTestHost) HomeDir() (string, error) { return h.home, nil }

func (h *doctorTestHost) ReadFile(path string) ([]byte, error) {
	if data, ok := h.files[path]; ok {
		return data, nil
	}
	return nil, os.ErrNotExist
}

func (h *doctorTestHost) WriteFile(path string, data []byte, _ fs.FileMode) error {
	h.files[path] = append([]byte(nil), data...)
	return nil
}

func (h *doctorTestHost) MkdirAll(path string, _ fs.FileMode) error {
	h.dirs[path] = true
	return nil
}

func (h *doctorTestHost) RemoveAll(path string) error {
	delete(h.files, path)
	delete(h.dirs, path)
	return nil
}

func (h *doctorTestHost) Stat(path string) (fs.FileInfo, error) {
	if h.dirs[path] {
		return doctorFileInfo{name: filepath.Base(path), dir: true, mode: fs.ModeDir | 0o755}, nil
	}
	if data, ok := h.files[path]; ok {
		return doctorFileInfo{name: filepath.Base(path), size: int64(len(data)), mode: 0o644}, nil
	}
	return nil, os.ErrNotExist
}

func (h *doctorTestHost) ReadDir(path string) ([]fs.DirEntry, error) {
	seen := map[string]bool{}
	var entries []fs.DirEntry
	add := func(name string, isDir bool) {
		if seen[name] {
			return
		}
		seen[name] = true
		entries = append(entries, doctorDirEntry{name: name, dir: isDir})
	}
	consider := func(p string, isDir bool) {
		if filepath.Dir(p) == path {
			add(filepath.Base(p), isDir)
			return
		}
		if rel, err := filepath.Rel(path, p); err == nil && !strings.HasPrefix(rel, "..") {
			if first, _, found := strings.Cut(rel, "/"); found {
				add(first, true)
			}
		}
	}
	for p := range h.dirs {
		consider(p, true)
	}
	for p := range h.files {
		consider(p, false)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	if len(entries) == 0 {
		if _, ok := h.dirs[path]; !ok {
			return nil, os.ErrNotExist
		}
	}
	return entries, nil
}

func (h *doctorTestHost) ProcessAlive(pid int) bool {
	return h.alive[pid] || pid == os.Getpid()
}

func (h *doctorTestHost) Platform() (string, string) { return h.goos, h.goarch }
func (h *doctorTestHost) KVM() (bool, bool)          { return h.kvmPresent, h.kvmAccessible }
func (h *doctorTestHost) Printf(format string, args ...any) {
	fmt.Fprintf(&h.out, format, args...)
}
func (h *doctorTestHost) PrintfErr(format string, args ...any) {
	fmt.Fprintf(&h.errOut, format, args...)
}

type doctorTestEngine struct {
	exists bool
	err    error
}

func (e *doctorTestEngine) EnsureRuntime(context.Context) error { return nil }
func (e *doctorTestEngine) CreateSandbox(context.Context, string, SandboxSpec) (Sandbox, error) {
	return nil, nil
}
func (e *doctorTestEngine) SpawnSandbox(context.Context, string, string, RestoreSpec) (Sandbox, error) {
	return nil, nil
}
func (e *doctorTestEngine) LaunchSandbox(context.Context, string, string, RestoreSpec, []byte, string) (Sandbox, error) {
	return nil, nil
}
func (e *doctorTestEngine) SnapshotExists(context.Context, string) (bool, error) {
	return e.exists, e.err
}
func (e *doctorTestEngine) RemoveSnapshotGroup(context.Context, string) error { return nil }

// Kept for forward compatibility with clean's extended Engine interface.
func (e *doctorTestEngine) RuntimeInstalled() bool { return false }
func (e *doctorTestEngine) ListSandboxNames(context.Context) ([]string, error) {
	return nil, nil
}
func (e *doctorTestEngine) RemoveSandbox(context.Context, string) error { return nil }

// ResolveArgs (last-agent support) relies on non-launch commands parsing with
// an empty Dir so it never consults last-agent history for them.
func TestParseArgsDoctorLeavesDirEmpty(t *testing.T) {
	cfg, err := ParseArgs([]string{"doctor"})
	if err != nil {
		t.Fatalf("ParseArgs(doctor) err = %v", err)
	}
	if !cfg.Doctor {
		t.Fatal("ParseArgs(doctor) did not set Doctor")
	}
	if cfg.Dir != "" || cfg.Agent != "" {
		t.Fatalf("ParseArgs(doctor) = %+v, want empty Dir and Agent", cfg)
	}
}

func TestRunDoctorHealthyDefaultConfig(t *testing.T) {
	host := newDoctorTestHost()
	if err := RunDoctor(context.Background(), host, &doctorTestEngine{}); err != nil {
		t.Fatalf("RunDoctor err = %v, want nil", err)
	}
	out := host.out.String()
	for _, want := range []string{
		"ok platform: linux/amd64",
		"ok kvm: /dev/kvm present and accessible",
		"config file: /home/u/.config/sandy/config.toml (absent; using built-in defaults)",
		"ok agents: claude, opencode",
		"ok resources: 2 CPUs, 4096 MiB",
		"ok plugins: none enabled",
		"ok ssh keys: none configured",
		"warn base stamp: absent",
		"warn base snapshot: absent",
		"ok slots: none claimed",
		"ok ports: none claimed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "fail:") {
		t.Errorf("unexpected hard failure:\n%s", out)
	}
}

func TestRunDoctorUnsupportedPlatformWarns(t *testing.T) {
	host := newDoctorTestHost()
	host.goos, host.goarch = "windows", "amd64"
	if err := RunDoctor(context.Background(), host, nil); err != nil {
		t.Fatalf("RunDoctor err = %v, want nil", err)
	}
	if !strings.Contains(host.out.String(), "warn platform: windows/amd64 unsupported") {
		t.Fatalf("output missing unsupported platform warning:\n%s", host.out.String())
	}
}

func TestRunDoctorHardFailureOnMissingKVM(t *testing.T) {
	host := newDoctorTestHost()
	host.kvmPresent = false
	err := RunDoctor(context.Background(), host, nil)
	var exitErr *ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 1 {
		t.Fatalf("RunDoctor err = %v, want ExitError{1}", err)
	}
	out := host.out.String()
	for _, want := range []string{
		"fail: kvm: /dev/kvm missing; fix: enable KVM/virtualization on this host",
		"fail: doctor found hard failures",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestRunDoctorKVMNotAccessible(t *testing.T) {
	host := newDoctorTestHost()
	host.kvmAccessible = false
	err := RunDoctor(context.Background(), host, nil)
	var exitErr *ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 1 {
		t.Fatalf("RunDoctor err = %v, want ExitError{1}", err)
	}
	if !strings.Contains(host.out.String(), "fail: kvm: /dev/kvm not accessible") {
		t.Fatal("output missing permission failure")
	}
}

func TestRunDoctorReportsInvalidSettingsAndPluginPaths(t *testing.T) {
	host := newDoctorTestHost()
	config := "/home/u/.config/sandy/config.toml"
	host.files[config] = []byte(`
[agents]
enabled = ["claude"]

[plugins.missing]
enabled = true
path = "~/bin/missing-plugin"

[ssh]
keys = ["~/.ssh/missing-key"]
`)
	if err := RunDoctor(context.Background(), host, nil); err == nil {
		t.Fatal("RunDoctor err = nil, want hard failure for missing plugin")
	}
	out := host.out.String()
	for _, want := range []string{
		"ok config file: " + config,
		"ok agents: claude",
		"fail: plugin missing: /home/u/bin/missing-plugin not found or not accessible; fix: restore /home/u/bin/missing-plugin or disable plugin missing in " + config,
		"warn ssh key: /home/u/.ssh/missing-key not found; fix: restore /home/u/.ssh/missing-key or remove it from ssh.keys in " + config,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestRunDoctorMissingSSHKeysAreWarnings(t *testing.T) {
	host := newDoctorTestHost()
	config := "/home/u/.config/sandy/config.toml"
	host.files[config] = []byte(`
[ssh]
keys = ["~/.ssh/github", "~/.ssh/gitlab"]
`)
	if err := RunDoctor(context.Background(), host, &doctorTestEngine{}); err != nil {
		t.Fatalf("RunDoctor err = %v, want nil for missing ssh keys", err)
	}
	out := host.out.String()
	for _, want := range []string{
		"warn ssh key: /home/u/.ssh/github not found",
		"warn ssh key: /home/u/.ssh/gitlab not found",
		"warn doctor completed with warnings",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "fail:") {
		t.Errorf("unexpected hard failure:\n%s", out)
	}
}

func TestRunDoctorReportsNoneEnabledAgents(t *testing.T) {
	host := newDoctorTestHost()
	host.files["/home/u/.config/sandy/config.toml"] = []byte("[agents]\nenabled = []\n")
	if err := RunDoctor(context.Background(), host, &doctorTestEngine{}); err == nil {
		t.Fatal("RunDoctor err = nil, want hard failure")
	}
	if !strings.Contains(host.out.String(), "fail: agents: none enabled") {
		t.Fatalf("output missing no-agents failure:\n%s", host.out.String())
	}
}

func TestRunDoctorReportsStaleAndLiveClaims(t *testing.T) {
	host := newDoctorTestHost()
	cache := "/home/u/.cache/sandy"
	host.dirs[cache] = true
	host.dirs[cache+"/slots"] = true
	host.dirs[cache+"/ports"] = true
	host.files[cache+"/slots/1.pid"] = []byte("999999\n")
	host.files[cache+"/slots/2.pid"] = []byte("424242\n")
	host.files[cache+"/ports/19432.pid"] = []byte("999999\n")
	host.alive[424242] = true
	if err := RunDoctor(context.Background(), host, &doctorTestEngine{}); err != nil {
		t.Fatalf("RunDoctor err = %v, want nil", err)
	}
	out := host.out.String()
	for _, want := range []string{
		"warn slot 1: stale claim by pid 999999",
		"ok slot 2: claimed by pid 424242",
		"warn port 19432: stale claim by pid 999999",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestRunDoctorReportsBaseSnapshotState(t *testing.T) {
	host := newDoctorTestHost()
	host.files["/home/u/.cache/sandy/agent-base.sha256"] = []byte("deadbeef\n")
	for _, tc := range []struct {
		name string
		eng  Engine
		want string
	}{
		{"present", &doctorTestEngine{exists: true}, "ok base snapshot: present"},
		{"absent", &doctorTestEngine{exists: false}, "warn base snapshot: absent"},
		{"engine error", &doctorTestEngine{err: errors.New("boom")}, "warn base snapshot: unknown (boom)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host.out.Reset()
			if err := RunDoctor(context.Background(), host, tc.eng); err != nil {
				t.Fatalf("RunDoctor err = %v, want nil", err)
			}
			if !strings.Contains(host.out.String(), tc.want) {
				t.Errorf("output missing %q:\n%s", tc.want, host.out.String())
			}
		})
	}
}

func TestRunDoctorNeverCallsEnsureRuntimeOrBuilds(t *testing.T) {
	host := newDoctorTestHost()
	if err := RunDoctor(context.Background(), host, &doctorTestEngine{}); err != nil {
		t.Fatalf("RunDoctor err = %v, want nil", err)
	}
	if host.dirs["/home/u/.cache/sandy/runtime"] {
		t.Fatal("doctor created the runtime dir")
	}
	if strings.Contains(host.out.String(), "Building shared agent-base snapshot") {
		t.Fatal("doctor triggered a base build")
	}
}
