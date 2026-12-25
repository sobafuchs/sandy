package sandy

import (
	"strings"
	"testing"
)

func TestBuildClaudeArgs(t *testing.T) {
	vm := VMConfig{
		Profile:         ProfileWork,
		Agent:           AgentClaude,
		VMName:          "dotfiles-1",
		AssetsDir:       "/home/u/.cache/microsandbox/sandy",
		GitConfig:       "/home/u/.config/sandy/gitconfig-work",
		WorkMd:          "/home/u/claude/CLAUDE.work.md",
		PlannotatorPort: 19432,
		BridgeDir:       "/home/u/.cache/microsandbox/plannotator-browser/19432",
		SSHAgentSocket:  "/home/u/.ssh/sandbox-agent.sock",
		RunArgs:         []string{"--from-snapshot", "agent-base-work"},
	}
	args := strings.Join(vm.BuildArgs(), " ")
	checks := []string{
		"run --name dotfiles-1 --replace",
		"--port 127.0.0.1:19432:19432",
		"--env PLANNOTATOR_PORT=19432",
		"--mount-dir ./:/workspace:rw --workdir /workspace",
		"--mount-file /home/u/claude/CLAUDE.work.md:/etc/claude-work.md:ro",
		"--file /home/u/.cache/microsandbox/sandy/claude-net.yaml",
		"--vsock /home/u/.ssh/sandbox-agent.sock:3552",
		"claude --dangerously-skip-permissions",
	}
	for _, want := range checks {
		if !strings.Contains(args, want) {
			t.Fatalf("missing %q in %s", want, args)
		}
	}
	if !strings.HasPrefix(args, "run --name dotfiles-1 --replace --vsock /home/u/.ssh/sandbox-agent.sock:3552 ") {
		t.Fatalf("args = %s", args)
	}
	if strings.Contains(args, "127.0.0.1:49375:49375") {
		t.Fatal("claude should not publish the opencode port")
	}
}

func TestBuildOpencodeArgs(t *testing.T) {
	vm := VMConfig{
		Profile:         ProfilePersonal,
		Agent:           AgentOpencode,
		VMName:          "foo-2",
		AssetsDir:       "/home/u/.cache/microsandbox/sandy",
		GitConfig:       "/home/u/.config/sandy/gitconfig",
		PlannotatorPort: 19433,
		OpencodePort:    49376,
		BridgeDir:       "/home/u/.cache/microsandbox/plannotator-browser/19433",
		SSHAgentSocket:  "/home/u/.ssh/opencode-agent.sock",
		RunArgs:         []string{"--from-snapshot", "agent-base-personal"},
	}
	args := strings.Join(vm.BuildArgs(), " ")
	for _, want := range []string{
		"--port 127.0.0.1:49376:49376",
		"--port 127.0.0.1:19433:19433",
		"--mount-named opencode-data-foo-2:/root/.local/share/opencode",
		"--mount-file /home/u/.cache/microsandbox/opencode-auth.json:/etc/opencode-auth.json:ro",
		"--file /home/u/.cache/microsandbox/sandy/opencode-net.yaml",
		"exec opencode",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("missing %q in %s", want, args)
		}
	}
}
