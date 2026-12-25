package sandy

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Execute runs the full sandbox lifecycle for the parsed command.
func Execute(ctx context.Context, cfg Config, host Host) error {
	profile, err := ResolveProfile(host.Getenv)
	if err != nil {
		return err
	}

	if _, err := host.LookPath("sandbox-exec"); err != nil {
		return errors.New("sandbox-exec not found, can't keep .env files out of the VM")
	}

	assetsDir, err := AssetsDir(host)
	if err != nil {
		return err
	}

	runArgs := BaseRunArgs(ctx, host, baseName(profile))
	if err := EnsureAgentBase(ctx, host, profile, assetsDir, runArgs); err != nil {
		return err
	}
	if err := ProvisionAgent(ctx, host, profile, cfg.Agent, assetsDir, runArgs); err != nil {
		return err
	}

	projectDir, err := filepath.Abs(cfg.Dir)
	if err != nil {
		return err
	}

	var mounts []Mount
	for _, spec := range cfg.Mounts {
		m, err := ParseMount(spec)
		if err != nil {
			return err
		}
		source, err := ResolveMountSource(host, m.Source)
		if err != nil {
			return err
		}
		if source != cfg.Dir {
			absSource, absErr := filepath.Abs(source)
			if absErr == nil {
				source = absSource
			}
		}
		m.Source = source
		mounts = append(mounts, m)
	}

	sshSocket, err := setupSSHAgent(host, cfg.Agent)
	if err != nil {
		return err
	}

	home, err := host.HomeDir()
	if err != nil {
		return err
	}
	bridgeRoot := filepath.Join(home, ".cache", "microsandbox", "plannotator-browser")
	opencodeGuestPort := 0
	if cfg.Agent == AgentOpencode {
		opencodeGuestPort = 49375
		prepareOpencodeAuth(ctx, host, home)
	}

	claim, err := ClaimPort(host, bridgeRoot, opencodeGuestPort)
	if err != nil {
		return err
	}
	defer claim.Cleanup(host)

	WatchBridge(ctx, host, claim.BridgeDir)
	if cfg.Agent == AgentOpencode {
		host.Printf("OpenCode: http://localhost:%d\n", claim.OpencodePort)
	}

	vmName := NameVM(projectDir, claim.Port-plannotatorPortStart+1)
	vm := VMConfig{
		Profile:         profile,
		Agent:           cfg.Agent,
		VMName:          vmName,
		AssetsDir:       assetsDir,
		Mounts:          mounts,
		PlannotatorPort: claim.Port,
		OpencodePort:    claim.OpencodePort,
		BridgeDir:       claim.BridgeDir,
		SSHAgentSocket:  sshSocket,
		RunArgs:         runArgs,
	}
	if info, err := host.Stat(gitConfigPath(home, profile)); err == nil && !info.IsDir() {
		vm.GitConfig = gitConfigPath(home, profile)
	}
	if profile == ProfileWork {
		workMd := filepath.Join(home, ".local", "share", "sandy", "claude", "CLAUDE.work.md")
		if info, err := host.Stat(workMd); err == nil && !info.IsDir() {
			vm.WorkMd = workMd
		}
	}

	denySecrets := filepath.Join(assetsDir, "deny-secrets.sb")
	msbArgs := []string{"-f", denySecrets, "msb"}
	msbArgs = append(msbArgs, vm.BuildArgs()...)

	var env []string
	if opencodeGuestPort != 0 {
		env = []string{"OPENCODE_GUEST_PORT=" + itoaOrEmpty(opencodeGuestPort)}
	}
	err = host.Run(ctx, Cmd{
		Path: "sandbox-exec",
		Args: msbArgs,
		Env:  env,
	})
	cleanupVM(host, vmName)
	return err
}

func itoaOrEmpty(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%d", n)
}

func cleanupVM(host Host, name string) {
	_, _ = host.Output(context.Background(), Cmd{Path: "msb", Args: []string{"rm", "--force", name}})
}

// setupSSHAgent starts a dedicated agent holding only the profile's keys.
func setupSSHAgent(host Host, agent Agent) (string, error) {
	home, err := host.HomeDir()
	if err != nil {
		return "", err
	}

	keys := []string{"gitlab"}
	socketName := "sandbox-agent.sock"
	if agent == AgentOpencode {
		keys = []string{"github", "homelab"}
		socketName = "opencode-agent.sock"
	}
	socket := filepath.Join(home, ".ssh", socketName)

	env := []string{"SSH_AUTH_SOCK=" + socket}
	if _, err := host.Output(context.Background(), Cmd{Path: "ssh-add", Args: []string{"-l"}, Env: env}); err == nil {
		return socket, nil
	}

	_ = host.RemoveAll(socket)
	if _, err := host.Output(context.Background(), Cmd{Path: "ssh-agent", Args: []string{"-a", socket}}); err != nil {
		return "", fmt.Errorf("failed to start ssh-agent: %w", err)
	}

	added := 0
	for _, key := range keys {
		keyPath := filepath.Join(home, ".ssh", key)
		info, statErr := host.Stat(keyPath)
		if statErr != nil || info.IsDir() {
			continue
		}
		if _, err := host.Output(context.Background(), Cmd{Path: "ssh-add", Args: []string{keyPath}, Env: env}); err != nil {
			return "", err
		}
		added++
	}
	if added == 0 {
		return "", errors.New("no host SSH keys found for sandbox")
	}
	return socket, nil
}

// prepareOpencodeAuth exports host OpenCode auth into the cache file the VM imports.
func prepareOpencodeAuth(ctx context.Context, host Host, home string) {
	cacheDir := filepath.Join(home, ".cache", "microsandbox")
	authFile := filepath.Join(cacheDir, "opencode-auth.json")
	if _, err := host.LookPath("opencode"); err != nil {
		return
	}
	var auth string
	if out, err := host.Output(ctx, Cmd{Path: "opencode", Args: []string{"auth", "export"}}); err == nil {
		auth = strings.TrimSpace(out)
	}
	_ = host.MkdirAll(cacheDir, 0o755)
	if strings.Contains(auth, `"integrationID"`) {
		_ = host.WriteFile(authFile, []byte(auth+"\n"), 0o600)
		return
	}
	if info, err := host.Stat(authFile); err != nil || info.Size() == 0 {
		_ = host.WriteFile(authFile, []byte("[]\n"), 0o600)
	}
}
