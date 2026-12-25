package sandy

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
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
	plugins, err := BuiltinPlugins().Resolve(host, settings.Plugins)
	if err != nil {
		return err
	}
	excludePatterns, err := ParseExcludePatterns(settings.Mounts.Exclude)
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

	if err := EnsureAgentBase(ctx, host, engine, settings.Base.Image, settings.Agents.Enabled, settings.Tools, settings.Resources, assetsDir, plugins); err != nil {
		return err
	}
	gitConfig, err := loadGitConfig(ctx, host, settings.Git.Config)
	if err != nil {
		return err
	}
	if err := ProvisionAgent(ctx, host, engine, cfg.Agent, assetsDir, gitConfig, settings.Resources, plugins); err != nil {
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

	cacheDir, err := CacheDir(host)
	if err != nil {
		return err
	}

	allocator := NewAllocator(host, cacheDir)
	defer allocator.ReleaseAll()
	slotClaim, err := allocator.ClaimSlot(SlotRequest{
		Ports: func(slot int) []int {
			if cfg.Agent == AgentOpencode {
				return []int{opencodeHostStart + slot - 1}
			}
			return nil
		},
	})
	if err != nil {
		return err
	}

	pluginEnv := map[string]string{}
	pluginMounts := map[string]MountSpec{}
	var pluginPorts []PortSpec
	var pluginFiles []GuestFile
	var launches []LaunchContribution
	for _, plugin := range plugins {
		launch, launchErr := plugin.Launch(LaunchContext{
			Host:       host,
			Agent:      cfg.Agent,
			ProjectDir: projectDir,
			CacheDir:   cacheDir,
			Allocator:  allocator,
		})
		if launchErr != nil {
			return launchErr
		}
		launches = append(launches, launch)
		for key, value := range launch.Env {
			pluginEnv[key] = value
		}
		for dest, mount := range launch.Mounts {
			pluginMounts[dest] = mount
		}
		pluginPorts = append(pluginPorts, launch.Ports...)
		pluginFiles = append(pluginFiles, launch.Files...)
	}
	for _, launch := range launches {
		if launch.Watch != nil {
			launch.Watch(ctx, host)
		}
	}

	opencodeHostPort := 0
	if cfg.Agent == AgentOpencode {
		opencodeHostPort = opencodeHostStart + slotClaim.Slot - 1
		host.Printf("OpenCode: http://localhost:%d\n", opencodeHostPort)
	}

	vmName := NameVM(projectDir, slotClaim.Slot)
	vm := VMConfig{
		Agent:          cfg.Agent,
		VMName:         vmName,
		AssetsDir:      assetsDir,
		ProjectDir:     projectDir,
		Mounts:         extraMounts,
		PluginEnv:      pluginEnv,
		PluginMounts:   pluginMounts,
		PluginPorts:    pluginPorts,
		OpencodePort:   opencodeHostPort,
		SSHAgentSocket: sshSocket,
		CPUs:           settings.Resources.CPUs,
		MemoryMiB:      settings.Resources.MemoryMiB,
	}

	spec := vm.RestoreSpec()
	masks, err := PlanMountMasks(host, spec.Mounts, excludePatterns)
	if err != nil {
		return err
	}
	sb, err := engine.LaunchSandbox(
		ctx,
		baseName(),
		vmName,
		spec,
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

	if len(masks) > 0 {
		code, err := sb.RunScript(ctx, MountMaskScript(masks), func(s string) { host.Printf("%s", s) }, func(s string) { host.PrintfErr("%s", s) })
		if err != nil {
			return fmt.Errorf("applying mount excludes: %w", err)
		}
		if code != 0 {
			return fmt.Errorf("applying mount excludes failed (exit %d)", code)
		}
	}

	if err := copyGuestFiles(ctx, host, sb, cfg.Agent, gitConfig, true, pluginFiles); err != nil {
		return err
	}

	code, err := sb.AttachShell(ctx, guestCommand(cfg.Agent), "/workspace")
	if err != nil {
		return err
	}
	if code != 0 {
		return &ExitError{Code: code}
	}
	// Best-effort: the launch succeeded, so remembering the agent for a bare
	// `sandy` must not turn that success into a failure.
	_ = recordLastAgent(host, cfg.Agent)
	return nil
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
		if socket := host.Getenv("SSH_AUTH_SOCK"); socket != "" {
			if info, err := host.Stat(socket); err == nil && !info.IsDir() && info.Mode()&fs.ModeSocket != 0 {
				return socket, nil
			}
		}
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

const noOpencodeAuthHint = "No host OpenCode auth found; first login happens inside the sandbox and persists.\n"

// prepareOpencodeAuth exports host OpenCode auth into the cache file the VM imports.
func prepareOpencodeAuth(ctx context.Context, host Host) {
	cacheDir, err := CacheDir(host)
	if err != nil {
		host.Printf("%s", noOpencodeAuthHint)
		return
	}
	authFile := filepath.Join(cacheDir, "opencode-auth.json")
	if _, err := host.LookPath("opencode"); err != nil {
		host.Printf("%s", noOpencodeAuthHint)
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
	if info, err := host.Stat(authFile); err == nil && info.Size() > int64(len("[]\n")) {
		if data, err := host.ReadFile(authFile); err == nil && strings.Contains(string(data), `"integrationID"`) {
			return
		}
		host.Printf("%s", noOpencodeAuthHint)
		return
	}
	_ = host.WriteFile(authFile, []byte("[]\n"), 0o600)
	host.Printf("%s", noOpencodeAuthHint)
}
