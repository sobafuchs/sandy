package sandy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const defaultAgentBaseImage = "jdxcode/mise:2026.12.16-debian"

func baseName() string { return "agent-base" }

func sortedAgentNames(agents []Agent) []string {
	names := make([]string, 0, len(agents))
	for _, agent := range agents {
		names = append(names, string(agent))
	}
	sort.Strings(names)
	return names
}

func toolsFingerprint(tools ToolsSettings) string {
	return strings.Join([]string{
		tools.Node,
		tools.Python,
		tools.Go,
		tools.Claude,
		tools.Opencode,
	}, "\n")
}

type pluginBaseContribution struct {
	plugin string
	BaseContribution
}

func collectBaseContributions(plugins []Plugin, assetsDir string) ([]pluginBaseContribution, error) {
	contributions := make([]pluginBaseContribution, 0, len(plugins))
	for _, plugin := range plugins {
		contribution, err := plugin.Base(assetsDir)
		if err != nil {
			return nil, fmt.Errorf("plugin %s base setup: %w", plugin.Name(), err)
		}
		contributions = append(contributions, pluginBaseContribution{
			plugin:           plugin.Name(),
			BaseContribution: contribution,
		})
	}
	return contributions, nil
}

func writeFingerprintField(content *strings.Builder, name, value string) {
	fmt.Fprintf(content, "%s:%d:", name, len(value))
	content.WriteString(value)
	content.WriteByte('\n')
}

func agentBaseFingerprint(image string, agents []Agent, tools ToolsSettings, contributions []pluginBaseContribution) string {
	var content strings.Builder
	writeFingerprintField(&content, "image", image)
	writeFingerprintField(&content, "agents", strings.Join(sortedAgentNames(agents), "\n"))
	writeFingerprintField(&content, "bootstrap", agentBaseBootstrap)
	writeFingerprintField(&content, "tools", toolsFingerprint(tools))
	writeFingerprintField(&content, "plugins", strconv.Itoa(len(contributions)))
	for _, contribution := range contributions {
		writeFingerprintField(&content, "plugin-name", contribution.plugin)
		writeFingerprintField(&content, "plugin-script", contribution.Script)

		envKeys := make([]string, 0, len(contribution.Env))
		for key := range contribution.Env {
			envKeys = append(envKeys, key)
		}
		sort.Strings(envKeys)
		writeFingerprintField(&content, "plugin-env-count", strconv.Itoa(len(envKeys)))
		for _, key := range envKeys {
			writeFingerprintField(&content, "plugin-env-key", key)
			writeFingerprintField(&content, "plugin-env-value", contribution.Env[key])
		}

		writeFingerprintField(&content, "plugin-tools-count", strconv.Itoa(len(contribution.Tools)))
		for _, tool := range contribution.Tools {
			writeFingerprintField(&content, "plugin-tool", tool)
		}

		writeFingerprintField(&content, "plugin-files-count", strconv.Itoa(len(contribution.Files)))
		for _, file := range contribution.Files {
			writeFingerprintField(&content, "plugin-file-path", file.Path)
			writeFingerprintField(&content, "plugin-file-data", string(file.Data))
		}
	}
	sum := sha256.Sum256([]byte(content.String()))
	return hex.EncodeToString(sum[:])
}

// EnsureAgentBase builds the warm snapshot shared by every VM, or reuses it when
// the fingerprint matches the version recorded in the guest.
func EnsureAgentBase(ctx context.Context, host Host, engine Engine, image string, agents []Agent, tools ToolsSettings, resources ResourcesSettings, assetsDir string, plugins []Plugin) error {
	if image == "" {
		image = defaultAgentBaseImage
	}
	if len(agents) == 0 {
		return errors.New("no agents enabled in config.toml")
	}
	contributions, err := collectBaseContributions(plugins, assetsDir)
	if err != nil {
		return err
	}
	bootstrap := agentBaseBootstrap
	var files []GuestFile
	var pluginTools []string
	for _, contribution := range contributions {
		bootstrap += contribution.Script
		files = append(files, contribution.Files...)
		pluginTools = append(pluginTools, contribution.Tools...)
	}
	fingerprint := agentBaseFingerprint(image, agents, tools, contributions)

	cacheDir, err := CacheDir(host)
	if err != nil {
		return err
	}
	stamp := filepath.Join(cacheDir, baseName()+".sha256")

	if data, err := host.ReadFile(stamp); err == nil && strings.TrimSpace(string(data)) == fingerprint {
		if exists, existsErr := engine.SnapshotExists(ctx, baseName()); existsErr == nil && exists {
			if verifyErr := verifyAgentBase(ctx, engine, fingerprint, resources); verifyErr == nil {
				return nil
			}
		}
	}

	host.Printf("Building shared agent-base snapshot...\n")
	if err := host.MkdirAll(filepath.Dir(stamp), 0o755); err != nil {
		return err
	}

	_ = engine.RemoveSnapshotGroup(ctx, baseName())

	buildName := "agent-base-build"
	buildEnv := map[string]string{
		"SANDY_AGENTS":           strings.Join(sortedAgentNames(agents), " "),
		"SANDY_NODE_VERSION":     tools.Node,
		"SANDY_PYTHON_VERSION":   tools.Python,
		"SANDY_GO_VERSION":       tools.Go,
		"SANDY_CLAUDE_VERSION":   tools.Claude,
		"SANDY_OPENCODE_VERSION": tools.Opencode,
	}
	for _, contribution := range contributions {
		for key, value := range contribution.Env {
			buildEnv[key] = value
		}
	}
	build, err := engine.CreateSandbox(ctx, buildName, SandboxSpec{
		Image:      image,
		CPUs:       resources.CPUs,
		MemoryMiB:  resources.MemoryMiB,
		Restricted: true,
		Env:        buildEnv,
		Network: &NetworkConfig{
			DefaultEgress:  "allow",
			DefaultIngress: "allow",
			DisableStrict:  true,
		},
		Replace: true,
	})
	if err != nil {
		return fmt.Errorf("agent-base setup failed: %w", err)
	}
	defer func() {
		_ = build.Destroy(context.Background())
		_ = build.Close()
	}()

	for _, file := range files {
		if err := build.WriteFile(ctx, file.Path, file.Data); err != nil {
			return fmt.Errorf("agent-base setup failed: %w", err)
		}
	}

	verifyTools := append([]string{"node", "go", "python3"}, pluginTools...)
	cliTools := strings.Join(sortedAgentNames(agents), " ")
	verify := fmt.Sprintf("\nprintf '%%s\\n' '%s' > /etc/agent-base-version\nfor tool in %s %s; do\n  command -v $tool >/dev/null || { echo \"error: $tool is missing after agent-base setup\" >&2; exit 1; }\ndone", fingerprint, strings.Join(verifyTools, " "), cliTools)

	code, err := build.RunScript(ctx, bootstrap+verify, func(s string) { host.Printf("%s", s) }, func(s string) { host.PrintfErr("%s", s) })
	if err != nil || code != 0 {
		return errors.New("agent-base setup failed")
	}

	if err := build.Snapshot(ctx, baseName()); err != nil {
		return errors.New("failed to create agent-base snapshot")
	}

	return host.WriteFile(stamp, []byte(fingerprint+"\n"), 0o644)
}

func verifyAgentBase(ctx context.Context, engine Engine, fingerprint string, resources ResourcesSettings) error {
	name := fmt.Sprintf("agent-base-verify-%d", time.Now().UnixNano())
	sb, err := engine.SpawnSandbox(ctx, baseName(), name, RestoreSpec{
		CPUs:       resources.CPUs,
		MemoryMiB:  resources.MemoryMiB,
		Restricted: true,
	})
	if err != nil {
		return err
	}
	defer func() {
		_ = sb.Destroy(context.Background())
		_ = sb.Close()
	}()
	code, err := sb.RunScript(ctx, "grep -qx '"+fingerprint+"' /etc/agent-base-version", func(string) {}, func(string) {})
	if err != nil {
		return err
	}
	if code != 0 {
		return errors.New("agent-base version mismatch")
	}
	return nil
}
