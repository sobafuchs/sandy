package sandy

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseArgs(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		want     Config
		wantHelp bool
		wantErr  string
	}{
		{
			name: "agent and dir with mounts",
			args: []string{"opencode", "-v", "./a:/workspace/a:ro", "-v", "../b:/workspace/b", "."},
			want: Config{Agent: AgentOpencode, Dir: ".", Mounts: []string{"./a:/workspace/a:ro", "../b:/workspace/b"}},
		},
		{
			name: "opencode without dir",
			args: []string{"opencode"},
			want: Config{Agent: AgentOpencode, Dir: "."},
		},
		{
			name: "claude without dir",
			args: []string{"claude"},
			want: Config{Agent: AgentClaude, Dir: "."},
		},
		{
			name: "mount without dir",
			args: []string{"opencode", "-v", "a:/b"},
			want: Config{Agent: AgentOpencode, Dir: ".", Mounts: []string{"a:/b"}},
		},
		{
			name: "volume flag without dir",
			args: []string{"claude", "--volume=a:/b"},
			want: Config{Agent: AgentClaude, Dir: ".", Mounts: []string{"a:/b"}},
		},
		{
			name: "bare needs last agent",
			args: []string{},
			want: Config{Dir: "."},
		},
		{
			name: "single dir needs last agent",
			args: []string{"."},
			want: Config{Dir: "."},
		},
		{
			name: "single path needs last agent",
			args: []string{"/some/dir"},
			want: Config{Dir: "/some/dir"},
		},
		{
			name: "single unknown word is a dir",
			args: []string{"bogus"},
			want: Config{Dir: "bogus"},
		},
		{
			name: "mount only needs last agent",
			args: []string{"-v", "a:/b"},
			want: Config{Dir: ".", Mounts: []string{"a:/b"}},
		},
		{
			name:     "help",
			args:     []string{"help"},
			wantHelp: true,
		},
		{
			name:    "unknown agent with dir",
			args:    []string{"other", "."},
			wantErr: `unknown agent "other"`,
		},
		{
			name:    "too many positionals",
			args:    []string{"opencode", ".", "extra"},
			wantErr: "expected an agent and a directory",
		},
		{
			name:    "unknown option",
			args:    []string{"claude", "--scratch", "."},
			wantErr: `unknown option "--scratch"`,
		},
		{
			name:    "volume without value",
			args:    []string{"opencode", "-v"},
			wantErr: "-v needs a value",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg, err := ParseArgs(test.args)
			if test.wantHelp {
				if !errors.Is(err, ErrHelp) {
					t.Fatalf("err = %v, want ErrHelp", err)
				}
				return
			}
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(cfg, test.want) {
				t.Fatalf("cfg = %+v, want %+v", cfg, test.want)
			}
		})
	}
}

func TestResolveArgs(t *testing.T) {
	lastAgentFile := filepath.Join("/home/u", ".cache", "sandy", "last-agent")
	tests := []struct {
		name          string
		args          []string
		lastAgentFile string // raw file contents; "" means no file
		want          Config
		wantHelp      bool
		wantErr       string
	}{
		{
			name:     "bare without history",
			args:     []string{},
			wantHelp: true,
		},
		{
			name:          "bare with history",
			args:          []string{},
			lastAgentFile: "claude\n",
			want:          Config{Agent: AgentClaude, Dir: "."},
		},
		{
			name:          "dot with history",
			args:          []string{"."},
			lastAgentFile: "opencode\n",
			want:          Config{Agent: AgentOpencode, Dir: "."},
		},
		{
			name:     "dot without history",
			args:     []string{"."},
			wantHelp: true,
		},
		{
			name: "opencode without dir or history",
			args: []string{"opencode"},
			want: Config{Agent: AgentOpencode, Dir: "."},
		},
		{
			name:          "claude without dir explicit wins over history",
			args:          []string{"claude"},
			lastAgentFile: "opencode\n",
			want:          Config{Agent: AgentClaude, Dir: "."},
		},
		{
			name: "opencode with mount and no dir",
			args: []string{"opencode", "-v", "a:/b"},
			want: Config{Agent: AgentOpencode, Dir: ".", Mounts: []string{"a:/b"}},
		},
		{
			name:          "mount only with history",
			args:          []string{"-v", "a:/b"},
			lastAgentFile: "claude\n",
			want:          Config{Agent: AgentClaude, Dir: ".", Mounts: []string{"a:/b"}},
		},
		{
			name:     "mount only without history",
			args:     []string{"-v", "a:/b"},
			wantHelp: true,
		},
		{
			name:          "unknown single positional with history is a dir",
			args:          []string{"bogus"},
			lastAgentFile: "claude\n",
			want:          Config{Agent: AgentClaude, Dir: "bogus"},
		},
		{
			name:     "unknown single positional without history",
			args:     []string{"bogus"},
			wantHelp: true,
		},
		{
			name:          "path with history",
			args:          []string{"/some/dir"},
			lastAgentFile: "opencode\n",
			want:          Config{Agent: AgentOpencode, Dir: "/some/dir"},
		},
		{
			name:          "unknown agent with dir errors despite history",
			args:          []string{"bogus", "."},
			lastAgentFile: "claude\n",
			wantErr:       `unknown agent "bogus"`,
		},
		{
			name:          "invalid history is no history",
			args:          []string{},
			lastAgentFile: "bogus\n",
			wantHelp:      true,
		},
		{
			name:          "help with history",
			args:          []string{"help"},
			lastAgentFile: "claude\n",
			wantHelp:      true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			files := map[string][]byte{}
			if test.lastAgentFile != "" {
				files[lastAgentFile] = []byte(test.lastAgentFile)
			}
			host := pathHost{env: map[string]string{}, home: "/home/u", files: files}
			cfg, err := ResolveArgs(host, test.args)
			if test.wantHelp {
				if !errors.Is(err, ErrHelp) {
					t.Fatalf("err = %v, want ErrHelp", err)
				}
				return
			}
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(cfg, test.want) {
				t.Fatalf("cfg = %+v, want %+v", cfg, test.want)
			}
		})
	}
}

func TestUsageShowsOneLiners(t *testing.T) {
	for _, want := range []string{"sandy opencode", "sandy claude", "sandy version", "sandy help"} {
		if !strings.Contains(Usage, want) {
			t.Fatalf("usage %q missing %q", Usage, want)
		}
	}
}

type lastAgentTestHost struct {
	Host
	files map[string][]byte
	dirs  map[string]bool
}

func newLastAgentTestHost() *lastAgentTestHost {
	return &lastAgentTestHost{files: map[string][]byte{}, dirs: map[string]bool{}}
}

func (h *lastAgentTestHost) Getenv(string) string { return "" }

func (h *lastAgentTestHost) HomeDir() (string, error) { return "/home/u", nil }

func (h *lastAgentTestHost) ReadFile(path string) ([]byte, error) {
	if data, ok := h.files[path]; ok {
		return data, nil
	}
	return nil, os.ErrNotExist
}

func (h *lastAgentTestHost) WriteFile(path string, data []byte, _ fs.FileMode) error {
	h.files[path] = append([]byte(nil), data...)
	return nil
}

func (h *lastAgentTestHost) MkdirAll(path string, _ fs.FileMode) error {
	h.dirs[path] = true
	return nil
}

func (h *lastAgentTestHost) RemoveAll(path string) error {
	prefix := path + "/"
	for name := range h.files {
		if name == path || strings.HasPrefix(name, prefix) {
			delete(h.files, name)
		}
	}
	for name := range h.dirs {
		if name == path || strings.HasPrefix(name, prefix) {
			delete(h.dirs, name)
		}
	}
	return nil
}

func (h *lastAgentTestHost) Link(oldname, newname string) error {
	data, ok := h.files[oldname]
	if !ok {
		return os.ErrNotExist
	}
	h.files[newname] = append([]byte(nil), data...)
	return nil
}

func (h *lastAgentTestHost) Stat(string) (fs.FileInfo, error) { return nil, os.ErrNotExist }

func (h *lastAgentTestHost) ReadDir(string) ([]fs.DirEntry, error) {
	return nil, os.ErrNotExist
}

func (h *lastAgentTestHost) LookPath(string) (string, error) { return "", os.ErrNotExist }

func (h *lastAgentTestHost) Run(context.Context, Cmd) error { return errors.New("unexpected command") }

func (h *lastAgentTestHost) RunNoInput(context.Context, Cmd) error {
	return errors.New("unexpected command")
}

func (h *lastAgentTestHost) Output(context.Context, Cmd) (string, error) {
	return "", errors.New("unexpected command")
}

func (h *lastAgentTestHost) CombinedOutput(context.Context, Cmd) (string, error) {
	return "", errors.New("unexpected command")
}

func (h *lastAgentTestHost) OutputWithInput(context.Context, Cmd, []byte) ([]byte, []byte, error) {
	return nil, nil, errors.New("unexpected command")
}

func (h *lastAgentTestHost) Printf(string, ...any)    {}
func (h *lastAgentTestHost) PrintfErr(string, ...any) {}
func (h *lastAgentTestHost) PortInUse(int) bool       { return false }
func (h *lastAgentTestHost) ProcessAlive(pid int) bool {
	return pid == os.Getpid()
}
func (h *lastAgentTestHost) OpenURL(string, string) {}
func (h *lastAgentTestHost) Sleep(time.Duration)    {}

type lastAgentTestSandbox struct{ engine *lastAgentTestEngine }

func (s *lastAgentTestSandbox) WriteFile(context.Context, string, []byte) error { return nil }

func (s *lastAgentTestSandbox) RunScript(context.Context, string, func(string), func(string)) (int, error) {
	return 0, nil
}

func (s *lastAgentTestSandbox) AttachShell(context.Context, string, string) (int, error) {
	return s.engine.attachCode, s.engine.attachErr
}

func (s *lastAgentTestSandbox) Snapshot(context.Context, string) error { return nil }
func (s *lastAgentTestSandbox) Destroy(context.Context) error          { return nil }
func (s *lastAgentTestSandbox) Close() error                           { return nil }

type lastAgentTestEngine struct {
	launchErr  error
	attachCode int
	attachErr  error
}

func (e *lastAgentTestEngine) EnsureRuntime(context.Context) error { return nil }

func (e *lastAgentTestEngine) CreateSandbox(context.Context, string, SandboxSpec) (Sandbox, error) {
	return &lastAgentTestSandbox{engine: e}, nil
}

func (e *lastAgentTestEngine) SpawnSandbox(context.Context, string, string, RestoreSpec) (Sandbox, error) {
	return &lastAgentTestSandbox{engine: e}, nil
}

func (e *lastAgentTestEngine) LaunchSandbox(context.Context, string, string, RestoreSpec, []byte, string) (Sandbox, error) {
	if e.launchErr != nil {
		return nil, e.launchErr
	}
	return &lastAgentTestSandbox{engine: e}, nil
}

func (e *lastAgentTestEngine) SnapshotExists(context.Context, string) (bool, error) {
	return false, nil
}

func (e *lastAgentTestEngine) RemoveSnapshotGroup(context.Context, string) error { return nil }

// Kept for forward compatibility with clean's extended Engine interface.
func (e *lastAgentTestEngine) RuntimeInstalled() bool { return false }
func (e *lastAgentTestEngine) ListSandboxNames(context.Context) ([]string, error) {
	return nil, nil
}
func (e *lastAgentTestEngine) RemoveSandbox(context.Context, string) error { return nil }

func TestExecuteRecordsLastAgentOnlyOnSuccessfulLaunch(t *testing.T) {
	lastAgentPath := filepath.Join("/home/u", ".cache", "sandy", "last-agent")
	tests := []struct {
		name         string
		engine       *lastAgentTestEngine
		wantRecorded bool
	}{
		{name: "successful launch", engine: &lastAgentTestEngine{}, wantRecorded: true},
		{name: "launch fails", engine: &lastAgentTestEngine{launchErr: errors.New("boom")}},
		{name: "agent exits non-zero", engine: &lastAgentTestEngine{attachCode: 1}},
		{name: "attach fails", engine: &lastAgentTestEngine{attachErr: errors.New("boom")}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			host := newLastAgentTestHost()
			err := Execute(context.Background(), Config{Agent: AgentClaude, Dir: "."}, host, test.engine)
			if test.wantRecorded && err != nil {
				t.Fatalf("Execute err = %v, want nil", err)
			}
			if !test.wantRecorded && err == nil {
				t.Fatal("Execute err = nil, want error")
			}
			data, ok := host.files[lastAgentPath]
			if test.wantRecorded {
				if !ok || string(data) != "claude\n" {
					t.Fatalf("last-agent = %q (present=%v), want %q", data, ok, "claude\n")
				}
			} else if ok {
				t.Fatalf("last-agent = %q, want no file", data)
			}
		})
	}
}
