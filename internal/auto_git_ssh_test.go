package sandy

import (
	"context"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type autoFileInfo struct {
	name string
	size int64
	mode fs.FileMode
	dir  bool
}

func (i autoFileInfo) Name() string       { return i.name }
func (i autoFileInfo) Size() int64        { return i.size }
func (i autoFileInfo) Mode() fs.FileMode  { return i.mode }
func (i autoFileInfo) ModTime() time.Time { return time.Time{} }
func (i autoFileInfo) IsDir() bool        { return i.dir }
func (i autoFileInfo) Sys() any           { return nil }

type autoTestHost struct {
	Host
	env      map[string]string
	home     string
	files    map[string][]byte
	stats    map[string]fs.FileInfo
	outputs  map[string]string
	commands []Cmd
	stdout   strings.Builder
	lookPath map[string]bool
	mkdirs   []string
}

func newAutoTestHost() *autoTestHost {
	return &autoTestHost{
		env:      map[string]string{},
		home:     "/home/u",
		files:    map[string][]byte{},
		stats:    map[string]fs.FileInfo{},
		outputs:  map[string]string{},
		lookPath: map[string]bool{},
	}
}

func (h *autoTestHost) Getenv(key string) string { return h.env[key] }
func (h *autoTestHost) HomeDir() (string, error) { return h.home, nil }

func (h *autoTestHost) ReadFile(path string) ([]byte, error) {
	if data, ok := h.files[path]; ok {
		return append([]byte(nil), data...), nil
	}
	return nil, os.ErrNotExist
}

func (h *autoTestHost) WriteFile(path string, data []byte, _ fs.FileMode) error {
	h.files[path] = append([]byte(nil), data...)
	return nil
}

func (h *autoTestHost) MkdirAll(path string, _ fs.FileMode) error {
	h.mkdirs = append(h.mkdirs, path)
	return nil
}

func (h *autoTestHost) RemoveAll(path string) error {
	delete(h.files, path)
	delete(h.stats, path)
	return nil
}

func (h *autoTestHost) Stat(path string) (fs.FileInfo, error) {
	if info, ok := h.stats[path]; ok {
		return info, nil
	}
	if data, ok := h.files[path]; ok {
		return autoFileInfo{name: filepath.Base(path), size: int64(len(data)), mode: 0o644}, nil
	}
	return os.Stat(path)
}

func autoCmdKey(cmd Cmd) string {
	return cmd.Path + " " + strings.Join(cmd.Args, " ")
}

func (h *autoTestHost) Output(_ context.Context, cmd Cmd) (string, error) {
	h.commands = append(h.commands, cmd)
	if out, ok := h.outputs[autoCmdKey(cmd)]; ok {
		return out, nil
	}
	return "", os.ErrNotExist
}

func (h *autoTestHost) LookPath(file string) (string, error) {
	if h.lookPath[file] {
		return "/usr/local/bin/" + file, nil
	}
	return "", os.ErrNotExist
}

func (h *autoTestHost) Printf(format string, args ...any) {
	fmt.Fprintf(&h.stdout, format, args...)
}

func (h *autoTestHost) PrintfErr(string, ...any) {}

func TestLoadGitConfigSynthesizesHostIdentity(t *testing.T) {
	host := newAutoTestHost()
	host.outputs["git config --global --get user.name"] = "Alice Example\n"
	host.outputs["git config --global --get user.email"] = "alice@example.com\n"

	got, err := loadGitConfig(context.Background(), host, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := "[user]\n\tname = Alice Example\n\temail = alice@example.com\n"; got != want {
		t.Fatalf("loadGitConfig = %q, want %q", got, want)
	}
	if len(host.commands) != 2 {
		t.Fatalf("commands = %+v, want git config lookups", host.commands)
	}
}

func TestLoadGitConfigSynthesizesPartialIdentity(t *testing.T) {
	host := newAutoTestHost()
	host.outputs["git config --global --get user.name"] = "Alice Example\n"

	got, err := loadGitConfig(context.Background(), host, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := "[user]\n\tname = Alice Example\n"; got != want {
		t.Fatalf("loadGitConfig = %q, want %q", got, want)
	}
}

func TestLoadGitConfigMissingGitIdentity(t *testing.T) {
	host := newAutoTestHost()

	got, err := loadGitConfig(context.Background(), host, "")
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("loadGitConfig = %q, want empty", got)
	}
}

func TestLoadGitConfigExplicitPathCopiesWholeFile(t *testing.T) {
	host := newAutoTestHost()
	want := "[user]\n\tname = Explicit\n[credential]\n\thelper = store\n"
	host.files["/home/u/.gitconfig"] = []byte(want)
	host.outputs["git config --global --get user.name"] = "Alice Example\n"
	host.outputs["git config --global --get user.email"] = "alice@example.com\n"

	got, err := loadGitConfig(context.Background(), host, "~/.gitconfig")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("loadGitConfig = %q, want %q", got, want)
	}
	if len(host.commands) != 0 {
		t.Fatalf("host git lookups ran for explicit config: %+v", host.commands)
	}
}

func TestLoadGitConfigEscapesIdentity(t *testing.T) {
	host := newAutoTestHost()
	host.outputs["git config --global --get user.name"] = "Alice \"A\" \\ Test; #1\n"
	host.outputs["git config --global --get user.email"] = "a\\b@example.com\n"

	got, err := loadGitConfig(context.Background(), host, "")
	if err != nil {
		t.Fatal(err)
	}
	want := "[user]\n\tname = \"Alice \\\"A\\\" \\\\ Test; #1\"\n\temail = a\\\\b@example.com\n"
	if got != want {
		t.Fatalf("loadGitConfig = %q, want %q", got, want)
	}
}

func TestSetupSSHAgentReusesHostSocketWhenNoKeys(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	host := newAutoTestHost()
	host.env["SSH_AUTH_SOCK"] = socket

	got, err := setupSSHAgent(host, AgentClaude, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != socket {
		t.Fatalf("setupSSHAgent = %q, want %q", got, socket)
	}
	if len(host.commands) != 0 {
		t.Fatalf("host agent reuse ran commands: %+v", host.commands)
	}
}

func TestSetupSSHAgentIgnoresBogusHostSocket(t *testing.T) {
	dir := t.TempDir()
	regular := filepath.Join(dir, "regular")
	if err := os.WriteFile(regular, []byte("not a socket"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, socket := range []string{filepath.Join(dir, "missing.sock"), regular, dir} {
		host := newAutoTestHost()
		host.env["SSH_AUTH_SOCK"] = socket

		got, err := setupSSHAgent(host, AgentClaude, nil)
		if err != nil {
			t.Fatalf("setupSSHAgent(%q): %v", socket, err)
		}
		if got != "" {
			t.Fatalf("setupSSHAgent(%q) = %q, want empty", socket, got)
		}
	}
}

func TestSetupSSHAgentKeysFlowUnchanged(t *testing.T) {
	host := newAutoTestHost()
	host.env["SSH_AUTH_SOCK"] = "/tmp/host-agent.sock"
	host.stats["/tmp/host-agent.sock"] = autoFileInfo{name: "host-agent.sock", mode: fs.ModeSocket | 0o600}
	host.files["/home/u/.ssh/github"] = []byte("key")
	host.outputs["ssh-agent -a /home/u/.ssh/opencode-agent.sock"] = "Agent pid 1\n"
	host.outputs["ssh-add /home/u/.ssh/github"] = ""

	got, err := setupSSHAgent(host, AgentOpencode, []string{"~/.ssh/github"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "/home/u/.ssh/opencode-agent.sock"; got != want {
		t.Fatalf("setupSSHAgent = %q, want %q", got, want)
	}
	var sawAgent, sawAdd bool
	for _, cmd := range host.commands {
		switch autoCmdKey(cmd) {
		case "ssh-agent -a /home/u/.ssh/opencode-agent.sock":
			sawAgent = true
		case "ssh-add /home/u/.ssh/github":
			sawAdd = true
		}
	}
	if !sawAgent || !sawAdd {
		t.Fatalf("commands = %+v, want ssh-agent and ssh-add key", host.commands)
	}
}

func TestSetupSSHAgentKeysFlowReusesDedicatedAgent(t *testing.T) {
	host := newAutoTestHost()
	host.files["/home/u/.ssh/github"] = []byte("key")
	host.outputs["ssh-add -l"] = "256 SHA256:abc\n"

	got, err := setupSSHAgent(host, AgentClaude, []string{"~/.ssh/github"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "/home/u/.ssh/sandbox-agent.sock"; got != want {
		t.Fatalf("setupSSHAgent = %q, want %q", got, want)
	}
	for _, cmd := range host.commands {
		if cmd.Path == "ssh-agent" {
			t.Fatalf("dedicated agent restarted: %+v", host.commands)
		}
	}
}

func TestPrepareOpencodeAuthHintWhenMissing(t *testing.T) {
	host := newAutoTestHost()

	prepareOpencodeAuth(context.Background(), host)

	want := "No host OpenCode auth found; first login happens inside the sandbox and persists.\n"
	if got := host.stdout.String(); got != want {
		t.Fatalf("stdout = %q, want %q", got, want)
	}
}

func TestPrepareOpencodeAuthHintWhenExportFails(t *testing.T) {
	host := newAutoTestHost()
	host.lookPath["opencode"] = true

	prepareOpencodeAuth(context.Background(), host)

	want := "No host OpenCode auth found; first login happens inside the sandbox and persists.\n"
	if got := host.stdout.String(); got != want {
		t.Fatalf("stdout = %q, want %q", got, want)
	}
	authFile := "/home/u/.cache/sandy/opencode-auth.json"
	if got := string(host.files[authFile]); got != "[]\n" {
		t.Fatalf("auth file = %q, want placeholder", got)
	}
}

func TestPrepareOpencodeAuthNoHintWhenExportSucceeds(t *testing.T) {
	host := newAutoTestHost()
	host.lookPath["opencode"] = true
	host.outputs["opencode auth export"] = "{\"integrationID\":\"abc\"}\n"

	prepareOpencodeAuth(context.Background(), host)

	if got := host.stdout.String(); got != "" {
		t.Fatalf("stdout = %q, want empty", got)
	}
	authFile := "/home/u/.cache/sandy/opencode-auth.json"
	if got, want := string(host.files[authFile]), "{\"integrationID\":\"abc\"}\n"; got != want {
		t.Fatalf("auth file = %q, want %q", got, want)
	}
}

func TestPrepareOpencodeAuthNoHintWhenCachedAuthExists(t *testing.T) {
	host := newAutoTestHost()
	host.lookPath["opencode"] = true
	authFile := "/home/u/.cache/sandy/opencode-auth.json"
	host.files[authFile] = []byte("{\"integrationID\":\"cached\"}\n")

	prepareOpencodeAuth(context.Background(), host)

	if got := host.stdout.String(); got != "" {
		t.Fatalf("stdout = %q, want empty", got)
	}
	if got, want := string(host.files[authFile]), "{\"integrationID\":\"cached\"}\n"; got != want {
		t.Fatalf("auth file = %q, want %q", got, want)
	}
}
