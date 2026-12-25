package sandy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

const defaultAgentBaseImage = "jdxcode/mise:2026.12.16-debian"

func baseName(profile string) string { return "agent-base-" + profile }

func agentCLI(profile string) string {
	if profile == ProfileWork {
		return "claude"
	}
	return "opencode"
}

func agentBaseFingerprint(profile, image, presenter string) string {
	content := profile + "\n" + image + "\n" + agentBaseBootstrap + "\n" + strings.TrimRight(presenter, "\n")
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// EnsureAgentBase builds the warm snapshot shared by every VM, or reuses it when
// the fingerprint matches the version recorded in the guest.
func EnsureAgentBase(ctx context.Context, host Host, engine Engine, profile, image, assetsDir string) error {
	if image == "" {
		image = defaultAgentBaseImage
	}
	presenterData, err := host.ReadFile(filepath.Join(assetsDir, "plannotator-presenter.sh"))
	if err != nil {
		return err
	}
	fingerprint := agentBaseFingerprint(profile, image, string(presenterData))

	home, err := host.HomeDir()
	if err != nil {
		return err
	}
	stamp := filepath.Join(home, ".cache", "microsandbox", baseName(profile)+".sha256")

	if data, err := host.ReadFile(stamp); err == nil && strings.TrimSpace(string(data)) == fingerprint {
		if exists, existsErr := engine.SnapshotExists(ctx, baseName(profile)); existsErr == nil && exists {
			if verifyErr := verifyAgentBase(ctx, engine, profile, fingerprint); verifyErr == nil {
				return nil
			}
		}
	}

	host.Printf("Building shared agent-base snapshot...\n")
	if err := host.MkdirAll(filepath.Dir(stamp), 0o755); err != nil {
		return err
	}

	_ = engine.RemoveSnapshotGroup(ctx, baseName(profile))

	buildName := "agent-base-build"
	build, err := engine.CreateSandbox(ctx, buildName, SandboxSpec{
		Image:      image,
		CPUs:       2,
		MemoryMiB:  2048,
		Restricted: true,
		Env:        map[string]string{"SANDBOX_PROFILE": profile},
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

	if err := build.WriteFile(ctx, "/etc/plannotator-presenter.sh", presenterData); err != nil {
		return fmt.Errorf("agent-base setup failed: %w", err)
	}

	verify := fmt.Sprintf("\nprintf '%%s\\n' '%s' > /etc/agent-base-version\nfor tool in node go python3 psql plannotator %s; do\n  command -v $tool >/dev/null || { echo \"error: $tool is missing after agent-base setup\" >&2; exit 1; }\ndone", fingerprint, agentCLI(profile))

	code, err := build.RunScript(ctx, agentBaseBootstrap+verify, func(s string) { host.Printf("%s", s) }, func(s string) { host.PrintfErr("%s", s) })
	if err != nil || code != 0 {
		return errors.New("agent-base setup failed")
	}

	if err := build.Snapshot(ctx, baseName(profile)); err != nil {
		return errors.New("failed to create agent-base snapshot")
	}

	return host.WriteFile(stamp, []byte(fingerprint+"\n"), 0o644)
}

func verifyAgentBase(ctx context.Context, engine Engine, profile, fingerprint string) error {
	name := fmt.Sprintf("agent-base-verify-%d", time.Now().UnixNano())
	sb, err := engine.SpawnSandbox(ctx, baseName(profile), name, RestoreSpec{
		CPUs:       2,
		MemoryMiB:  2048,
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
