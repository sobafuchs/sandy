package sandy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type externalTestHost struct {
	Host
	env      map[string]string
	home     string
	files    map[string][]byte
	stdout   strings.Builder
	stderr   strings.Builder
	mkdirs   []string
	ports    map[int]bool
	alive    map[int]bool
	linkPath map[string][]byte
}

func newExternalTestHost(home string) *externalTestHost {
	return &externalTestHost{
		env:      map[string]string{},
		home:     home,
		files:    map[string][]byte{},
		ports:    map[int]bool{},
		alive:    map[int]bool{},
		linkPath: map[string][]byte{},
	}
}

func (h *externalTestHost) Getenv(key string) string { return h.env[key] }
func (h *externalTestHost) HomeDir() (string, error) { return h.home, nil }

func (h *externalTestHost) ReadFile(path string) ([]byte, error) {
	if data, ok := h.files[path]; ok {
		return append([]byte(nil), data...), nil
	}
	return nil, os.ErrNotExist
}

func (h *externalTestHost) WriteFile(path string, data []byte, _ fs.FileMode) error {
	h.files[path] = append([]byte(nil), data...)
	return nil
}

func (h *externalTestHost) MkdirAll(path string, _ fs.FileMode) error {
	h.mkdirs = append(h.mkdirs, path)
	return nil
}

func (h *externalTestHost) RemoveAll(path string) error {
	prefix := path + "/"
	for name := range h.files {
		if name == path || strings.HasPrefix(name, prefix) {
			delete(h.files, name)
		}
	}
	return nil
}

func (h *externalTestHost) Link(oldname, newname string) error {
	if _, exists := h.files[newname]; exists {
		return os.ErrExist
	}
	data, ok := h.files[oldname]
	if !ok {
		return os.ErrNotExist
	}
	h.files[newname] = append([]byte(nil), data...)
	return nil
}

func (h *externalTestHost) Stat(path string) (fs.FileInfo, error) { return os.Stat(path) }

func (h *externalTestHost) Output(context.Context, Cmd) (string, error) { return "", os.ErrNotExist }

func (h *externalTestHost) LookPath(string) (string, error) { return "", os.ErrNotExist }

func (h *externalTestHost) OutputWithInput(ctx context.Context, cmd Cmd, stdin []byte) ([]byte, []byte, error) {
	c := exec.CommandContext(ctx, cmd.Path, cmd.Args...)
	c.Env = append(os.Environ(), cmd.Env...)
	c.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	c.Stdout = &stdout
	c.Stderr = &stderr
	err := c.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

func (h *externalTestHost) Printf(format string, args ...any) {
	fmt.Fprintf(&h.stdout, format, args...)
}

func (h *externalTestHost) PrintfErr(format string, args ...any) {
	fmt.Fprintf(&h.stderr, format, args...)
}

func (h *externalTestHost) ProcessAlive(pid int) bool {
	return h.alive[pid] || pid == os.Getpid()
}

func (h *externalTestHost) PortInUse(port int) bool { return h.ports[port] }
func (h *externalTestHost) Sleep(time.Duration)     {}

func writeExternalPluginScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nset -eu\n" + body
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func lifecycleStubBody(captureDir string) string {
	writeCapture := func(lifecycle string) string {
		return "  cat > " + shellQuote(filepath.Join(captureDir, lifecycle+".json")) + "\n"
	}
	return `case "$1" in
base)
` + writeCapture("base") + `  printf '%s\n' '{"env":{"EXT_BASE":"1"},"script":"echo ext-base","files":[{"path":"/etc/ext-base.conf","data":"aGVsbG8="}],"tools":["ext-tool"]}'
  ;;
provision)
` + writeCapture("provision") + `  printf '%s\n' '{"env":{"EXT_PROV":"1"},"mounts":{"/root/.ext":{"kind":"named","source":"ext-data"}},"script":"echo ext-prov","files":[{"path":"/etc/ext-prov.conf","data":"cHJvdg=="}]}'
  ;;
launch)
` + writeCapture("launch") + `  printf '%s\n' '{"env":{"EXT_LAUNCH":"1"},"mounts":{"/run/ext":{"kind":"bind","source":"/tmp/ext"}},"ports":[{"hostPort":19500,"guestPort":19500}],"files":[{"path":"/etc/ext-launch.conf","data":"bGF1bmNo"}]}'
  ;;
*)
  echo "unknown lifecycle: $1" >&2
  exit 64
  ;;
esac
`
}

func TestExternalPluginLifecycleProtocol(t *testing.T) {
	home := t.TempDir()
	captureDir := t.TempDir()
	scriptPath := filepath.Join(home, "bin", "ext")
	writeExternalPluginScript(t, scriptPath, lifecycleStubBody(captureDir))

	defaults, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings, err := parseSettings([]byte(`
[plugins.ext]
enabled = true
path = "~/bin/ext"
`), &defaults)
	if err != nil {
		t.Fatal(err)
	}
	host := newExternalTestHost(home)
	plugins, err := BuiltinPlugins().Resolve(host, settings.Plugins)
	if err != nil {
		t.Fatal(err)
	}
	if len(plugins) != 1 || plugins[0].Name() != "ext" || plugins[0].Title() != "ext" {
		t.Fatalf("plugins = %+v", plugins)
	}
	plugin := plugins[0]

	base, err := plugin.Base("/assets")
	if err != nil {
		t.Fatal(err)
	}
	if base.Env["EXT_BASE"] != "1" || base.Script != "echo ext-base" || len(base.Tools) != 1 || base.Tools[0] != "ext-tool" {
		t.Fatalf("base contribution = %+v", base)
	}
	if len(base.Files) != 1 || base.Files[0].Path != "/etc/ext-base.conf" || string(base.Files[0].Data) != "hello" {
		t.Fatalf("base files = %+v", base.Files)
	}
	assertExternalContext(t, filepath.Join(captureDir, "base.json"), externalPluginInput{
		Plugin:    "ext",
		AssetsDir: "/assets",
	})

	provision, err := plugin.Provision(AgentClaude, "/assets")
	if err != nil {
		t.Fatal(err)
	}
	if provision.Env["EXT_PROV"] != "1" || provision.Script != "echo ext-prov" {
		t.Fatalf("provision contribution = %+v", provision)
	}
	if mount := provision.Mounts["/root/.ext"]; mount.Kind != MountNamed || mount.Source != "ext-data" {
		t.Fatalf("provision mount = %+v", mount)
	}
	if len(provision.Files) != 1 || string(provision.Files[0].Data) != "prov" {
		t.Fatalf("provision files = %+v", provision.Files)
	}
	assertExternalContext(t, filepath.Join(captureDir, "provision.json"), externalPluginInput{
		Plugin:    "ext",
		Agent:     "claude",
		AssetsDir: "/assets",
	})

	launch, err := plugin.Launch(LaunchContext{
		Agent:      AgentOpencode,
		ProjectDir: "/project",
		CacheDir:   "/cache",
	})
	if err != nil {
		t.Fatal(err)
	}
	if launch.Env["EXT_LAUNCH"] != "1" {
		t.Fatalf("launch env = %+v", launch.Env)
	}
	if mount := launch.Mounts["/run/ext"]; mount.Kind != MountBind || mount.Source != "/tmp/ext" {
		t.Fatalf("launch mount = %+v", mount)
	}
	if len(launch.Ports) != 1 || launch.Ports[0] != (PortSpec{HostPort: 19500, GuestPort: 19500}) {
		t.Fatalf("launch ports = %+v", launch.Ports)
	}
	if len(launch.Files) != 1 || string(launch.Files[0].Data) != "launch" {
		t.Fatalf("launch files = %+v", launch.Files)
	}
	if launch.Watch != nil {
		t.Fatal("external launch contribution should not create a watch hook")
	}
	assertExternalContext(t, filepath.Join(captureDir, "launch.json"), externalPluginInput{
		Plugin:     "ext",
		Agent:      "opencode",
		ProjectDir: "/project",
		CacheDir:   "/cache",
	})
}

func assertExternalContext(t *testing.T, path string, want externalPluginInput) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got externalPluginInput
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("context = %+v, want %+v", got, want)
	}
}

func TestExecuteExternalPluginMergesContributions(t *testing.T) {
	home := t.TempDir()
	captureDir := t.TempDir()
	scriptPath := filepath.Join(home, "bin", "ext")
	writeExternalPluginScript(t, scriptPath, lifecycleStubBody(captureDir))

	host := newExternalTestHost(home)
	host.env["XDG_CONFIG_HOME"] = "/xdg/config"
	host.files["/xdg/config/sandy/config.toml"] = []byte(`
[plugins.ext]
enabled = true
path = "~/bin/ext"
`)
	projectDir := t.TempDir()
	engine := &contributionTestEngine{}
	if err := Execute(context.Background(), Config{Agent: AgentClaude, Dir: projectDir}, host, engine); err != nil {
		t.Fatal(err)
	}
	if len(engine.created) != 1 || len(engine.spawned) != 1 || len(engine.launched) != 1 {
		t.Fatalf("created=%d spawned=%d launched=%d", len(engine.created), len(engine.spawned), len(engine.launched))
	}

	baseSpec := engine.created[0]
	if baseSpec.Env["EXT_BASE"] != "1" {
		t.Fatalf("base env = %+v", baseSpec.Env)
	}
	baseSandbox := engine.sandboxes[0]
	if len(baseSandbox.files) != 1 || baseSandbox.files[0].Path != "/etc/ext-base.conf" || string(baseSandbox.files[0].Data) != "hello" {
		t.Fatalf("base files = %+v", baseSandbox.files)
	}
	if len(baseSandbox.scripts) != 1 || !strings.Contains(baseSandbox.scripts[0], "echo ext-base") || !strings.Contains(baseSandbox.scripts[0], "ext-tool") {
		t.Fatalf("base script = %+v", baseSandbox.scripts)
	}

	provisionSpec := engine.spawned[0]
	if provisionSpec.Env["EXT_PROV"] != "1" {
		t.Fatalf("provision env = %+v", provisionSpec.Env)
	}
	if mount := provisionSpec.Mounts["/root/.ext"]; mount.Kind != MountNamed || mount.Source != "ext-data" {
		t.Fatalf("provision mount = %+v", mount)
	}
	provisionSandbox := engine.sandboxes[1]
	if len(provisionSandbox.files) != 1 || provisionSandbox.files[0].Path != "/etc/ext-prov.conf" || string(provisionSandbox.files[0].Data) != "prov" {
		t.Fatalf("provision files = %+v", provisionSandbox.files)
	}
	if len(provisionSandbox.scripts) != 1 || !strings.Contains(provisionSandbox.scripts[0], "echo ext-prov") {
		t.Fatalf("provision script = %+v", provisionSandbox.scripts)
	}

	launchSpec := engine.launched[0]
	if launchSpec.Env["EXT_LAUNCH"] != "1" {
		t.Fatalf("launch env = %+v", launchSpec.Env)
	}
	if mount := launchSpec.Mounts["/run/ext"]; mount.Kind != MountBind || mount.Source != "/tmp/ext" {
		t.Fatalf("launch mount = %+v", mount)
	}
	if len(launchSpec.Ports) != 1 || launchSpec.Ports[0] != (PortSpec{HostPort: 19500, GuestPort: 19500}) {
		t.Fatalf("launch ports = %+v", launchSpec.Ports)
	}
	launchSandbox := engine.sandboxes[2]
	if len(launchSandbox.files) != 1 || launchSandbox.files[0].Path != "/etc/ext-launch.conf" || string(launchSandbox.files[0].Data) != "launch" {
		t.Fatalf("launch files = %+v", launchSandbox.files)
	}
}

func TestExternalPluginDisabledIsNotInvoked(t *testing.T) {
	home := t.TempDir()
	marker := filepath.Join(home, "invoked")
	scriptPath := filepath.Join(home, "bin", "ext")
	writeExternalPluginScript(t, scriptPath, "  touch "+shellQuote(marker)+"\n  printf '{}\\n'\n")

	defaults, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings, err := parseSettings([]byte(`
[plugins.ext]
enabled = false
path = "~/bin/ext"
`), &defaults)
	if err != nil {
		t.Fatal(err)
	}
	plugins, err := BuiltinPlugins().Resolve(newExternalTestHost(home), settings.Plugins)
	if err != nil {
		t.Fatal(err)
	}
	if len(plugins) != 0 {
		t.Fatalf("plugins = %+v, want none", plugins)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("disabled plugin was invoked: %v", err)
	}
}

func TestExternalPluginPathValidation(t *testing.T) {
	home := t.TempDir()
	dirPath := filepath.Join(home, "dir")
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	nonExecPath := filepath.Join(home, "nonexec")
	if err := os.WriteFile(nonExecPath, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	defaults, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	host := newExternalTestHost(home)

	tests := []struct {
		name string
		toml string
		want string
	}{
		{
			name: "missing path field",
			toml: "[plugins.ext]\nenabled = true\n",
			want: "require a path",
		},
		{
			name: "empty path",
			toml: "[plugins.ext]\nenabled = true\npath = \"\"\n",
			want: "must not be empty",
		},
		{
			name: "built-in path conflict",
			toml: "[plugins.plannotator]\nenabled = true\npath = \"/bin/sh\"\n",
			want: "built in",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parseSettings([]byte(test.toml), &defaults); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want contains %q", err, test.want)
			}
		})
	}

	resolveTests := []struct {
		name string
		toml string
		want string
	}{
		{
			name: "missing executable",
			toml: "[plugins.ext]\nenabled = true\npath = \"~/missing\"\n",
			want: "no such file",
		},
		{
			name: "directory path",
			toml: "[plugins.ext]\nenabled = true\npath = \"~/dir\"\n",
			want: "is a directory",
		},
		{
			name: "not executable",
			toml: "[plugins.ext]\nenabled = true\npath = \"~/nonexec\"\n",
			want: "not executable",
		},
	}
	for _, test := range resolveTests {
		t.Run(test.name, func(t *testing.T) {
			settings, err := parseSettings([]byte(test.toml), &defaults)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := BuiltinPlugins().Resolve(host, settings.Plugins); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want contains %q", err, test.want)
			}
		})
	}
}

func TestExternalPluginOutputAndExitErrors(t *testing.T) {
	home := t.TempDir()
	defaults, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name       string
		body       string
		wantError  string
		wantStderr string
	}{
		{
			name:      "malformed JSON",
			body:      "  printf '%s\\n' 'not-json'\n",
			wantError: "invalid JSON",
		},
		{
			name:      "unknown JSON field",
			body:      "  printf '%s\\n' '{\"watch\":true}'\n",
			wantError: "unknown field",
		},
		{
			name:       "non-zero exit",
			body:       "  echo 'boom diagnostic' >&2\n  exit 7\n",
			wantError:  "failed",
			wantStderr: "boom diagnostic",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			scriptPath := filepath.Join(home, "bin", strings.ReplaceAll(test.name, " ", "-"))
			writeExternalPluginScript(t, scriptPath, test.body)
			settings, err := parseSettings([]byte(fmt.Sprintf(`
[plugins.ext]
enabled = true
path = %q
`, scriptPath)), &defaults)
			if err != nil {
				t.Fatal(err)
			}
			host := newExternalTestHost(home)
			plugins, err := BuiltinPlugins().Resolve(host, settings.Plugins)
			if err != nil {
				t.Fatal(err)
			}
			_, err = plugins[0].Base("/assets")
			if err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Fatalf("error = %v, want contains %q", err, test.wantError)
			}
			if test.wantStderr != "" {
				if !strings.Contains(host.stderr.String(), test.wantStderr) {
					t.Fatalf("forwarded stderr = %q, want contains %q", host.stderr.String(), test.wantStderr)
				}
				if !strings.Contains(err.Error(), test.wantStderr) {
					t.Fatalf("error = %v, want stderr detail", err)
				}
			}
		})
	}
}

func TestBuiltinAndExternalPluginsCoexist(t *testing.T) {
	home := t.TempDir()
	scriptPath := filepath.Join(home, "bin", "ext")
	writeExternalPluginScript(t, scriptPath, lifecycleStubBody(t.TempDir()))

	defaults, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings, err := parseSettings([]byte(`
[plugins.plannotator]
enabled = true

[plugins.ext]
enabled = true
path = "~/bin/ext"
`), &defaults)
	if err != nil {
		t.Fatal(err)
	}
	host := newExternalTestHost(home)
	plugins, err := BuiltinPlugins().Resolve(host, settings.Plugins)
	if err != nil {
		t.Fatal(err)
	}
	if len(plugins) != 2 || plugins[0].Name() != "plannotator" || plugins[1].Name() != "ext" {
		t.Fatalf("plugins = %+v", plugins)
	}

	plan, err := buildProvisionPlan(AgentClaude, ResourcesSettings{CPUs: 2, MemoryMiB: 4096}, plugins, "/assets")
	if err != nil {
		t.Fatal(err)
	}
	if plan.restoreSpec.Env["PLANNOTATOR_DATA_DIR"] != "/root/.local/share/plannotator" || plan.restoreSpec.Env["EXT_PROV"] != "1" {
		t.Fatalf("provision env = %+v", plan.restoreSpec.Env)
	}
	if plan.restoreSpec.Mounts["/root/.local/share/plannotator"].Source != "plannotator-data" ||
		plan.restoreSpec.Mounts["/root/.ext"].Source != "ext-data" {
		t.Fatalf("provision mounts = %+v", plan.restoreSpec.Mounts)
	}
	if !strings.Contains(plan.script, "claude plugin install plannotator") || !strings.Contains(plan.script, "echo ext-prov") {
		t.Fatalf("provision script missing contributions: %q", plan.script)
	}
	if len(plan.files) != 2 {
		t.Fatalf("provision files = %+v", plan.files)
	}

	engine := &contributionTestEngine{}
	buildHost := newContributionTestHost()
	if err := EnsureAgentBase(
		context.Background(),
		buildHost,
		engine,
		defaultAgentBaseImage,
		[]Agent{AgentClaude, AgentOpencode},
		baseTestTools(),
		ResourcesSettings{CPUs: 2, MemoryMiB: 4096},
		"/assets",
		plugins,
	); err != nil {
		t.Fatal(err)
	}
	baseScript := engine.sandboxes[0].scripts[0]
	if !strings.Contains(baseScript, "plannotator.ai/install.sh") || !strings.Contains(baseScript, "echo ext-base") {
		t.Fatalf("base script missing plugin contributions: %q", baseScript)
	}
	if !strings.Contains(baseScript, "node go python3 plannotator ext-tool") {
		t.Fatalf("base script missing plugin tool checks: %q", baseScript)
	}
}

func TestProjectConfigCannotConfigureExternalPlugins(t *testing.T) {
	host := pathHost{
		env:  map[string]string{"XDG_CONFIG_HOME": "/xdg/config"},
		home: "/home/u",
		files: map[string][]byte{
			"/project/.sandy/config.toml": []byte(`
[plugins.ext]
enabled = true
path = "~/bin/ext"
`),
		},
	}
	settings, err := LoadProjectSettings(host, "/project")
	if err != nil {
		t.Fatal(err)
	}
	if settings.PluginEnabled("ext") || len(settings.Plugins) != 0 {
		t.Fatalf("project config configured external plugin: %+v", settings.Plugins)
	}
	plugins, err := BuiltinPlugins().Resolve(host, settings.Plugins)
	if err != nil {
		t.Fatal(err)
	}
	if len(plugins) != 0 {
		t.Fatalf("plugins = %+v, want none", plugins)
	}
}
