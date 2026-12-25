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
