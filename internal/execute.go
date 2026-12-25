package sandy

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// Execute runs the full sandbox lifecycle for the parsed command.
func Execute(ctx context.Context, cfg Config, host Host, engine Engine) error {
	projectDir, err := filepath.Abs(cfg.Dir)
	if err != nil {
		return err
	}
	settings, err := LoadProjectSettings(host, projectDir)
	if err != nil {
		return err
	}
	if !settings.AgentEnabled(cfg.Agent) {
		return fmt.Errorf("agent %s is not enabled in config.toml", cfg.Agent)
	}

	if err := engine.EnsureRuntime(ctx); err != nil {
		return err
	}

	assetsDir, err := AssetsDir(host)
	if err != nil {
		return err
	}

	if err := EnsureAgentBase(ctx, host, engine, settings.Base.Image, settings.Agents.Enabled, settings.Tools, settings.Resources, assetsDir); err != nil {
		return err
	}
	gitConfig, err := loadGitConfig(host, settings.Git.Config)
	if err != nil {
		return err
	}
	if err := ProvisionAgent(ctx, host, engine, cfg.Agent, assetsDir, gitConfig, settings.Resources); err != nil {
		return err
	}

	networkYAML, err := settings.NetworkYAML()
	if err != nil {
		return err
	}

	extraMounts := map[string]MountSpec{}
	for _, spec := range cfg.Mounts {
		m, err := ParseMount(spec)
		if err != nil {
			return err
		}
		dest, mountSpec, err := resolveMount(host, m)
		if err != nil {
			return err
		}
		extraMounts[dest] = mountSpec
	}

	sshSocket, err := setupSSHAgent(host, cfg.Agent, settings.SSH.Keys)
	if err != nil {
		return err
	}

	if cfg.Agent == AgentOpencode {
		prepareOpencodeAuth(ctx, host)
	}

	claim, inherited, err := claimFromEnv(host)
	if err != nil {
		return err
	}
	if !inherited {
		opencodePortCheck := 0
		if cfg.Agent == AgentOpencode {
			opencodePortCheck = OpencodeGuestPort
		}
		cacheDir, err := CacheDir(host)
		if err != nil {
			return err
		}
		bridgeRoot := filepath.Join(cacheDir, "plannotator-browser")
		claim, err = ClaimPort(host, bridgeRoot, opencodePortCheck)
		if err != nil {
			return err
		}
		defer claim.Cleanup(host)
	}

	WatchBridge(ctx, host, claim.BridgeDir)
	if cfg.Agent == AgentOpencode {
		host.Printf("OpenCode: http://localhost:%d\n", claim.OpencodePort)
	}

	vmName := NameVM(projectDir, claim.Port-plannotatorPortStart+1)
	vm := VMConfig{
		Agent:           cfg.Agent,
		VMName:          vmName,
		AssetsDir:       assetsDir,
		ProjectDir:      projectDir,
		Mounts:          extraMounts,
		PlannotatorPort: claim.Port,
		OpencodePort:    claim.OpencodePort,
		BridgeDir:       claim.BridgeDir,
		SSHAgentSocket:  sshSocket,
		CPUs:            settings.Resources.CPUs,
		MemoryMiB:       settings.Resources.MemoryMiB,
		DenySecrets:     host.Getenv("_SANDY_SANDBOXED") == "1",
	}

	sb, err := engine.LaunchSandbox(
		ctx,
		baseName(),
		vmName,
		vm.RestoreSpec(),
		networkYAML,
		filepath.Join(assetsDir, "restricted.yaml"),
	)
	if err != nil {
		return err
	}
	defer func() {
		_ = sb.Destroy(context.Background())
		_ = sb.Close()
	}()

	if err := copyGuestFiles(ctx, host, sb, cfg.Agent, assetsDir, gitConfig, true); err != nil {
		return err
	}

	code, err := sb.AttachShell(ctx, guestCommand(cfg.Agent), "/workspace")
	if err != nil {
		return err
	}
	if code != 0 {
		return &ExitError{Code: code}
	}
	return nil
}

func claimFromEnv(host Host) (*Claim, bool, error) {
	portText := host.Getenv("_SANDY_CLAIM_PORT")
	if portText == "" {
		return nil, false, nil
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return nil, false, fmt.Errorf("invalid inherited claim port: %w", err)
	}
	opencodePortText := host.Getenv("_SANDY_CLAIM_OPENCODE_PORT")
	opencodePort, err := strconv.Atoi(opencodePortText)
	if err != nil {
		return nil, false, fmt.Errorf("invalid inherited opencode port: %w", err)
	}
	return &Claim{
		Port:         port,
		OpencodePort: opencodePort,
		BridgeRoot:   host.Getenv("_SANDY_BRIDGE_ROOT"),
		BridgeDir:    host.Getenv("_SANDY_BRIDGE_DIR"),
		PIDFile:      host.Getenv("_SANDY_PID_FILE"),
	}, true, nil
}

func resolveMount(host Host, m Mount) (string, MountSpec, error) {
	source := m.Source
	if strings.HasPrefix(source, "~/") {
		home, err := host.HomeDir()
		if err != nil {
			return "", MountSpec{}, err
		}
		source = filepath.Join(home, strings.TrimPrefix(source, "~/"))
	}
	if isPathMount(source) {
		abs, err := filepath.Abs(source)
		if err != nil {
			return "", MountSpec{}, err
		}
		return m.Dest, MountSpec{Kind: MountBind, Source: abs, Readonly: m.ReadOnly}, nil
	}
	return m.Dest, MountSpec{Kind: MountNamed, Source: source, Readonly: m.ReadOnly}, nil
}

func isPathMount(source string) bool {
	return source == "." || source == ".." || source == "~" ||
		strings.HasPrefix(source, "./") || strings.HasPrefix(source, "../") ||
		strings.HasPrefix(source, "/") || strings.HasPrefix(source, "~/")
}

func setupSSHAgent(host Host, agent Agent, keys []string) (string, error) {
	if len(keys) == 0 {
		return "", nil
	}
	home, err := host.HomeDir()
	if err != nil {
		return "", err
	}
	sshDir := filepath.Join(home, ".ssh")
	if err := host.MkdirAll(sshDir, 0o700); err != nil {
		return "", err
	}

	socketName := "sandbox-agent.sock"
	if agent == AgentOpencode {
		socketName = "opencode-agent.sock"
	}
	socket := filepath.Join(sshDir, socketName)

	env := []string{"SSH_AUTH_SOCK=" + socket}
	if _, err := host.Output(context.Background(), Cmd{Path: "ssh-add", Args: []string{"-l"}, Env: env}); err == nil {
		return socket, nil
	}

	keyPaths := make([]string, 0, len(keys))
	for _, key := range keys {
		keyPath := expandHome(home, key)
		info, statErr := host.Stat(keyPath)
		if statErr != nil || info.IsDir() {
			return "", fmt.Errorf("ssh key %q not found", key)
		}
		keyPaths = append(keyPaths, keyPath)
	}

	_ = host.RemoveAll(socket)
	if _, err := host.Output(context.Background(), Cmd{Path: "ssh-agent", Args: []string{"-a", socket}}); err != nil {
		return "", fmt.Errorf("failed to start ssh-agent: %w", err)
	}
	for _, keyPath := range keyPaths {
		if _, err := host.Output(context.Background(), Cmd{Path: "ssh-add", Args: []string{keyPath}, Env: env}); err != nil {
			return "", fmt.Errorf("failed to add ssh key %s: %w", keyPath, err)
		}
	}
	return socket, nil
}

func expandHome(home, path string) string {
	if path == "~" {
		return home
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(home, strings.TrimPrefix(path, "~/"))
	}
	if path == "$HOME" || path == "${HOME}" {
		return home
	}
	path = strings.ReplaceAll(path, "${HOME}", home)
	path = strings.ReplaceAll(path, "$HOME", home)
	return path
}

// prepareOpencodeAuth exports host OpenCode auth into the cache file the VM imports.
func prepareOpencodeAuth(ctx context.Context, host Host) {
	cacheDir, err := CacheDir(host)
	if err != nil {
		return
	}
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
