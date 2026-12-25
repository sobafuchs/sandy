package sandy

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Leftover sandbox names created by a launch that died before cleanup:
// the base build VM and the per-launch provision/verify VMs.
const (
	leftoverBuildSandbox    = "agent-base-build"
	leftoverProvisionPrefix = "sandy-provision-"
	leftoverVerifyPrefix    = "agent-base-verify-"
)

// Clean removes stale allocator claims (slots, ports and plugin bridge
// dirs whose PID is dead) and leftover build/provision/verify sandboxes.
// It never removes named volumes, agent config/auth state or the
// agent-base snapshot; deleting the cache dir remains the full reset.
// When no microsandbox runtime is installed, sandboxes are skipped
// (and nothing is installed) while claims are still cleaned.
func Clean(ctx context.Context, host Host, engine Engine) error {
	cacheDir, err := CacheDir(host)
	if err != nil {
		return err
	}
	cleanStaleClaims(host, cacheDir)
	cleanSandboxes(ctx, host, engine)
	host.Printf("cache dir: %s (kept agent volumes/auth and the agent-base snapshot; delete %s for a full reset)\n", cacheDir, cacheDir)
	return nil
}

func isLeftoverSandbox(name string) bool {
	return name == leftoverBuildSandbox ||
		strings.HasPrefix(name, leftoverProvisionPrefix) ||
		strings.HasPrefix(name, leftoverVerifyPrefix)
}

func cleanSandboxes(ctx context.Context, host Host, engine Engine) {
	if engine == nil || !engine.RuntimeInstalled() {
		host.Printf("skipped sandboxes: microsandbox runtime not installed\n")
		return
	}
	names, err := engine.ListSandboxNames(ctx)
	if err != nil {
		host.PrintfErr("warning: listing sandboxes (%v); sandboxes skipped\n", err)
		return
	}
	sort.Strings(names)
	for _, name := range names {
		if !isLeftoverSandbox(name) {
			continue
		}
		if err := engine.RemoveSandbox(ctx, name); err != nil {
			host.PrintfErr("warning: removing sandbox %s: %v\n", name, err)
			continue
		}
		host.Printf("removed sandbox %s\n", name)
	}
}

// cleanStaleClaims removes claim files left by dead PIDs. Claim layout
// follows the allocator: <cache>/<claim-dir>/<number>.pid holding a PID,
// plus a sibling bridge dir <number> for bridged ports. Claim dirs are
// slots/ and ports/, plus any other immediate cache subdir (a plugin
// bridge root) holding .pid claims; runtime/ and assets/ are not claims.
func cleanStaleClaims(host Host, cacheDir string) {
	for _, dir := range claimDirs(host, cacheDir) {
		entries, err := host.ReadDir(dir)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				host.PrintfErr("warning: reading %s: %v\n", dir, err)
			}
			continue
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		entryNames := make(map[string]bool, len(entries))
		for _, entry := range entries {
			entryNames[entry.Name()] = true
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			stem, stale := staleClaim(host, dir, entry.Name())
			if !stale {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			if err := host.RemoveAll(path); err != nil {
				host.PrintfErr("warning: removing %s: %v\n", path, err)
				continue
			}
			host.Printf("removed stale claim %s\n", path)
			if stem == "" || !entryNames[stem] {
				continue
			}
			bridge := filepath.Join(dir, stem)
			if err := host.RemoveAll(bridge); err != nil {
				host.PrintfErr("warning: removing %s: %v\n", bridge, err)
				continue
			}
			host.Printf("removed stale claim %s\n", bridge)
		}
	}
}

func claimDirs(host Host, cacheDir string) []string {
	dirs := []string{
		filepath.Join(cacheDir, "slots"),
		filepath.Join(cacheDir, "ports"),
	}
	entries, err := host.ReadDir(cacheDir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			host.PrintfErr("warning: reading %s: %v\n", cacheDir, err)
		}
		return dirs
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		switch entry.Name() {
		case "slots", "ports", "runtime", "assets":
			continue
		}
		dirs = append(dirs, filepath.Join(cacheDir, entry.Name()))
	}
	sort.Strings(dirs)
	return dirs
}

// staleClaim reports whether name is an allocator claim file (<number>.pid
// or a transient .claim.<pid> temp) owned by a dead PID. It returns the
// numeric stem so a paired bridge dir can be removed with the claim.
func staleClaim(host Host, dir, name string) (string, bool) {
	if strings.HasPrefix(name, ".claim.") {
		pid, err := strconv.Atoi(strings.TrimPrefix(name, ".claim."))
		if err != nil || pid <= 0 {
			return "", false
		}
		return "", !host.ProcessAlive(pid)
	}
	if !strings.HasSuffix(name, ".pid") {
		return "", false
	}
	stem := strings.TrimSuffix(name, ".pid")
	if _, err := strconv.Atoi(stem); err != nil {
		return "", false
	}
	data, err := host.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return "", false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return "", false
	}
	return stem, !host.ProcessAlive(pid)
}
