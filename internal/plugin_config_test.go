package sandy

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (h *contributionTestHost) RemoveAll(path string) error {
	prefix := path + "/"
	for name := range h.files {
		if name == path || strings.HasPrefix(name, prefix) {
			delete(h.files, name)
		}
	}
	return nil
}

func (h *contributionTestHost) Link(oldname, newname string) error {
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

func (h *contributionTestHost) ProcessAlive(pid int) bool { return pid == os.Getpid() }

func (h *contributionTestHost) PortInUse(int) bool { return false }

func (h *contributionTestHost) Sleep(time.Duration) {}

func (h *contributionTestHost) Platform() (string, string) { return "linux", "amd64" }

func (h *contributionTestHost) KVM() (bool, bool) { return true, true }

func (h *contributionTestHost) Output(context.Context, Cmd) (string, error) {
	return "", os.ErrNotExist
}

func (h *contributionTestHost) LookPath(string) (string, error) { return "", os.ErrNotExist }

type contributionFileInfo struct {
	name string
	size int64
}

func (i contributionFileInfo) Name() string       { return i.name }
func (i contributionFileInfo) Size() int64        { return i.size }
func (i contributionFileInfo) Mode() fs.FileMode  { return 0o644 }
func (i contributionFileInfo) ModTime() time.Time { return time.Time{} }
func (i contributionFileInfo) IsDir() bool        { return false }
func (i contributionFileInfo) Sys() any           { return nil }

func (h *contributionTestHost) Stat(path string) (fs.FileInfo, error) {
	if data, ok := h.files[path]; ok {
		return contributionFileInfo{name: filepath.Base(path), size: int64(len(data))}, nil
	}
	return os.Stat(path)
}

func TestPluginsDisabledByDefault(t *testing.T) {
	settings, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings.PluginEnabled("plannotator") {
		t.Fatal("plannotator should be disabled by default")
	}
	if len(settings.Plugins) != 0 {
		t.Fatalf("default plugin entries = %+v, want none", settings.Plugins)
	}
	enabled, err := BuiltinPlugins().Enabled(settings.Plugins)
	if err != nil {
		t.Fatal(err)
	}
	if len(enabled) != 0 {
		t.Fatalf("enabled plugins = %d, want 0", len(enabled))
	}
}

func TestParsePluginEnablement(t *testing.T) {
	defaults, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		toml string
		want bool
	}{
		{
			name: "explicit enable",
			toml: "[plugins.plannotator]\nenabled = true\n",
			want: true,
		},
		{
			name: "explicit false",
			toml: "[plugins.plannotator]\nenabled = false\n",
			want: false,
		},
		{
			name: "omitted section",
			toml: "[network]\nstrict = false\n",
			want: false,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			settings, err := parseSettings([]byte(test.toml), &defaults)
			if err != nil {
				t.Fatal(err)
			}
			if got := settings.PluginEnabled("plannotator"); got != test.want {
				t.Fatalf("PluginEnabled(plannotator) = %v, want %v", got, test.want)
			}
		})
	}
}

func TestParsePluginExplicitFalseOverridesDefaultTrue(t *testing.T) {
	defaults, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	defaults.Plugins["plannotator"] = PluginSettings{Enabled: true}
	settings, err := parseSettings([]byte(`
[plugins.plannotator]
enabled = false
`), &defaults)
	if err != nil {
		t.Fatal(err)
	}
	if settings.PluginEnabled("plannotator") {
		t.Fatal("explicit false should disable a default-enabled plugin")
	}
}

func TestParseUnknownPluginRejected(t *testing.T) {
	defaults, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	_, err = parseSettings([]byte(`
[plugins.unknown]
enabled = true
`), &defaults)
	if err == nil {
		t.Fatal("expected unknown plugin error")
	}
	if !strings.Contains(err.Error(), "unknown plugin") {
		t.Fatalf("error = %v", err)
	}
}

func TestLoadSettingsRejectsUnknownPlugin(t *testing.T) {
	host := pathHost{
		env:  map[string]string{"XDG_CONFIG_HOME": "/xdg/config"},
		home: "/home/u",
		files: map[string][]byte{
			"/xdg/config/sandy/config.toml": []byte(`
[plugins.unknown]
enabled = true
`),
		},
	}
	if _, err := LoadSettings(host); err == nil || !strings.Contains(err.Error(), "unknown plugin") {
		t.Fatalf("error = %v", err)
	}
}

func TestProjectConfigCannotEnablePlugins(t *testing.T) {
	host := pathHost{
		env:  map[string]string{"XDG_CONFIG_HOME": "/xdg/config"},
		home: "/home/u",
		files: map[string][]byte{
			"/xdg/config/sandy/config.toml": []byte(`
[plugins.plannotator]
enabled = false
`),
			"/project/.sandy/config.toml": []byte(`
[plugins.plannotator]
enabled = true
`),
		},
	}
	settings, err := LoadProjectSettings(host, "/project")
	if err != nil {
		t.Fatal(err)
	}
	if settings.PluginEnabled("plannotator") {
		t.Fatal("project config should not enable plugins")
	}

	host.files["/xdg/config/sandy/config.toml"] = nil
	delete(host.files, "/xdg/config/sandy/config.toml")
	settings, err = LoadProjectSettings(host, "/project")
	if err != nil {
		t.Fatal(err)
	}
	if settings.PluginEnabled("plannotator") {
		t.Fatal("project config should not enable plugins when user config is absent")
	}
}

func TestPluginRegistryEnabledFiltersBuiltins(t *testing.T) {
	registry := BuiltinPlugins()
	tests := []struct {
		name    string
		config  map[string]PluginSettings
		want    []string
		wantErr bool
	}{
		{name: "no config", config: nil, want: nil},
		{name: "disabled", config: map[string]PluginSettings{"plannotator": {Enabled: false}}, want: nil},
		{name: "enabled", config: map[string]PluginSettings{"plannotator": {Enabled: true}}, want: []string{"plannotator"}},
		{name: "unknown", config: map[string]PluginSettings{"unknown": {Enabled: true}}, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			enabled, err := registry.Enabled(test.config)
			if test.wantErr {
				if err == nil || !strings.Contains(err.Error(), "unknown plugin") {
					t.Fatalf("error = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, plugin := range enabled {
				names = append(names, plugin.Name())
			}
			if strings.Join(names, ",") != strings.Join(test.want, ",") {
				t.Fatalf("enabled = %v, want %v", names, test.want)
			}
		})
	}
}

func TestPluginRegistryEnabledPreservesOrder(t *testing.T) {
	first := fakeContributionPlugin{name: "first"}
	second := fakeContributionPlugin{name: "second"}
	registry := NewPluginRegistry(first, second)
	enabled, err := registry.Enabled(map[string]PluginSettings{
		"first":  {Enabled: false},
		"second": {Enabled: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(enabled) != 1 || enabled[0].Name() != "second" {
		t.Fatalf("enabled = %+v", enabled)
	}
}

func TestExecuteWithPluginsDisabledUsesNoPluginContributions(t *testing.T) {
	host := newContributionTestHost()
	engine := &contributionTestEngine{}
	err := Execute(context.Background(), Config{Agent: AgentClaude, Dir: t.TempDir()}, host, engine)
	if err != nil {
		t.Fatal(err)
	}
	if len(engine.created) != 1 || len(engine.spawned) != 1 || len(engine.launched) != 1 {
		t.Fatalf("created=%d spawned=%d launched=%d", len(engine.created), len(engine.spawned), len(engine.launched))
	}
	if len(engine.sandboxes) != 3 {
		t.Fatalf("sandboxes = %d, want 3", len(engine.sandboxes))
	}
	baseSpec := engine.created[0]
	assertNoPlannotatorEnv(t, baseSpec.Env)
	baseSandbox := engine.sandboxes[0]
	if len(baseSandbox.files) != 0 {
		t.Fatalf("base files = %+v, want none", baseSandbox.files)
	}
	if len(baseSandbox.scripts) != 1 || strings.Contains(baseSandbox.scripts[0], "plannotator") {
		t.Fatalf("base script = %q", baseSandbox.scripts)
	}

	provisionSpec := engine.spawned[0]
	assertNoPlannotatorEnv(t, provisionSpec.Env)
	assertNoPlannotatorMounts(t, provisionSpec.Mounts)
	provisionSandbox := engine.sandboxes[1]
	if len(provisionSandbox.files) != 0 {
		t.Fatalf("provision files = %+v, want none", provisionSandbox.files)
	}
	if len(provisionSandbox.scripts) != 1 || strings.Contains(provisionSandbox.scripts[0], "plannotator") {
		t.Fatalf("provision script = %q", provisionSandbox.scripts)
	}

	launchSpec := engine.launched[0]
	assertNoPlannotatorEnv(t, launchSpec.Env)
	assertNoPlannotatorMounts(t, launchSpec.Mounts)
	if len(launchSpec.Ports) != 0 {
		t.Fatalf("launch ports = %+v, want none", launchSpec.Ports)
	}
	launchSandbox := engine.sandboxes[2]
	if len(launchSandbox.files) != 0 {
		t.Fatalf("launch files = %+v, want none", launchSandbox.files)
	}
	for path := range host.files {
		if strings.Contains(path, "plannotator") {
			t.Fatalf("unexpected plannotator host file %q", path)
		}
	}
	for _, path := range host.mkdirs {
		if strings.Contains(path, "plannotator") {
			t.Fatalf("unexpected plannotator host directory %q", path)
		}
	}
}

func assertNoPlannotatorEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for key, value := range env {
		if strings.Contains(strings.ToUpper(key), "PLANNOTATOR") || strings.Contains(strings.ToLower(value), "plannotator") {
			t.Fatalf("unexpected plannotator env %s=%s", key, value)
		}
	}
}

func assertNoPlannotatorMounts(t *testing.T, mounts map[string]MountSpec) {
	t.Helper()
	for dest, mount := range mounts {
		if strings.Contains(strings.ToLower(dest), "plannotator") || strings.Contains(strings.ToLower(mount.Source), "plannotator") {
			t.Fatalf("unexpected plannotator mount %s=%+v", dest, mount)
		}
	}
}
