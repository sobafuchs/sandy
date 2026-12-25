package sandy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

const agentBaseImage = "jdxcode/mise:2026.12.16-debian"

func baseName(profile string) string { return "agent-base-" + profile }

func agentCLI(profile string) string {
	if profile == ProfileWork {
		return "claude"
	}
	return "opencode"
}

// BaseRunArgs picks the snapshot flag supported by the installed msb.
func BaseRunArgs(ctx context.Context, host Host, name string) []string {
	out, err := host.CombinedOutput(ctx, Cmd{Path: "msb", Args: []string{"run", "--help"}})
	if err == nil && strings.Contains(out, "--from-snapshot") {
		return []string{"--from-snapshot", name}
	}
	return []string{"--snapshot", name}
}

func agentBaseFingerprint(profile, presenter string) string {
	content := profile + "\n" + agentBaseImage + "\n" + agentBaseBootstrap + "\n" + strings.TrimRight(presenter, "\n")
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// EnsureAgentBase builds the warm snapshot shared by every VM, or reuses it when
// the fingerprint still matches.
func EnsureAgentBase(ctx context.Context, host Host, profile, assetsDir string, runArgs []string) error {
	presenter := filepath.Join(assetsDir, "plannotator-presenter.sh")
	restricted := filepath.Join(assetsDir, "restricted.yaml")
	name := baseName(profile)

	presenterData, err := host.ReadFile(presenter)
	if err != nil {
		return err
	}
	fingerprint := agentBaseFingerprint(profile, string(presenterData))

	home, err := host.HomeDir()
	if err != nil {
		return err
	}
	stamp := filepath.Join(home, ".cache", "microsandbox", name+".sha256")

	if data, err := host.ReadFile(stamp); err == nil && strings.TrimSpace(string(data)) == fingerprint {
		checkArgs := []string{"run"}
		checkArgs = append(checkArgs, runArgs...)
		checkArgs = append(checkArgs,
			"--runtime-conf", restricted,
			"--cpus", "2", "--memory", "2G",
			"--mount-file", presenter+":/etc/plannotator-presenter.sh:ro",
			"--", "sh", "-lc", "grep -qx '"+fingerprint+"' /etc/agent-base-version")
		if _, err := host.Output(ctx, Cmd{Path: "msb", Args: checkArgs}); err == nil {
			return nil
		}
	}

	if _, err := host.LookPath("msb"); err != nil {
		return errors.New("msb is not installed")
	}

	host.Printf("Building shared agent-base snapshot...\n")
	if err := host.MkdirAll(filepath.Dir(stamp), 0o755); err != nil {
		return err
	}

	verify := fmt.Sprintf("\nprintf '%%s\\n' '%s' > /etc/agent-base-version\nfor tool in node go python3 psql plannotator %s; do\n  command -v $tool >/dev/null || { echo \"error: $tool is missing after agent-base setup\" >&2; exit 1; }\ndone", fingerprint, agentCLI(profile))

	buildVM := "agent-base-build"
	buildArgs := []string{
		"run", "--name", buildVM, "--replace",
		"--cpus", "2", "--memory", "2G",
		"--runtime-conf", restricted,
		"--env", "SANDBOX_PROFILE=" + profile,
		"--mount-file", presenter + ":/etc/plannotator-presenter.sh:ro",
		agentBaseImage,
		"--", "sh", "-lc", agentBaseBootstrap + verify,
	}
	if err := host.RunNoInput(ctx, Cmd{Path: "msb", Args: buildArgs}); err != nil {
		removeVM(host, buildVM)
		return errors.New("agent-base setup failed")
	}

	_, _ = host.Output(context.Background(), Cmd{Path: "msb", Args: []string{"snap", "rm", name, "--all"}})
	if _, err := host.Output(context.Background(), Cmd{Path: "msb", Args: []string{"snap", "create", name, "--sandbox", buildVM}}); err != nil {
		removeVM(host, buildVM)
		return errors.New("failed to create agent-base snapshot")
	}

	removeVM(host, buildVM)
	return host.WriteFile(stamp, []byte(fingerprint+"\n"), 0o644)
}

func removeVM(host Host, name string) {
	_, _ = host.Output(context.Background(), Cmd{Path: "msb", Args: []string{"rm", "--force", name}})
}
