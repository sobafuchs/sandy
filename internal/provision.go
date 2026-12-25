package sandy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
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

// provisionFingerprint hashes everything that determines what provisioning
// writes into the agent's persistent volumes: the agent, the agent-base
// fingerprint (so a base rebuild re-provisions), the full provision script
// (built-in plus each plugin's, in order), the guest files including their
// contents, the git config copied into the guest, and the merged env and
// mounts. Resources (CPUs/memory) do not affect the outcome and are excluded.
func provisionFingerprint(agent Agent, baseFingerprint, gitConfig string, plan provisionPlan) string {
	var content strings.Builder
	writeFingerprintField(&content, "agent", string(agent))
	writeFingerprintField(&content, "base", baseFingerprint)
	writeFingerprintField(&content, "gitconfig", gitConfig)
	writeFingerprintField(&content, "script", plan.script)

	writeFingerprintField(&content, "files-count", strconv.Itoa(len(plan.files)))
	for _, file := range plan.files {
		writeFingerprintField(&content, "file-path", file.Path)
		writeFingerprintField(&content, "file-data", string(file.Data))
	}

	envKeys := make([]string, 0, len(plan.restoreSpec.Env))
	for key := range plan.restoreSpec.Env {
		envKeys = append(envKeys, key)
	}
	sort.Strings(envKeys)
	writeFingerprintField(&content, "env-count", strconv.Itoa(len(envKeys)))
	for _, key := range envKeys {
		writeFingerprintField(&content, "env-key", key)
		writeFingerprintField(&content, "env-value", plan.restoreSpec.Env[key])
	}

	dests := make([]string, 0, len(plan.restoreSpec.Mounts))
	for dest := range plan.restoreSpec.Mounts {
		dests = append(dests, dest)
	}
	sort.Strings(dests)
	writeFingerprintField(&content, "mounts-count", strconv.Itoa(len(dests)))
	for _, dest := range dests {
		mount := plan.restoreSpec.Mounts[dest]
		writeFingerprintField(&content, "mount-dest", dest)
		writeFingerprintField(&content, "mount-kind", string(mount.Kind))
		writeFingerprintField(&content, "mount-source", mount.Source)
		writeFingerprintField(&content, "mount-readonly", strconv.FormatBool(mount.Readonly))
	}

	sum := sha256.Sum256([]byte(content.String()))
	return hex.EncodeToString(sum[:])
}

// ProvisionAgent installs the agent's plugins and config into its named volumes.
// When the host stamp in the cache dir matches the current provision
// fingerprint, provisioning is skipped entirely: provision contributions are
// idempotent setup, so re-running them with unchanged inputs is a no-op. The
// stamp is written only after a successful provision.
func ProvisionAgent(ctx context.Context, host Host, engine Engine, agent Agent, assetsDir, gitConfig string, resources ResourcesSettings, plugins []Plugin, baseFingerprint string) error {
	plan, err := buildProvisionPlan(agent, resources, plugins, assetsDir)
	if err != nil {
		return err
	}
	fingerprint := provisionFingerprint(agent, baseFingerprint, gitConfig, plan)

	cacheDir, err := CacheDir(host)
	if err != nil {
		return err
	}
	stamp := filepath.Join(cacheDir, "provision-"+string(agent)+".sha256")
	if data, err := host.ReadFile(stamp); err == nil && strings.TrimSpace(string(data)) == fingerprint {
		return nil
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

	if err := host.MkdirAll(filepath.Dir(stamp), 0o755); err != nil {
		return err
	}
	if err := host.WriteFile(stamp, []byte(fingerprint+"\n"), 0o644); err != nil {
		return err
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
