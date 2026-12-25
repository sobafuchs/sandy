package sandy

import (
	"context"
	"fmt"
	"path/filepath"
	"time"
)

type provisionPlan struct {
	restoreSpec RestoreSpec
	script      string
	files       []GuestFile
}

func collectProvisionContributions(plugins []Plugin, agent Agent, assetsDir string) ([]ProvisionContribution, error) {
	contributions := make([]ProvisionContribution, 0, len(plugins))
	for _, plugin := range plugins {
		contribution, err := plugin.Provision(agent, assetsDir)
		if err != nil {
			return nil, fmt.Errorf("plugin %s provisioning: %w", plugin.Name(), err)
		}
		contributions = append(contributions, contribution)
	}
	return contributions, nil
}

func buildProvisionPlan(agent Agent, resources ResourcesSettings, plugins []Plugin, assetsDir string) (provisionPlan, error) {
	contributions, err := collectProvisionContributions(plugins, agent, assetsDir)
	if err != nil {
		return provisionPlan{}, err
	}
	script := provisionScript(agent)
	var files []GuestFile
	for _, contribution := range contributions {
		if contribution.Script != "" {
			script += "\n\n" + contribution.Script
		}
		files = append(files, contribution.Files...)
	}
	return provisionPlan{
		restoreSpec: provisionRestoreSpec(agent, resources, contributions),
		script:      script,
		files:       files,
	}, nil
}

// ProvisionAgent installs the agent's plugins and config into its named volumes.
func ProvisionAgent(ctx context.Context, host Host, engine Engine, agent Agent, assetsDir, gitConfig string, resources ResourcesSettings, plugins []Plugin) error {
	plan, err := buildProvisionPlan(agent, resources, plugins, assetsDir)
	if err != nil {
		return err
	}

	name := fmt.Sprintf("sandy-provision-%d", time.Now().UnixNano())
	sb, err := engine.SpawnSandbox(ctx, baseName(), name, plan.restoreSpec)
	if err != nil {
		return fmt.Errorf("%s setup failed, rerun this command: %w", agentTitle(agent), err)
	}
	defer func() {
		_ = sb.Destroy(context.Background())
		_ = sb.Close()
	}()

	if err := copyGuestFiles(ctx, host, sb, agent, gitConfig, false, plan.files); err != nil {
		return fmt.Errorf("%s setup failed, rerun this command: %w", agentTitle(agent), err)
	}

	host.Printf("Setting up %s...\n", agentTitle(agent))
	code, err := sb.RunScript(ctx, plan.script, func(s string) { host.Printf("%s", s) }, func(s string) { host.PrintfErr("%s", s) })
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

func provisionRestoreSpec(agent Agent, resources ResourcesSettings, contributions []ProvisionContribution) RestoreSpec {
	spec := RestoreSpec{
		CPUs:       resources.CPUs,
		MemoryMiB:  resources.MemoryMiB,
		Restricted: true,
		Mounts:     map[string]MountSpec{},
		Env:        sandboxEnv(agent),
	}
	addSandboxMounts(spec.Mounts, agent)
	for _, contribution := range contributions {
		for key, value := range contribution.Env {
			spec.Env[key] = value
		}
		for dest, mount := range contribution.Mounts {
			spec.Mounts[dest] = mount
		}
	}
	return spec
}

func copyGuestFiles(ctx context.Context, host Host, sb Sandbox, agent Agent, gitConfig string, includeAuth bool, pluginFiles []GuestFile) error {
	for _, file := range pluginFiles {
		if err := sb.WriteFile(ctx, file.Path, file.Data); err != nil {
			return err
		}
	}

	if gitConfig != "" {
		if err := sb.WriteFile(ctx, "/etc/gitconfig", []byte(gitConfig)); err != nil {
			return err
		}
	}
	if includeAuth && agent == AgentOpencode {
		cacheDir, err := CacheDir(host)
		if err != nil {
			return err
		}
		authFile := filepath.Join(cacheDir, "opencode-auth.json")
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
