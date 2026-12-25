package sandy

import (
	"context"
	"fmt"
	"path/filepath"
	"time"
)

// ProvisionAgent installs the agent's plugins and config into its named volumes.
func ProvisionAgent(ctx context.Context, host Host, engine Engine, profile string, agent Agent, assetsDir string) error {
	spec, err := provisionRestoreSpec(profile, agent)
	if err != nil {
		return err
	}

	name := fmt.Sprintf("sandy-provision-%d", time.Now().UnixNano())
	sb, err := engine.SpawnSandbox(ctx, baseName(profile), name, spec)
	if err != nil {
		return fmt.Errorf("%s setup failed, rerun this command: %w", agentTitle(agent), err)
	}
	defer func() {
		_ = sb.Destroy(context.Background())
		_ = sb.Close()
	}()

	if err := copyGuestFiles(ctx, host, sb, profile, agent, assetsDir, false); err != nil {
		return fmt.Errorf("%s setup failed, rerun this command: %w", agentTitle(agent), err)
	}

	host.Printf("Setting up %s...\n", agentTitle(agent))
	code, err := sb.RunScript(ctx, provisionScript(agent), func(s string) { host.Printf("%s", s) }, func(s string) { host.PrintfErr("%s", s) })
	if err != nil || code != 0 {
		return fmt.Errorf("%s setup failed, rerun this command", agentTitle(agent))
	}
	return nil
}

func agentTitle(agent Agent) string {
	if agent == AgentClaude {
		return "Claude"
	}
	return "OpenCode"
}

func provisionRestoreSpec(profile string, agent Agent) (RestoreSpec, error) {
	spec := RestoreSpec{
		CPUs:       2,
		MemoryMiB:  2048,
		Restricted: true,
		Mounts:     map[string]MountSpec{},
		Env:        sandboxEnv(profile, agent),
	}
	addSandboxMounts(spec.Mounts, profile, agent)
	return spec, nil
}

func copyGuestFiles(ctx context.Context, host Host, sb Sandbox, profile string, agent Agent, assetsDir string, includeAuth bool) error {
	presenterData, err := host.ReadFile(filepath.Join(assetsDir, "plannotator-presenter.sh"))
	if err != nil {
		return err
	}
	if err := sb.WriteFile(ctx, "/etc/plannotator-presenter.sh", presenterData); err != nil {
		return err
	}

	home, err := host.HomeDir()
	if err != nil {
		return err
	}
	if info, statErr := host.Stat(gitConfigPath(home, profile)); statErr == nil && !info.IsDir() {
		data, readErr := host.ReadFile(gitConfigPath(home, profile))
		if readErr != nil {
			return readErr
		}
		if err := sb.WriteFile(ctx, "/etc/gitconfig", data); err != nil {
			return err
		}
	}
	if profile == ProfileWork {
		if workMd, err := workMdPath(host); err == nil {
			if info, statErr := host.Stat(workMd); statErr == nil && !info.IsDir() {
				data, readErr := host.ReadFile(workMd)
				if readErr != nil {
					return readErr
				}
				if err := sb.WriteFile(ctx, "/etc/claude-work.md", data); err != nil {
					return err
				}
			}
		}
	}
	if includeAuth && agent == AgentOpencode {
		authFile := filepath.Join(home, ".cache", "microsandbox", "opencode-auth.json")
		if info, statErr := host.Stat(authFile); statErr == nil && !info.IsDir() {
			data, readErr := host.ReadFile(authFile)
			if readErr != nil {
				return readErr
			}
			if err := sb.WriteFile(ctx, "/etc/opencode-auth.json", data); err != nil {
				return err
			}
		}
	}
	return nil
}
