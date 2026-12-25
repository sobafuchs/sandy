package sandy

import (
	"context"
	"testing"
)

func TestLoadGitConfigExpandsHome(t *testing.T) {
	host := pathHost{
		env:   map[string]string{},
		home:  "/Users/u",
		files: map[string][]byte{"/Users/u/.gitconfig": []byte("[user]\n\tname = Test\n")},
	}
	for _, path := range []string{"~/.gitconfig", "$HOME/.gitconfig", "${HOME}/.gitconfig"} {
		got, err := loadGitConfig(context.Background(), host, path)
		if err != nil {
			t.Fatalf("loadGitConfig(%q): %v", path, err)
		}
		if want := "[user]\n\tname = Test\n"; got != want {
			t.Fatalf("loadGitConfig(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestRestoreSpecClaude(t *testing.T) {
	vm := VMConfig{
		Agent:      AgentClaude,
		VMName:     "dotfiles-1",
		ProjectDir: "/host/dotfiles",
		Mounts:     map[string]MountSpec{"/workspace/extra": {Kind: MountBind, Source: "/host/extra"}},
		PluginEnv: map[string]string{
			"PLANNOTATOR_PORT":     "19432",
			"PLANNOTATOR_DATA_DIR": "/root/.local/share/plannotator",
		},
		PluginMounts: map[string]MountSpec{
			"/root/.local/share/plannotator": {Kind: MountNamed, Source: "plannotator-data"},
			"/run/plannotator-browser":       {Kind: MountBind, Source: "/home/u/.cache/sandy/plannotator-browser/19432"},
		},
		PluginPorts:    []PortSpec{{HostPort: 19432, GuestPort: 19432}},
		SSHAgentSocket: "/home/u/.ssh/sandbox-agent.sock",
		CPUs:           2,
		MemoryMiB:      4096,
	}
	spec := vm.RestoreSpec()

	if spec.Workdir != "/workspace" {
		t.Fatalf("workdir = %q", spec.Workdir)
	}
	if spec.CPUs != 2 || spec.MemoryMiB != 4096 || !spec.Restricted {
		t.Fatalf("resources = %+v", spec)
	}
	if len(spec.Ports) != 1 || spec.Ports[0] != (PortSpec{HostPort: 19432, GuestPort: 19432}) {
		t.Fatalf("ports = %+v", spec.Ports)
	}
	if len(spec.Vsock) != 1 || spec.Vsock[0] != (VsockSpec{HostSocket: "/home/u/.ssh/sandbox-agent.sock", Port: 3552}) {
		t.Fatalf("vsock = %+v", spec.Vsock)
	}
	if spec.Env["PLANNOTATOR_PORT"] != "19432" || spec.Env["IS_SANDBOX"] != "1" || spec.Env["SANDY_SSH_AUTH"] != "1" {
		t.Fatalf("env = %+v", spec.Env)
	}
	if _, ok := spec.Env["SANDY_DENY_SECRETS"]; ok {
		t.Fatal("unexpected SANDY_DENY_SECRETS env")
	}
	if _, ok := spec.Env["GOPRIVATE"]; ok {
		t.Fatal("unexpected GOPRIVATE env")
	}
	if m := spec.Mounts["/workspace"]; m.Kind != MountBind || m.Source != "/host/dotfiles" {
		t.Fatalf("workspace mount = %+v", m)
	}
	if m := spec.Mounts["/workspace/extra"]; m.Kind != MountBind || m.Source != "/host/extra" {
		t.Fatalf("extra mount = %+v", m)
	}
	if m := spec.Mounts["/root/.claude"]; m.Kind != MountNamed || m.Source != "claude-config" {
		t.Fatalf("claude volume = %+v", m)
	}
	if m := spec.Mounts["/root/.local/state/mise"]; m.Kind != MountNamed || m.Source != "mise-state" {
		t.Fatalf("mise state volume = %+v", m)
	}
	if _, ok := spec.Mounts["/root/.config/opencode"]; ok {
		t.Fatal("claude should not mount opencode config")
	}
	if _, ok := spec.Mounts["/root/.local/share/opencode"]; ok {
		t.Fatal("claude should not mount opencode data")
	}
}

func TestRestoreSpecOpencode(t *testing.T) {
	vm := VMConfig{
		Agent:      AgentOpencode,
		VMName:     "foo-2",
		ProjectDir: "/host/foo",
		PluginEnv: map[string]string{
			"PLANNOTATOR_PORT":     "19433",
			"PLANNOTATOR_DATA_DIR": "/root/.local/share/plannotator",
		},
		PluginMounts: map[string]MountSpec{
			"/root/.local/share/plannotator": {Kind: MountNamed, Source: "plannotator-data"},
			"/run/plannotator-browser":       {Kind: MountBind, Source: "/home/u/.cache/sandy/plannotator-browser/19433"},
		},
		PluginPorts:    []PortSpec{{HostPort: 19433, GuestPort: 19433}},
		OpencodePort:   49376,
		SSHAgentSocket: "/home/u/.ssh/opencode-agent.sock",
		CPUs:           2,
		MemoryMiB:      4096,
	}
	spec := vm.RestoreSpec()

	if len(spec.Ports) != 2 {
		t.Fatalf("ports = %+v", spec.Ports)
	}
	if spec.Ports[0] != (PortSpec{HostPort: 19433, GuestPort: 19433}) {
		t.Fatalf("plannotator port = %+v", spec.Ports[0])
	}
	if spec.Ports[1] != (PortSpec{HostPort: 49376, GuestPort: 49375}) {
		t.Fatalf("opencode port = %+v", spec.Ports[1])
	}
	if m := spec.Mounts["/root/.local/share/opencode"]; m.Kind != MountNamed || m.Source != "opencode-data-foo-2" {
		t.Fatalf("opencode data mount = %+v", m)
	}
	if m := spec.Mounts["/root/.local/state/opencode"]; m.Kind != MountNamed || m.Source != "opencode-state-foo-2" {
		t.Fatalf("opencode state mount = %+v", m)
	}
	if _, ok := spec.Mounts["/root/.claude"]; ok {
		t.Fatal("opencode should not mount claude config")
	}
	if spec.Env["CLAUDE_CONFIG_DIR"] != "" {
		t.Fatal("opencode should not set claude config env")
	}
}
