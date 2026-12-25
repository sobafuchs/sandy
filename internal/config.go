package sandy

import (
	"fmt"
	"path/filepath"
	"strings"
)

const OpencodeGuestPort = 49375

// Mount is an extra host folder or named volume mounted into the VM.
type Mount struct {
	Source   string
	Dest     string
	ReadOnly bool
}

// VMConfig is the input for a sandbox launch.
type VMConfig struct {
	Agent  Agent
	VMName string

	AssetsDir  string
	ProjectDir string

	Mounts map[string]MountSpec

	PlannotatorPort int
	OpencodePort    int
	BridgeDir       string
	SSHAgentSocket  string
	CPUs            int
	MemoryMiB       int
	DenySecrets     bool
}

// RestoreSpec builds the SDK restore request for this VM.
func (v VMConfig) RestoreSpec() RestoreSpec {
	env := sandboxEnv(v.Agent)
	env["PLANNOTATOR_PORT"] = fmt.Sprintf("%d", v.PlannotatorPort)

	mounts := map[string]MountSpec{}
	addSandboxMounts(mounts, v.Agent)
	if v.Agent == AgentOpencode {
		mounts["/root/.local/share/opencode"] = MountSpec{Kind: MountNamed, Source: "opencode-data-" + v.VMName}
		mounts["/root/.local/state/opencode"] = MountSpec{Kind: MountNamed, Source: "opencode-state-" + v.VMName}
	}
	mounts["/workspace"] = MountSpec{Kind: MountBind, Source: v.ProjectDir}
	mounts["/run/plannotator-browser"] = MountSpec{Kind: MountBind, Source: v.BridgeDir}
	for dest, spec := range v.Mounts {
		mounts[dest] = spec
	}

	ports := []PortSpec{{HostPort: v.PlannotatorPort, GuestPort: v.PlannotatorPort}}
	if v.Agent == AgentOpencode {
		ports = append(ports, PortSpec{HostPort: v.OpencodePort, GuestPort: OpencodeGuestPort})
	}
	var vsock []VsockSpec
	if v.DenySecrets {
		env["SANDY_DENY_SECRETS"] = "1"
	}
	if v.SSHAgentSocket != "" {
		env["SANDY_SSH_AUTH"] = "1"
		vsock = append(vsock, VsockSpec{HostSocket: v.SSHAgentSocket, Port: 3552})
	}

	return RestoreSpec{
		CPUs:       v.CPUs,
		MemoryMiB:  v.MemoryMiB,
		Restricted: true,
		Env:        env,
		Workdir:    "/workspace",
		Mounts:     mounts,
		Ports:      ports,
		Vsock:      vsock,
	}
}

func sandboxEnv(agent Agent) map[string]string {
	env := map[string]string{
		"GOPATH":               "/root/go",
		"NPM_CONFIG_PREFIX":    "/root/.npm-global",
		"PLANNOTATOR_DATA_DIR": "/root/.local/share/plannotator",
		"PLANNOTATOR_REMOTE":   "1",
		"PLANNOTATOR_URL_HOST": "localhost",
	}
	if agent == AgentClaude {
		env["CLAUDE_CONFIG_DIR"] = "/root/.claude"
		env["IS_SANDBOX"] = "1"
	}
	return env
}

func addSandboxMounts(mounts map[string]MountSpec, agent Agent) {
	mounts["/root/go"] = MountSpec{Kind: MountNamed, Source: "go-path"}
	mounts["/root/.cache/go-build"] = MountSpec{Kind: MountNamed, Source: "go-cache"}
	mounts["/root/.local/share/plannotator"] = MountSpec{Kind: MountNamed, Source: "plannotator-data"}
	mounts["/root/.local/state/mise"] = MountSpec{Kind: MountNamed, Source: "mise-state"}
	if agent == AgentClaude {
		mounts["/root/.claude"] = MountSpec{Kind: MountNamed, Source: "claude-config"}
		mounts["/root/.npm"] = MountSpec{Kind: MountNamed, Source: "claude-npm-cache"}
		return
	}
	mounts["/root/.config/opencode"] = MountSpec{Kind: MountNamed, Source: "opencode-config"}
	mounts["/root/.cache/opencode"] = MountSpec{Kind: MountNamed, Source: "opencode-cache"}
	mounts["/root/.npm"] = MountSpec{Kind: MountNamed, Source: "opencode-npm-cache"}
}

// NameVM builds the sandbox name: folder basename plus a slot number.
func NameVM(dir string, slot int) string {
	base := filepath.Base(dir)
	var b strings.Builder
	for _, r := range base {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
			b.WriteByte('-')
		}
	}
	name := strings.TrimRight(b.String(), "-")
	if name == "" {
		name = "vm"
	}
	return fmt.Sprintf("%s-%d", name, slot)
}

func loadGitConfig(host Host, path string) (string, error) {
	if path == "" {
		return "", nil
	}
	home, err := host.HomeDir()
	if err != nil {
		return "", err
	}
	resolved := expandHome(home, path)
	data, err := host.ReadFile(resolved)
	if err != nil {
		return "", fmt.Errorf("reading git config %q: %w", path, err)
	}
	return string(data), nil
}
