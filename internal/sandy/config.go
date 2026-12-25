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
	Profile string
	Agent   Agent
	VMName  string

	AssetsDir  string
	ProjectDir string

	Mounts map[string]MountSpec

	PlannotatorPort int
	OpencodePort    int
	BridgeDir       string
	SSHAgentSocket  string
	Network         *NetworkConfig
}

// RestoreSpec builds the SDK restore request for this VM.
func (v VMConfig) RestoreSpec() RestoreSpec {
	env := sandboxEnv(v.Profile, v.Agent)
	env["PLANNOTATOR_PORT"] = fmt.Sprintf("%d", v.PlannotatorPort)

	mounts := map[string]MountSpec{}
	addSandboxMounts(mounts, v.Profile, v.Agent)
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
	if v.SSHAgentSocket != "" {
		vsock = append(vsock, VsockSpec{HostSocket: v.SSHAgentSocket, Port: 3552})
	}

	return RestoreSpec{
		CPUs:       2,
		MemoryMiB:  2048,
		Restricted: true,
		Env:        env,
		Workdir:    "/workspace",
		Network:    v.Network,
		Mounts:     mounts,
		Ports:      ports,
		Vsock:      vsock,
	}
}

func sandboxEnv(profile string, agent Agent) map[string]string {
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
		if profile == ProfileWork {
			env["GOPRIVATE"] = "gitlab.com/organization/*"
			env["GIT_CONFIG_COUNT"] = "1"
			env["GIT_CONFIG_KEY_0"] = "url.git@gitlab.com:organization/.insteadOf"
			env["GIT_CONFIG_VALUE_0"] = "https://gitlab.com/organization/"
		}
	}
	return env
}

func addSandboxMounts(mounts map[string]MountSpec, profile string, agent Agent) {
	mounts["/root/go"] = MountSpec{Kind: MountNamed, Source: "go-path"}
	mounts["/root/.cache/go-build"] = MountSpec{Kind: MountNamed, Source: "go-cache"}
	mounts["/root/.local/share/plannotator"] = MountSpec{Kind: MountNamed, Source: "plannotator-data"}
	if agent == AgentClaude {
		mounts["/root/.claude"] = MountSpec{Kind: MountNamed, Source: "claude-config"}
		mounts["/root/.npm"] = MountSpec{Kind: MountNamed, Source: "claude-npm-cache"}
		return
	}
	mounts["/root/.config/opencode"] = MountSpec{Kind: MountNamed, Source: "opencode-config"}
	mounts["/root/.cache/opencode"] = MountSpec{Kind: MountNamed, Source: "opencode-cache"}
	mounts["/root/.npm"] = MountSpec{Kind: MountNamed, Source: "opencode-npm-cache"}
}

func gitConfigPath(home, profile string) string {
	name := "gitconfig"
	if profile == ProfileWork {
		name = "gitconfig-work"
	}
	return filepath.Join(home, ".config", "sandy", name)
}

// claudeConfigDir uses CLAUDE_CONFIG_DIR when exported, else ~/.claude.
func claudeConfigDir(host Host) (string, error) {
	if dir := host.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir, nil
	}
	home, err := host.HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude"), nil
}

func workMdPath(host Host) (string, error) {
	dir, err := claudeConfigDir(host)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "CLAUDE.work.md"), nil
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

func networkFile(assetsDir string, agent Agent) string {
	if agent == AgentClaude {
		return filepath.Join(assetsDir, "claude-net.yaml")
	}
	return filepath.Join(assetsDir, "opencode-net.yaml")
}
