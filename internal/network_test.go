package sandy

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParseArgs(t *testing.T) {
	cfg, err := ParseArgs([]string{"opencode", "-v", "./a:/workspace/a:ro", "-v", "../b:/workspace/b", "."})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Agent != AgentOpencode {
		t.Fatalf("agent = %q", cfg.Agent)
	}
	if cfg.Dir != "." {
		t.Fatalf("dir = %q", cfg.Dir)
	}
	if len(cfg.Mounts) != 2 || cfg.Mounts[0] != "./a:/workspace/a:ro" {
		t.Fatalf("mounts = %v", cfg.Mounts)
	}

	if _, err := ParseArgs([]string{"opencode"}); err == nil {
		t.Fatal("expected usage error")
	}
	if _, err := ParseArgs([]string{"other", "."}); err == nil {
		t.Fatal("expected unknown agent error")
	}
	if _, err := ParseArgs([]string{"claude", "--scratch", "."}); err == nil {
		t.Fatal("expected unknown option error")
	}
	if _, err := ParseArgs([]string{"help"}); !errors.Is(err, ErrHelp) {
		t.Fatalf("help err = %v", err)
	}
}

func TestNameVM(t *testing.T) {
	if got := NameVM("/Users/me/projects/dotfiles", 1); got != "dotfiles-1" {
		t.Fatalf("got %q", got)
	}
	if got := NameVM("/tmp/my repo", 2); got != "my-repo-2" {
		t.Fatalf("got %q", got)
	}
}

func TestParseMount(t *testing.T) {
	m, err := ParseMount("~/x:/workspace/x:ro")
	if err != nil {
		t.Fatal(err)
	}
	if !m.ReadOnly || m.Source != "~/x" || m.Dest != "/workspace/x" {
		t.Fatalf("mount = %+v", m)
	}
	bare, err := ParseMount("/workspace/x")
	if err != nil || bare.Source != "/workspace/x" || bare.Dest != "/workspace/x" {
		t.Fatalf("bare mount = %+v, %v", bare, err)
	}
}

func TestDefaultSettings(t *testing.T) {
	settings, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings.Base.Image != defaultAgentBaseImage {
		t.Fatalf("base image = %q", settings.Base.Image)
	}
	if settings.Network.Policy != "public" || settings.Network.Strict {
		t.Fatalf("network = %+v", settings.Network)
	}
	if len(settings.Network.Allow) == 0 {
		t.Fatal("default allowlist is empty")
	}
	if len(settings.SSH.Keys) != 0 {
		t.Fatalf("ssh keys should have no defaults: %v", settings.SSH.Keys)
	}
	if len(settings.Agents.Enabled) != 2 || !settings.AgentEnabled(AgentClaude) || !settings.AgentEnabled(AgentOpencode) {
		t.Fatalf("agents = %v", settings.Agents.Enabled)
	}
	if settings.Tools.Node != "24" || settings.Tools.Python != "3.15" || settings.Tools.Go != "1.27" ||
		settings.Tools.Claude != "2" || settings.Tools.Opencode != "2" {
		t.Fatalf("tools = %+v", settings.Tools)
	}
	if settings.Resources.CPUs != 2 || settings.Resources.MemoryMiB != 4096 {
		t.Fatalf("resources = %+v", settings.Resources)
	}
	if len(settings.Mounts.Exclude) != 0 {
		t.Fatalf("mount excludes should have no defaults: %v", settings.Mounts.Exclude)
	}
}

func TestParseAgentsOverride(t *testing.T) {
	defaults, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings, err := parseSettings([]byte(`
[agents]
enabled = ["opencode"]
`), &defaults)
	if err != nil {
		t.Fatal(err)
	}
	if len(settings.Agents.Enabled) != 1 || settings.Agents.Enabled[0] != AgentOpencode {
		t.Fatalf("agents = %v", settings.Agents.Enabled)
	}
	if settings.AgentEnabled(AgentClaude) || !settings.AgentEnabled(AgentOpencode) {
		t.Fatal("agent enablement did not override defaults")
	}
	if _, err := parseSettings([]byte(`
[agents]
enabled = ["bogus"]
`), &defaults); err == nil {
		t.Fatal("expected unknown agent error")
	}
}

func TestParseSettingsOverride(t *testing.T) {
	defaults, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings, err := parseSettings([]byte(`
[base]
image = "debian:bookworm"

[network]
strict = true
allow = ["example.com:tcp:443", "github.com:tcp:443"]

[ssh]
keys = ["~/.ssh/github", "~/.ssh/work"]

[mounts]
exclude = [".env", "./secrets/", "config/app.env"]

[git]
config = "~/.gitconfig"

[resources]
cpus = 4
memory = "8G"

[tools]
node = "22"
python = "3.12"
go = "1.25"
claude = "2.1.357"
opencode = "2.6.7"
`), &defaults)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Git.Config != "~/.gitconfig" {
		t.Fatalf("git config = %q", settings.Git.Config)
	}
	if settings.Tools.Node != "22" || settings.Tools.Python != "3.12" || settings.Tools.Go != "1.25" ||
		settings.Tools.Claude != "2.1.357" || settings.Tools.Opencode != "2.6.7" {
		t.Fatalf("tools = %+v", settings.Tools)
	}
	if settings.Base.Image != "debian:bookworm" {
		t.Fatalf("base image = %q", settings.Base.Image)
	}
	if settings.Resources.CPUs != 4 || settings.Resources.MemoryMiB != 8192 {
		t.Fatalf("resources = %+v", settings.Resources)
	}
	if !settings.Network.Strict {
		t.Fatal("expected strict true override")
	}
	if len(settings.Network.Allow) != len(defaults.Network.Allow)+1 {
		t.Fatalf("allow = %+v", settings.Network.Allow)
	}
	if settings.Network.Allow[len(settings.Network.Allow)-1] != "example.com:tcp:443" {
		t.Fatalf("allow = %+v", settings.Network.Allow)
	}
	if settings.Network.Policy != "public" {
		t.Fatalf("policy = %q", settings.Network.Policy)
	}
	if len(settings.SSH.Keys) != 2 || settings.SSH.Keys[1] != "~/.ssh/work" {
		t.Fatalf("ssh keys = %v", settings.SSH.Keys)
	}
	if got, want := settings.Mounts.Exclude, []string{".env", "secrets/", "config/app.env"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("mount excludes = %v, want %v", got, want)
	}
}

func TestParseMemoryMiB(t *testing.T) {
	for input, want := range map[string]int{
		"4G":    4096,
		"4GB":   4096,
		"4GiB":  4096,
		"512M":  512,
		"2MiB":  2,
		"1024":  1024,
		"1.5G":  0,
		"bogus": 0,
	} {
		got, err := parseMemoryMiB(input)
		if want == 0 {
			if err == nil {
				t.Fatalf("parseMemoryMiB(%q) = %d, want error", input, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Fatalf("parseMemoryMiB(%q) = %d, %v; want %d", input, got, err, want)
		}
	}
}

func TestParseToolsOverridesDefaultsIndividually(t *testing.T) {
	defaults, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings, err := parseSettings([]byte(`
[tools]
node = "22"
`), &defaults)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Tools.Node != "22" {
		t.Fatalf("node = %q", settings.Tools.Node)
	}
	if settings.Tools.Python != defaults.Tools.Python || settings.Tools.Go != defaults.Tools.Go ||
		settings.Tools.Claude != defaults.Tools.Claude || settings.Tools.Opencode != defaults.Tools.Opencode {
		t.Fatalf("tools = %+v, want defaults for omitted entries", settings.Tools)
	}
	if _, err := parseSettings([]byte(`
[tools]
node = ""
`), &defaults); err == nil {
		t.Fatal("expected empty tool version to be rejected")
	}
}

func TestNetworkYAML(t *testing.T) {
	settings, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	out, err := settings.NetworkYAML()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"policy: public", "strict: false", "*.opencode.ai:tcp:443"} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestLoadProjectSettingsAddsNetworkAllow(t *testing.T) {
	host := pathHost{
		env:  map[string]string{"XDG_CONFIG_HOME": "/xdg/config"},
		home: "/home/u",
		files: map[string][]byte{
			"/xdg/config/sandy/config.toml": []byte(`
[network]
allow = ["user.example:tcp:443", "shared.example:tcp:443"]
`),
			"/project/.sandy/config.toml": []byte(`
[base]
image = "ignored:latest"

[network]
policy = "deny"
strict = true
allow = ["project.example:tcp:443", "shared.example:tcp:443"]
`),
		},
	}
	settings, err := LoadProjectSettings(host, "/project")
	if err != nil {
		t.Fatal(err)
	}
	if settings.Base.Image != defaultAgentBaseImage {
		t.Fatalf("project base image override was applied: %q", settings.Base.Image)
	}
	if settings.Network.Policy != "public" || settings.Network.Strict {
		t.Fatalf("project policy override was applied: %+v", settings.Network)
	}
	joined := strings.Join(settings.Network.Allow, "\n")
	for _, want := range []string{"user.example:tcp:443", "project.example:tcp:443"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in allowlist: %v", want, settings.Network.Allow)
		}
	}
	count := 0
	for _, entry := range settings.Network.Allow {
		if entry == "shared.example:tcp:443" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("shared.example appears %d times in allowlist: %v", count, settings.Network.Allow)
	}
}

func TestLoadProjectSettingsSupportsTopLevelAllow(t *testing.T) {
	host := pathHost{
		env:  map[string]string{"XDG_CONFIG_HOME": "/xdg/config"},
		home: "/home/u",
		files: map[string][]byte{
			"/project/.sandy/config.toml": []byte(`
allow = ["top-level.example:tcp:443"]
`),
		},
	}
	settings, err := LoadProjectSettings(host, "/project")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(settings.Network.Allow, "\n"), "top-level.example:tcp:443") {
		t.Fatalf("top-level project allow missing: %v", settings.Network.Allow)
	}
}

func TestNormalizeAllowEntries(t *testing.T) {
	got, err := normalizeAllowEntries([]string{
		"https://golangci-lint.run/install.sh",
		"http://example.internal:8080/path",
		"https://[2001:db8::1]:8443/",
		"https://localhost/",
		"example.com:tcp:443",
		"*.example.com",
		"https://api.github.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"golangci-lint.run:tcp:443",
		"example.internal:tcp:8080",
		"[2001:db8::1]:tcp:8443",
		"domain=localhost:tcp:443",
		"example.com:tcp:443",
		"*.example.com",
		"api.github.com:tcp:443",
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("entry %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestProjectNetworkAllowNormalizesURLs(t *testing.T) {
	host := pathHost{
		env:  map[string]string{"XDG_CONFIG_HOME": "/xdg/config"},
		home: "/home/u",
		files: map[string][]byte{
			"/project/.sandy/config.toml": []byte(`
[network]
allow = ["https://golangci-lint.run/install.sh"]
`),
		},
	}
	settings, err := LoadProjectSettings(host, "/project")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(settings.Network.Allow, "\n")
	if !strings.Contains(joined, "golangci-lint.run:tcp:443") {
		t.Fatalf("normalized project allow missing: %v", settings.Network.Allow)
	}
	if strings.Contains(joined, "https://") {
		t.Fatalf("URL leaked into allowlist: %v", settings.Network.Allow)
	}
}

func TestUserNetworkAllowNormalizesURLs(t *testing.T) {
	defaults, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings, err := parseSettings([]byte(`
[network]
allow = ["https://golangci-lint.run/install.sh", "https://github.com/"]
`), &defaults)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(settings.Network.Allow, "\n")
	if !strings.Contains(joined, "golangci-lint.run:tcp:443") {
		t.Fatalf("normalized user allow missing: %v", settings.Network.Allow)
	}
	count := 0
	for _, entry := range settings.Network.Allow {
		if entry == "github.com:tcp:443" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("github.com appears %d times in allowlist: %v", count, settings.Network.Allow)
	}
}

func TestLoadProjectSettingsRejectsInvalidProjectConfig(t *testing.T) {
	host := pathHost{
		env:  map[string]string{"XDG_CONFIG_HOME": "/xdg/config"},
		home: "/home/u",
		files: map[string][]byte{
			"/project/.sandy/config.toml": []byte("allow = ["),
		},
	}
	if _, err := LoadProjectSettings(host, "/project"); err == nil {
		t.Fatal("expected invalid project config error")
	}
}

func TestParseSettingsRejectsInvalidMountExclude(t *testing.T) {
	defaults, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseSettings([]byte(`
[mounts]
exclude = ["../outside"]
`), &defaults); err == nil {
		t.Fatal("expected invalid mounts.exclude pattern error")
	}
}

func TestParseSettingsRejectsUnknownKeys(t *testing.T) {
	defaults, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		toml string
		want string
	}{
		{
			name: "typo top-level section",
			toml: "[netwrok]\nallow = [\"example.com:tcp:443\"]\n",
			want: "netwrok.allow",
		},
		{
			name: "typo nested key",
			toml: "[network]\nalow = [\"example.com:tcp:443\"]\n",
			want: "network.alow",
		},
		{
			name: "unknown top-level key",
			toml: "bogus = true\n",
			want: "bogus",
		},
		{
			name: "unknown external plugin key",
			toml: "[plugins.ext]\nenabled = true\npath = \"~/bin/ext\"\npaths = \"~/bin/ext\"\n",
			want: "plugins.ext.paths",
		},
		{
			name: "unknown built-in plugin key",
			toml: "[plugins.plannotator]\nenabeld = true\n",
			want: "plugins.plannotator.enabeld",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parseSettings([]byte(test.toml), &defaults); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want contains %q", err, test.want)
			}
		})
	}
}

func TestParseSettingsAcceptsFullValidConfig(t *testing.T) {
	defaults, err := DefaultSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings, err := parseSettings([]byte(`
[agents]
enabled = ["claude", "opencode"]

[resources]
cpus = 4
memory = "8G"

[base]
image = "debian:bookworm"

[tools]
node = "22"
python = "3.12"
go = "1.25"
claude = "2.1.357"
opencode = "2.6.7"

[plugins.plannotator]
enabled = true

[plugins.ext]
enabled = true
path = "~/bin/ext"

[git]
config = "~/.gitconfig"

[ssh]
keys = ["~/.ssh/github"]

[mounts]
exclude = [".env"]

[network]
policy = "public"
strict = true
allow = ["example.com:tcp:443"]
`), &defaults)
	if err != nil {
		t.Fatal(err)
	}
	if !settings.PluginEnabled("plannotator") || !settings.PluginEnabled("ext") {
		t.Fatalf("plugins = %+v, want plannotator and ext enabled", settings.Plugins)
	}
	if ext := settings.Plugins["ext"]; ext.Path != "~/bin/ext" {
		t.Fatalf("ext plugin = %+v", ext)
	}
	if settings.Base.Image != "debian:bookworm" || settings.Resources.CPUs != 4 || settings.Tools.Node != "22" {
		t.Fatalf("settings = %+v", settings)
	}
}

func TestLoadProjectSettingsIgnoresProjectMountExcludes(t *testing.T) {
	host := pathHost{
		env:  map[string]string{"XDG_CONFIG_HOME": "/xdg/config"},
		home: "/home/u",
		files: map[string][]byte{
			"/xdg/config/sandy/config.toml": []byte(`
[mounts]
exclude = [".env"]
`),
			"/project/.sandy/config.toml": []byte(`
[mounts]
exclude = ["project-only", "*"]
`),
		},
	}
	settings, err := LoadProjectSettings(host, "/project")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := settings.Mounts.Exclude, []string{".env"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("mount excludes = %v, want only user config %v", got, want)
	}
}
