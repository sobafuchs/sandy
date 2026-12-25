package sandy

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type contributionTestHost struct {
	Host
	env    map[string]string
	home   string
	files  map[string][]byte
	mkdirs []string
}

func newContributionTestHost() *contributionTestHost {
	return &contributionTestHost{
		env:   map[string]string{},
		home:  "/home/u",
		files: map[string][]byte{},
	}
}

func (h *contributionTestHost) Getenv(key string) string { return h.env[key] }

func (h *contributionTestHost) HomeDir() (string, error) { return h.home, nil }

func (h *contributionTestHost) ReadFile(path string) ([]byte, error) {
	if data, ok := h.files[path]; ok {
		return data, nil
	}
	return nil, os.ErrNotExist
}

func (h *contributionTestHost) WriteFile(path string, data []byte, _ fs.FileMode) error {
	h.files[path] = append([]byte(nil), data...)
	return nil
}

func (h *contributionTestHost) MkdirAll(path string, _ fs.FileMode) error {
	h.mkdirs = append(h.mkdirs, path)
	return nil
}

func (h *contributionTestHost) Printf(string, ...any)    {}
func (h *contributionTestHost) PrintfErr(string, ...any) {}

type contributionTestSandbox struct {
	files     []GuestFile
	scripts   []string
	snapshots []string
}

func (s *contributionTestSandbox) WriteFile(_ context.Context, guestPath string, data []byte) error {
	s.files = append(s.files, GuestFile{Path: guestPath, Data: append([]byte(nil), data...)})
	return nil
}

func (s *contributionTestSandbox) RunScript(_ context.Context, script string, _, _ func(string)) (int, error) {
	s.scripts = append(s.scripts, script)
	return 0, nil
}

func (s *contributionTestSandbox) AttachShell(context.Context, string, string) (int, error) {
	return 0, nil
}

func (s *contributionTestSandbox) Snapshot(_ context.Context, group string) error {
	s.snapshots = append(s.snapshots, group)
	return nil
}

func (s *contributionTestSandbox) Destroy(context.Context) error { return nil }
func (s *contributionTestSandbox) Close() error                  { return nil }

type contributionTestEngine struct {
	created       []SandboxSpec
	createdNames  []string
	spawned       []RestoreSpec
	launched      []RestoreSpec
	removedGroups []string
	removedNames  []string
	sandboxes     []*contributionTestSandbox
}

func (e *contributionTestEngine) EnsureRuntime(context.Context) error { return nil }

func (e *contributionTestEngine) CreateSandbox(_ context.Context, name string, spec SandboxSpec) (Sandbox, error) {
	e.created = append(e.created, spec)
	e.createdNames = append(e.createdNames, name)
	sb := &contributionTestSandbox{}
	e.sandboxes = append(e.sandboxes, sb)
	return sb, nil
}

func (e *contributionTestEngine) SpawnSandbox(_ context.Context, _, _ string, spec RestoreSpec) (Sandbox, error) {
	e.spawned = append(e.spawned, spec)
	sb := &contributionTestSandbox{}
	e.sandboxes = append(e.sandboxes, sb)
	return sb, nil
}

func (e *contributionTestEngine) LaunchSandbox(_ context.Context, _, _ string, spec RestoreSpec, _ []byte, _ string) (Sandbox, error) {
	e.launched = append(e.launched, spec)
	sb := &contributionTestSandbox{}
	e.sandboxes = append(e.sandboxes, sb)
	return sb, nil
}

func (e *contributionTestEngine) SnapshotExists(context.Context, string) (bool, error) {
	return false, nil
}

func (e *contributionTestEngine) RemoveSnapshotGroup(_ context.Context, group string) error {
	e.removedGroups = append(e.removedGroups, group)
	return nil
}

func (e *contributionTestEngine) RuntimeInstalled() bool { return true }

func (e *contributionTestEngine) ListSandboxNames(context.Context) ([]string, error) {
	return nil, nil
}

func (e *contributionTestEngine) RemoveSandbox(_ context.Context, name string) error {
	e.removedNames = append(e.removedNames, name)
	return nil
}

type fakeContributionPlugin struct {
	name      string
	base      BaseContribution
	provision func(Agent) (ProvisionContribution, error)
}

func (p fakeContributionPlugin) Name() string  { return p.name }
func (p fakeContributionPlugin) Title() string { return p.name }

func (p fakeContributionPlugin) Base(string) (BaseContribution, error) {
	return p.base, nil
}

func (p fakeContributionPlugin) Provision(agent Agent, _ string) (ProvisionContribution, error) {
	if p.provision != nil {
		return p.provision(agent)
	}
	return ProvisionContribution{}, nil
}

func (p fakeContributionPlugin) Launch(LaunchContext) (LaunchContribution, error) {
	return LaunchContribution{}, nil
}

func baseTestTools() ToolsSettings {
	return ToolsSettings{Node: "24", Python: "3.15", Go: "1.27", Claude: "2", Opencode: "2"}
}

func baseTestPlugin() fakeContributionPlugin {
	return fakeContributionPlugin{
		name: "demo",
		base: BaseContribution{
			Env:    map[string]string{"ALPHA": "1", "BETA": "2"},
			Script: "\necho demo",
			Files:  []GuestFile{{Path: "/etc/demo.conf", Data: []byte("enabled\n")}},
			Tools:  []string{"demo-tool"},
		},
	}
}

func fingerprintForPlugins(t *testing.T, plugins ...Plugin) string {
	t.Helper()
	contributions, err := collectBaseContributions(plugins, "/assets")
	if err != nil {
		t.Fatal(err)
	}
	return agentBaseFingerprint(
		defaultAgentBaseImage,
		[]Agent{AgentClaude, AgentOpencode},
		baseTestTools(),
		contributions,
	)
}

func TestAgentBaseFingerprintStableForSameContributions(t *testing.T) {
	first := baseTestPlugin()
	second := baseTestPlugin()
	second.base.Env = map[string]string{}
	second.base.Env["BETA"] = "2"
	second.base.Env["ALPHA"] = "1"

	if got, want := fingerprintForPlugins(t, second), fingerprintForPlugins(t, first); got != want {
		t.Fatalf("fingerprint changed with equivalent plugin contributions: %q != %q", got, want)
	}
}

func TestAgentBaseFingerprintChangesWithPluginContributions(t *testing.T) {
	baseline := fingerprintForPlugins(t, baseTestPlugin())
	tests := []struct {
		name    string
		plugins func() []Plugin
	}{
		{
			name: "plugin name",
			plugins: func() []Plugin {
				plugin := baseTestPlugin()
				plugin.name = "other"
				return []Plugin{plugin}
			},
		},
		{
			name: "plugin env value",
			plugins: func() []Plugin {
				plugin := baseTestPlugin()
				plugin.base.Env = map[string]string{"ALPHA": "9", "BETA": "2"}
				return []Plugin{plugin}
			},
		},
		{
			name: "plugin env key",
			plugins: func() []Plugin {
				plugin := baseTestPlugin()
				plugin.base.Env["GAMMA"] = "3"
				return []Plugin{plugin}
			},
		},
		{
			name: "plugin script",
			plugins: func() []Plugin {
				plugin := baseTestPlugin()
				plugin.base.Script = "\necho changed"
				return []Plugin{plugin}
			},
		},
		{
			name: "plugin file path",
			plugins: func() []Plugin {
				plugin := baseTestPlugin()
				plugin.base.Files[0].Path = "/etc/other.conf"
				return []Plugin{plugin}
			},
		},
		{
			name: "plugin file contents",
			plugins: func() []Plugin {
				plugin := baseTestPlugin()
				plugin.base.Files[0].Data = []byte("disabled\n")
				return []Plugin{plugin}
			},
		},
		{
			name: "plugin file trailing newline",
			plugins: func() []Plugin {
				plugin := baseTestPlugin()
				plugin.base.Files[0].Data = []byte("enabled")
				return []Plugin{plugin}
			},
		},
		{
			name: "plugin tools",
			plugins: func() []Plugin {
				plugin := baseTestPlugin()
				plugin.base.Tools = []string{"other-tool"}
				return []Plugin{plugin}
			},
		},
		{
			name: "plugin order",
			plugins: func() []Plugin {
				first := baseTestPlugin()
				first.name = "first"
				first.base.Script = "\necho first"
				second := baseTestPlugin()
				second.name = "second"
				second.base.Script = "\necho second"
				return []Plugin{second, first}
			},
		},
	}

	// The order test compares against two plugins, so use its own baseline.
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			expected := baseline
			if test.name == "plugin order" {
				first := baseTestPlugin()
				first.name = "first"
				first.base.Script = "\necho first"
				second := baseTestPlugin()
				second.name = "second"
				second.base.Script = "\necho second"
				expected = fingerprintForPlugins(t, first, second)
			}
			if got := fingerprintForPlugins(t, test.plugins()...); got == expected {
				t.Fatalf("fingerprint did not change: %q", got)
			}
		})
	}
}

func TestEnsureAgentBaseConsumesPluginBaseContribution(t *testing.T) {
	host := newContributionTestHost()
	engine := &contributionTestEngine{}
	plugin := baseTestPlugin()

	err := EnsureAgentBase(
		context.Background(),
		host,
		engine,
		defaultAgentBaseImage,
		[]Agent{AgentClaude, AgentOpencode},
		baseTestTools(),
		ResourcesSettings{CPUs: 2, MemoryMiB: 4096},
		"/assets",
		[]Plugin{plugin},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(engine.created) != 1 || len(engine.sandboxes) != 1 {
		t.Fatalf("created sandboxes = %d, sandboxes = %d", len(engine.created), len(engine.sandboxes))
	}

	buildSpec := engine.created[0]
	if buildSpec.Env["ALPHA"] != "1" || buildSpec.Env["BETA"] != "2" {
		t.Fatalf("build env missing plugin values: %+v", buildSpec.Env)
	}
	if buildSpec.Env["SANDY_AGENTS"] != "claude opencode" {
		t.Fatalf("build env missing core values: %+v", buildSpec.Env)
	}

	sandbox := engine.sandboxes[0]
	if len(sandbox.files) != 1 || sandbox.files[0].Path != "/etc/demo.conf" || string(sandbox.files[0].Data) != "enabled\n" {
		t.Fatalf("build files = %+v", sandbox.files)
	}
	if len(sandbox.scripts) != 1 {
		t.Fatalf("build scripts = %d, want 1", len(sandbox.scripts))
	}
	script := sandbox.scripts[0]
	if !strings.Contains(script, plugin.base.Script) {
		t.Fatalf("build script missing plugin script")
	}
	if !strings.Contains(script, "for tool in node go python3 demo-tool claude opencode; do") {
		t.Fatalf("build script missing plugin tool verification: %q", script)
	}
	if strings.Contains(script, "plannotator") {
		t.Fatalf("core build script hardcoded plannotator: %q", script)
	}
	if len(sandbox.snapshots) != 1 || sandbox.snapshots[0] != baseName() {
		t.Fatalf("snapshots = %+v", sandbox.snapshots)
	}

	stampPath := filepath.Join("/home/u", ".cache", "sandy", baseName()+".sha256")
	if got, want := string(host.files[stampPath]), fingerprintForPlugins(t, plugin)+"\n"; got != want {
		t.Fatalf("stamp = %q, want %q", got, want)
	}
}

func TestBuildProvisionPlanMergesPluginContributionsInOrder(t *testing.T) {
	first := fakeContributionPlugin{
		name: "first",
		provision: func(Agent) (ProvisionContribution, error) {
			return ProvisionContribution{
				Env:    map[string]string{"SHARED": "first", "FIRST": "1"},
				Mounts: map[string]MountSpec{"/data/shared": {Kind: MountNamed, Source: "first"}},
				Script: "\necho first",
				Files:  []GuestFile{{Path: "/etc/first.conf", Data: []byte("first\n")}},
			}, nil
		},
	}
	second := fakeContributionPlugin{
		name: "second",
		provision: func(Agent) (ProvisionContribution, error) {
			return ProvisionContribution{
				Env:    map[string]string{"SHARED": "second", "SECOND": "2"},
				Mounts: map[string]MountSpec{"/data/shared": {Kind: MountNamed, Source: "second"}, "/data/second": {Kind: MountNamed, Source: "second-data"}},
				Script: "\necho second",
				Files:  []GuestFile{{Path: "/etc/second.conf", Data: []byte("second\n")}},
			}, nil
		},
	}

	plan, err := buildProvisionPlan(AgentClaude, ResourcesSettings{CPUs: 2, MemoryMiB: 4096}, []Plugin{first, second}, "/assets")
	if err != nil {
		t.Fatal(err)
	}
	if plan.restoreSpec.Env["FIRST"] != "1" || plan.restoreSpec.Env["SECOND"] != "2" {
		t.Fatalf("provision env = %+v", plan.restoreSpec.Env)
	}
	if plan.restoreSpec.Env["SHARED"] != "second" {
		t.Fatalf("later plugin env did not win: %+v", plan.restoreSpec.Env)
	}
	if plan.restoreSpec.Env["IS_SANDBOX"] != "1" {
		t.Fatalf("core agent env missing: %+v", plan.restoreSpec.Env)
	}
	if plan.restoreSpec.Mounts["/data/shared"].Source != "second" {
		t.Fatalf("later plugin mount did not win: %+v", plan.restoreSpec.Mounts["/data/shared"])
	}
	if plan.restoreSpec.Mounts["/data/second"].Source != "second-data" {
		t.Fatalf("second plugin mount missing: %+v", plan.restoreSpec.Mounts)
	}
	if !strings.Contains(plan.script, "for tool in node go python3 claude; do") {
		t.Fatalf("provision script missing core script: %q", plan.script)
	}
	if firstIndex, secondIndex := strings.Index(plan.script, "\necho first"), strings.Index(plan.script, "\necho second"); firstIndex == -1 || secondIndex == -1 || firstIndex > secondIndex {
		t.Fatalf("provision scripts out of order: %q", plan.script)
	}
	if len(plan.files) != 2 || plan.files[0].Path != "/etc/first.conf" || plan.files[1].Path != "/etc/second.conf" {
		t.Fatalf("provision files = %+v", plan.files)
	}
}

func TestProvisionAgentConsumesPluginProvisionContribution(t *testing.T) {
	host := newContributionTestHost()
	engine := &contributionTestEngine{}
	plugin := fakeContributionPlugin{
		name: "demo",
		provision: func(agent Agent) (ProvisionContribution, error) {
			if agent != AgentClaude {
				return ProvisionContribution{}, fmt.Errorf("unexpected agent %s", agent)
			}
			return ProvisionContribution{
				Env:    map[string]string{"DEMO_ENV": "1"},
				Mounts: map[string]MountSpec{"/root/.demo": {Kind: MountNamed, Source: "demo-data"}},
				Script: "\necho provision demo",
				Files:  []GuestFile{{Path: "/etc/demo.conf", Data: []byte("demo\n")}},
			}, nil
		},
	}

	err := ProvisionAgent(
		context.Background(),
		host,
		engine,
		AgentClaude,
		"/assets",
		"[user]\n",
		ResourcesSettings{CPUs: 2, MemoryMiB: 4096},
		[]Plugin{plugin},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(engine.spawned) != 1 || len(engine.sandboxes) != 1 {
		t.Fatalf("spawned = %d, sandboxes = %d", len(engine.spawned), len(engine.sandboxes))
	}
	spec := engine.spawned[0]
	if spec.Env["DEMO_ENV"] != "1" || spec.Env["IS_SANDBOX"] != "1" {
		t.Fatalf("provision env = %+v", spec.Env)
	}
	if mount := spec.Mounts["/root/.demo"]; mount.Kind != MountNamed || mount.Source != "demo-data" {
		t.Fatalf("provision mount = %+v", mount)
	}

	sandbox := engine.sandboxes[0]
	if len(sandbox.files) != 2 || sandbox.files[0].Path != "/etc/demo.conf" || sandbox.files[1].Path != "/etc/gitconfig" {
		t.Fatalf("provision files = %+v", sandbox.files)
	}
	if len(sandbox.scripts) != 1 || !strings.Contains(sandbox.scripts[0], "\necho provision demo") {
		t.Fatalf("provision scripts = %+v", sandbox.scripts)
	}
}
