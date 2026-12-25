package sandy

import (
	"strings"
	"testing"
)

func TestBuiltinPluginRegistryIncludesPlannotator(t *testing.T) {
	registry := BuiltinPlugins()
	plugins := registry.All()
	if len(plugins) != 1 {
		t.Fatalf("builtin plugins = %d, want 1", len(plugins))
	}
	plugin, ok := registry.Lookup("plannotator")
	if !ok {
		t.Fatal("plannotator plugin not found")
	}
	if plugin.Name() != "plannotator" || plugin.Title() != "Plannotator" {
		t.Fatalf("plugin = %q / %q", plugin.Name(), plugin.Title())
	}
}

func TestPlannotatorContributions(t *testing.T) {
	plugin := plannotatorPlugin{}

	base, err := plugin.Base("/assets")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(base.Script, "plannotator.ai/install.sh") {
		t.Fatalf("base script missing installer: %q", base.Script)
	}
	if len(base.Files) != 1 || base.Files[0].Path != "/etc/plannotator-presenter.sh" {
		t.Fatalf("base files = %+v", base.Files)
	}
	if len(base.Tools) != 1 || base.Tools[0] != "plannotator" {
		t.Fatalf("base tools = %+v", base.Tools)
	}

	claude, err := plugin.Provision(AgentClaude, "/assets")
	if err != nil {
		t.Fatal(err)
	}
	if claude.Env["PLANNOTATOR_DATA_DIR"] != "/root/.local/share/plannotator" {
		t.Fatalf("claude env = %+v", claude.Env)
	}
	if m := claude.Mounts["/root/.local/share/plannotator"]; m.Kind != MountNamed || m.Source != "plannotator-data" {
		t.Fatalf("claude mount = %+v", m)
	}
	if !strings.Contains(claude.Script, "claude plugin install plannotator") {
		t.Fatalf("claude script missing plugin install: %q", claude.Script)
	}

	opencode, err := plugin.Provision(AgentOpencode, "/assets")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(opencode.Script, "opencode plugin add @plannotator/opencode@latest") {
		t.Fatalf("opencode script missing plugin install: %q", opencode.Script)
	}
}

func TestPlannotatorLaunchClaimsPortAndBridge(t *testing.T) {
	host := newAllocatorTestHost()
	host.ports[19432] = true
	allocator := NewAllocator(host, "/cache")

	launch, err := plannotatorPlugin{}.Launch(LaunchContext{Agent: AgentClaude, Allocator: allocator})
	if err != nil {
		t.Fatal(err)
	}
	if launch.Env["PLANNOTATOR_PORT"] != "19433" {
		t.Fatalf("launch env = %+v", launch.Env)
	}
	if len(launch.Ports) != 1 || launch.Ports[0] != (PortSpec{HostPort: 19433, GuestPort: 19433}) {
		t.Fatalf("launch ports = %+v", launch.Ports)
	}
	if got := launch.Mounts["/run/plannotator-browser"].Source; got != "/cache/plannotator-browser/19433" {
		t.Fatalf("bridge mount = %q", got)
	}
	if launch.Watch == nil {
		t.Fatal("launch watch hook is nil")
	}

	allocator.ReleaseAll()
	if host.dirs["/cache/plannotator-browser/19433"] {
		t.Fatal("bridge directory was not cleaned up")
	}
	if _, ok := host.files["/cache/plannotator-browser/19433.pid"]; ok {
		t.Fatal("port lock file was not cleaned up")
	}
}
