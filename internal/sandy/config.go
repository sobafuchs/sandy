package sandy

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// Mount is an extra host folder mounted into the VM.
type Mount struct {
	Source   string
	Dest     string
	ReadOnly bool
}

// NamedMount is a microsandbox named volume mounted at Dest.
type NamedMount struct {
	Name string
	Dest string
}

// FileMount is a host file mounted at Dest.
type FileMount struct {
	Source string
	Dest   string
}

// VMConfig is the input for a sandbox launch.
type VMConfig struct {
	Profile string
	Agent   Agent
	VMName  string

	AssetsDir string
	GitConfig string
	WorkMd    string

	Mounts []Mount

	PlannotatorPort int
	OpencodePort    int
	BridgeDir       string
	SSHAgentSocket  string

	RunArgs []string
}

func (v VMConfig) NetworkFile() string {
	if v.Agent == AgentClaude {
		return filepath.Join(v.AssetsDir, "claude-net.yaml")
	}
	return filepath.Join(v.AssetsDir, "opencode-net.yaml")
}

// BuildArgs produces the full `msb run` argument list, matching the bash port.
func (v VMConfig) BuildArgs() []string {
	args := []string{"run", "--name", v.VMName, "--replace"}
	if v.SSHAgentSocket != "" {
		args = append(args, "--vsock", v.SSHAgentSocket+":3552")
	}
	if v.Agent == AgentOpencode {
		args = append(args, "--port", fmt.Sprintf("127.0.0.1:%d:%d", v.OpencodePort, v.OpencodePort))
	}
	args = append(args,
		"--port", fmt.Sprintf("127.0.0.1:%d:%d", v.PlannotatorPort, v.PlannotatorPort),
		"--env", fmt.Sprintf("PLANNOTATOR_PORT=%d", v.PlannotatorPort),
		"--mount-dir", v.BridgeDir+":/run/plannotator-browser:rw",
	)

	args = append(args, v.sandboxArgs()...)

	if v.Agent == AgentOpencode {
		args = append(args,
			"--mount-named", "opencode-data-"+v.VMName+":/root/.local/share/opencode",
			"--mount-named", "opencode-state-"+v.VMName+":/root/.local/state/opencode",
		)
		authFile := filepath.Join(filepath.Dir(v.AssetsDir), "opencode-auth.json")
		args = append(args, "--mount-file", authFile+":/etc/opencode-auth.json:ro")
	}

	args = append(args, "--file", v.NetworkFile())
	args = append(args, "--mount-dir", "./:/workspace:rw", "--workdir", "/workspace")
	args = append(args, v.RunArgs...)

	for _, m := range v.Mounts {
		spec := m.Source + ":" + m.Dest
		if m.ReadOnly {
			spec += ":ro"
		}
		args = append(args, "-v", spec)
	}

	args = append(args, "--", "sh", "-lc", guestCommand(v.Agent))
	return args
}

func (v VMConfig) sandboxArgs() []string {
	args := []string{
		"--cpus", "2", "--memory", "2G",
		"--runtime-conf", filepath.Join(v.AssetsDir, "restricted.yaml"),
		"--mount-named", "go-path:/root/go",
		"--mount-named", "go-cache:/root/.cache/go-build",
	}

	if v.Agent == AgentClaude {
		args = append(args,
			"--mount-named", "claude-config:/root/.claude",
			"--mount-named", "claude-npm-cache:/root/.npm",
			"--mount-named", "plannotator-data:/root/.local/share/plannotator",
			"--mount-file", filepath.Join(v.AssetsDir, "plannotator-presenter.sh")+":/etc/plannotator-presenter.sh:ro",
			"--env", "CLAUDE_CONFIG_DIR=/root/.claude",
			"--env", "IS_SANDBOX=1",
			"--env", "GOPATH=/root/go",
			"--env", "NPM_CONFIG_PREFIX=/root/.npm-global",
			"--env", "PLANNOTATOR_DATA_DIR=/root/.local/share/plannotator",
			"--env", "PLANNOTATOR_REMOTE=1",
			"--env", "PLANNOTATOR_URL_HOST=localhost",
		)
		if v.Profile == ProfileWork && v.WorkMd != "" {
			args = append(args, "--mount-file", v.WorkMd+":/etc/claude-work.md:ro")
		}
		if v.Profile == ProfileWork {
			args = append(args,
				"--env", "GOPRIVATE=gitlab.com/organization/*",
				"--env", "GIT_CONFIG_COUNT=1",
				"--env", "GIT_CONFIG_KEY_0=url.git@gitlab.com:organization/.insteadOf",
				"--env", "GIT_CONFIG_VALUE_0=https://gitlab.com/organization/",
			)
		}
		if v.GitConfig != "" {
			args = append(args, "--mount-file", v.GitConfig+":/etc/gitconfig:ro")
		}
		return args
	}

	args = append(args,
		"--mount-named", "opencode-config:/root/.config/opencode",
		"--mount-named", "opencode-cache:/root/.cache/opencode",
		"--mount-named", "opencode-npm-cache:/root/.npm",
		"--mount-named", "plannotator-data:/root/.local/share/plannotator",
		"--mount-file", filepath.Join(v.AssetsDir, "plannotator-presenter.sh")+":/etc/plannotator-presenter.sh:ro",
		"--env", "GOPATH=/root/go",
		"--env", "NPM_CONFIG_PREFIX=/root/.npm-global",
		"--env", "PLANNOTATOR_DATA_DIR=/root/.local/share/plannotator",
		"--env", "PLANNOTATOR_REMOTE=1",
		"--env", "PLANNOTATOR_URL_HOST=localhost",
	)
	if v.GitConfig != "" {
		args = append(args, "--mount-file", v.GitConfig+":/etc/gitconfig:ro")
	}
	return args
}

// sandboxArgs is the provision-only subset shared by both agents.
func sandboxArgs(host Host, profile string, agent Agent, assetsDir string) ([]string, error) {
	home, err := host.HomeDir()
	if err != nil {
		return nil, err
	}
	v := VMConfig{
		Profile:   profile,
		Agent:     agent,
		AssetsDir: assetsDir,
	}
	if info, err := host.Stat(gitConfigPath(home, profile)); err == nil && !info.IsDir() {
		v.GitConfig = gitConfigPath(home, profile)
	}
	if profile == ProfileWork {
		if workMd, err := workMdPath(host); err == nil {
			if info, statErr := host.Stat(workMd); statErr == nil && !info.IsDir() {
				v.WorkMd = workMd
			}
		}
	}
	return v.sandboxArgs(), nil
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

// MountUnderWorkspace returns mounts whose destination sits inside /workspace.
func MountUnderWorkspace(mounts []Mount) []Mount {
	var out []Mount
	for _, m := range mounts {
		if m.Dest == "/workspace" || strings.HasPrefix(m.Dest, "/workspace/") {
			out = append(out, m)
		}
	}
	return out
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

// SortedKeys is a small helper for deterministic map iteration in tests.
func SortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
