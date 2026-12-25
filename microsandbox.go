package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	m "github.com/superradcompany/microsandbox/sdk/go"

	"github.com/sobafuchs/sandy/internal"
)

type sdkEngine struct {
	home       string
	configPath string
	msbPath    string
}

// newSDKEngine wraps the microsandbox SDK and confines all of its runtime,
// cache, and config state to sandy's own directories.
func newSDKEngine(host sandy.Host) (*sdkEngine, error) {
	home, err := sandy.RuntimeDir(host)
	if err != nil {
		return nil, err
	}
	if err := host.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	configPath := filepath.Join(home, "config.json")
	if err := configureMicrosandboxEnv(home, configPath); err != nil {
		return nil, err
	}
	return &sdkEngine{home: home, configPath: configPath}, nil
}

// newSDKEngineForDoctor builds an engine for read-only snapshot checks
// without creating the runtime directory or installing anything.
func newSDKEngineForDoctor(host sandy.Host) (*sdkEngine, error) {
	home, err := sandy.RuntimeDir(host)
	if err != nil {
		return nil, err
	}
	configPath := filepath.Join(home, "config.json")
	if err := configureMicrosandboxEnv(home, configPath); err != nil {
		return nil, err
	}
	return &sdkEngine{home: home, configPath: configPath}, nil
}

func configureMicrosandboxEnv(home, configPath string) error {
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "MSB_") {
			if err := os.Unsetenv(key); err != nil {
				return err
			}
		}
	}
	if err := os.Setenv("MSB_HOME", home); err != nil {
		return err
	}
	return os.Setenv("MSB_CONFIG_PATH", configPath)
}

func cleanMicrosandboxEnv() []string {
	env := os.Environ()
	cleaned := make([]string, 0, len(env)+2)
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "MSB_") {
			continue
		}
		cleaned = append(cleaned, entry)
	}
	return cleaned
}

func (e *sdkEngine) runtimeConfig() m.RuntimeConfig {
	return m.RuntimeConfig{Home: e.home}
}

func (e *sdkEngine) localOptions() m.LocalOptions {
	return m.LocalOptions{Home: e.home, ConfigPath: e.configPath}
}

func (e *sdkEngine) localContext() (*m.LocalContext, error) {
	return m.NewLocalContext(e.localOptions())
}

func (e *sdkEngine) commandEnv() []string {
	env := cleanMicrosandboxEnv()
	env = append(env, "MSB_HOME="+e.home, "MSB_CONFIG_PATH="+e.configPath)
	return env
}

func (e *sdkEngine) EnsureRuntime(ctx context.Context) error {
	resolved, err := m.EnsureRuntime(ctx, e.runtimeConfig(), m.InstallOptions{})
	if err != nil {
		return err
	}
	e.msbPath = resolved.MSBPath
	return nil
}

func (e *sdkEngine) CreateSandbox(ctx context.Context, name string, spec sandy.SandboxSpec) (sandy.Sandbox, error) {
	opts := []m.SandboxOption{m.WithImage(spec.Image)}
	if spec.CPUs > 0 {
		opts = append(opts, m.WithCPUs(uint8(spec.CPUs)))
	}
	if spec.MemoryMiB > 0 {
		opts = append(opts, m.WithMemory(uint32(spec.MemoryMiB)))
	}
	if spec.Restricted {
		opts = append(opts, m.WithSecurityProfile(m.SecurityProfileRestricted))
	}
	if len(spec.Env) > 0 {
		opts = append(opts, m.WithEnv(spec.Env))
	}
	if spec.Network != nil {
		opts = append(opts, m.WithNetwork(toSDKNetwork(*spec.Network, true)))
	}
	if spec.Replace {
		opts = append(opts, m.WithReplace())
	}
	local, err := e.localContext()
	if err != nil {
		return nil, err
	}
	sb, err := local.Sandboxes().Create(ctx, name, opts...)
	if err != nil {
		return nil, err
	}
	return &sdkSandbox{sb: sb}, nil
}

func (e *sdkEngine) SpawnSandbox(ctx context.Context, groupName, name string, spec sandy.RestoreSpec) (sandy.Sandbox, error) {
	local, err := e.localContext()
	if err != nil {
		return nil, err
	}
	group, err := local.Snapshots().Get(ctx, groupName)
	if err != nil {
		return nil, err
	}

	// Restore has no replace flag, so emulate `--replace` before spawning.
	if existing, getErr := local.Sandboxes().Get(ctx, name); getErr == nil {
		destroyCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_ = existing.Destroy(destroyCtx, m.WithDestroyForce())
		cancel()
		_ = existing.Close()
	}

	config := m.RestoreConfig{Env: spec.Env}
	if spec.CPUs > 0 {
		cpus := uint8(spec.CPUs)
		config.CPUs = &cpus
	}
	if spec.MemoryMiB > 0 {
		memory := uint32(spec.MemoryMiB)
		config.MemoryMiB = &memory
	}
	if spec.Restricted {
		config.SecurityProfile = m.SecurityProfileRestricted
	}
	if spec.Workdir != "" {
		workdir := spec.Workdir
		config.Workdir = &workdir
	}
	if spec.Network != nil {
		config.NetworkPolicy = toSDKNetwork(*spec.Network, false)
	}
	if len(spec.Mounts) > 0 {
		config.Volumes = make(map[string]m.MountConfig, len(spec.Mounts))
		for guestPath, mount := range spec.Mounts {
			options := m.MountOptions{Readonly: mount.Readonly}
			switch mount.Kind {
			case sandy.MountNamed:
				config.Volumes[guestPath] = m.Mount.NamedWith(mount.Source, options, m.NamedVolumeOptions{Mode: m.NamedVolumeEnsureExists})
			default:
				config.Volumes[guestPath] = m.Mount.Bind(mount.Source, options)
			}
		}
	}
	for _, port := range spec.Ports {
		config.Ports = append(config.Ports, m.PortBinding{
			Bind:      "127.0.0.1",
			HostPort:  uint16(port.HostPort),
			GuestPort: uint16(port.GuestPort),
			Protocol:  m.PortProtocolTCP,
		})
	}
	for _, route := range spec.Vsock {
		config.Vsock = append(config.Vsock, m.VsockRoute{
			HostSocket: route.HostSocket,
			Port:       uint32(route.Port),
			SocketType: m.VsockSocketTypeStream,
		})
	}

	sb, err := group.SpawnSandbox(ctx, name, m.WithRestoreConfig(config))
	if err != nil {
		return nil, err
	}
	return &sdkSandbox{sb: sb}, nil
}

// LaunchSandbox creates the launch VM through `msb create --from-snapshot` so
// the full network Sandboxfile (including strict = false) is applied. The Go
// SDK restore path currently accepts only firewall rules/defaults and cannot
// disable strict hostname enforcement.
func (e *sdkEngine) LaunchSandbox(ctx context.Context, group, name string, spec sandy.RestoreSpec, networkYAML []byte, restrictedFile string) (sandy.Sandbox, error) {
	if e.msbPath == "" {
		resolved, err := m.ResolveRuntime(e.runtimeConfig())
		if err != nil {
			return nil, err
		}
		e.msbPath = resolved.MSBPath
	}

	networkFile, err := os.CreateTemp("", "sandy-network-*.yaml")
	if err != nil {
		return nil, err
	}
	networkPath := networkFile.Name()
	defer func() { _ = os.Remove(networkPath) }()
	if _, err := networkFile.Write(networkYAML); err != nil {
		_ = networkFile.Close()
		return nil, err
	}
	if err := networkFile.Close(); err != nil {
		return nil, err
	}

	args := []string{
		"create",
		"--from-snapshot", group,
		"--name", name,
		"--replace",
		"--runtime-conf", restrictedFile,
	}
	if spec.CPUs > 0 {
		args = append(args, "--cpus", strconv.Itoa(spec.CPUs))
	}
	if spec.MemoryMiB > 0 {
		args = append(args, "--memory", fmt.Sprintf("%dM", spec.MemoryMiB))
	}
	envKeys := make([]string, 0, len(spec.Env))
	for key := range spec.Env {
		envKeys = append(envKeys, key)
	}
	sort.Strings(envKeys)
	for _, key := range envKeys {
		args = append(args, "--env", key+"="+spec.Env[key])
	}
	destinations := make([]string, 0, len(spec.Mounts))
	for dest := range spec.Mounts {
		destinations = append(destinations, dest)
	}
	sort.Strings(destinations)
	for _, dest := range destinations {
		mount := spec.Mounts[dest]
		suffix := ""
		if mount.Readonly {
			suffix = ":ro"
		}
		flag := "--mount-dir"
		if mount.Kind == sandy.MountNamed {
			flag = "--mount-named"
		}
		args = append(args, flag, mount.Source+":"+dest+suffix)
	}
	for _, port := range spec.Ports {
		args = append(args, "--port", fmt.Sprintf("127.0.0.1:%d:%d", port.HostPort, port.GuestPort))
	}
	for _, route := range spec.Vsock {
		args = append(args, "--vsock", fmt.Sprintf("%s:%d", route.HostSocket, route.Port))
	}
	if spec.Workdir != "" {
		args = append(args, "--workdir", spec.Workdir)
	}
	args = append(args, "--file", networkPath)

	cmd := exec.CommandContext(ctx, e.msbPath, args...)
	cmd.Env = e.commandEnv()
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, err
	}

	local, err := e.localContext()
	if err != nil {
		e.removeCLI(ctx, name)
		return nil, err
	}
	sb, err := local.Sandboxes().GetRunning(ctx, name)
	if err != nil {
		e.removeCLI(context.Background(), name)
		return nil, err
	}
	return &sdkSandbox{sb: sb}, nil
}

func (e *sdkEngine) removeCLI(ctx context.Context, name string) {
	if e.msbPath != "" {
		cmd := exec.CommandContext(ctx, e.msbPath, "rm", "--force", name)
		cmd.Env = e.commandEnv()
		_ = cmd.Run()
	}
}

func (e *sdkEngine) SnapshotExists(ctx context.Context, group string) (bool, error) {
	local, err := e.localContext()
	if err != nil {
		return false, err
	}
	_, err = local.Snapshots().Get(ctx, group)
	if err != nil {
		if m.IsKind(err, m.ErrSnapshotNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (e *sdkEngine) RemoveSnapshotGroup(ctx context.Context, group string) error {
	local, err := e.localContext()
	if err != nil {
		return err
	}
	history, err := local.Snapshots().Get(ctx, group)
	if err != nil {
		if m.IsKind(err, m.ErrSnapshotNotFound) {
			return nil
		}
		return err
	}
	_, err = history.Remove(ctx)
	return err
}

// RuntimeInstalled resolves an existing runtime pair without installing
// one, so `sandy clean` never downloads microsandbox.
func (e *sdkEngine) RuntimeInstalled() bool {
	return m.IsRuntimeInstalled(e.runtimeConfig())
}

func (e *sdkEngine) ListSandboxNames(ctx context.Context) ([]string, error) {
	local, err := e.localContext()
	if err != nil {
		return nil, err
	}
	var names []string
	var cursor *string
	for {
		opts := []m.SandboxListOption{m.WithListLimit(100)}
		if cursor != nil {
			opts = append(opts, m.WithListCursor(*cursor))
		}
		page, err := local.Sandboxes().List(ctx, opts...)
		if err != nil {
			return nil, err
		}
		for _, sb := range page.Sandboxes {
			names = append(names, sb.Name())
			_ = sb.Close()
		}
		if page.NextCursor == nil {
			return names, nil
		}
		if cursor != nil && *page.NextCursor == *cursor {
			return names, nil
		}
		cursor = page.NextCursor
	}
}

// RemoveSandbox force-destroys a leftover sandbox. Destroy stops a
// running VM and removes its persisted state; for an already-stopped
// sandbox it falls back to the SDK's persisted-state removal. Named
// volumes and snapshots are untouched either way.
func (e *sdkEngine) RemoveSandbox(ctx context.Context, name string) error {
	local, err := e.localContext()
	if err != nil {
		return err
	}
	if sb, getErr := local.Sandboxes().Get(ctx, name); getErr == nil {
		destroyCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		destroyErr := sb.Destroy(destroyCtx, m.WithDestroyForce())
		cancel()
		_ = sb.Close()
		if destroyErr == nil {
			return nil
		}
	} else if m.IsKind(getErr, m.ErrSandboxNotFound) {
		return nil
	}
	return local.Sandboxes().Remove(ctx, name)
}

func toSDKNetwork(network sandy.NetworkConfig, includeStrict bool) *m.NetworkConfig {
	config := &m.NetworkConfig{
		DefaultEgress:  m.PolicyAction(network.DefaultEgress),
		DefaultIngress: m.PolicyAction(network.DefaultIngress),
	}
	if includeStrict && network.DisableStrict {
		config.DisableStrict = true
	}
	for _, rule := range network.Rules {
		converted := m.PolicyRule{
			Action:      m.PolicyAction(rule.Action),
			Direction:   m.PolicyDirection(rule.Direction),
			Destination: rule.Destination,
			Port:        rule.Port,
		}
		if len(rule.Protocols) > 0 {
			for _, protocol := range rule.Protocols {
				converted.Protocols = append(converted.Protocols, m.PolicyProtocol(protocol))
			}
		} else if rule.Protocol != "" {
			converted.Protocol = m.PolicyProtocol(rule.Protocol)
		}
		config.Rules = append(config.Rules, converted)
	}
	return config
}

type sdkSandbox struct {
	sb *m.Sandbox
}

func (s *sdkSandbox) WriteFile(ctx context.Context, guestPath string, data []byte) error {
	return s.sb.FS().Write(ctx, guestPath, data)
}

func (s *sdkSandbox) RunScript(ctx context.Context, script string, out, errOut func(string)) (int, error) {
	handle, err := s.sb.ExecStream(ctx, "/bin/sh", []string{"-lc", script})
	if err != nil {
		return -1, err
	}
	defer func() { _ = handle.Close() }()

	code := 0
	for {
		event, err := handle.Recv(ctx)
		if err != nil {
			return code, err
		}
		switch event.Kind {
		case m.ExecEventStdout:
			if out != nil {
				out(string(event.Data))
			}
		case m.ExecEventStderr:
			if errOut != nil {
				errOut(string(event.Data))
			}
		case m.ExecEventExited:
			code = event.ExitCode
		case m.ExecEventFailed:
			if event.Failure != nil {
				return -1, fmt.Errorf("command failed to start: %s", event.Failure.Message)
			}
			return -1, errors.New("command failed to start")
		case m.ExecEventDone:
			return code, nil
		}
	}
}

func (s *sdkSandbox) AttachShell(ctx context.Context, script, workdir string) (int, error) {
	return s.sb.AttachWith(ctx, "/bin/sh", []string{"-lc", script}, m.WithAttachCwd(workdir))
}

func (s *sdkSandbox) Snapshot(ctx context.Context, group string) error {
	_, err := s.sb.Snapshot(ctx, group, m.WithSnapshotCaptureConfig(m.SnapshotCaptureConfig{Name: "base"}))
	return err
}

func (s *sdkSandbox) Destroy(ctx context.Context) error {
	destroyCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return s.sb.Destroy(destroyCtx, m.WithDestroyForce())
}

func (s *sdkSandbox) Close() error {
	return s.sb.Close()
}
