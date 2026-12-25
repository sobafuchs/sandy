package sandy

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

var doctorWalkEntryLimit = 10000

const doctorWalkMaxDepth = 32

type doctorReport struct {
	host     Host
	hard     bool
	warnings int
}

func (r *doctorReport) ok(msg string) {
	r.host.Printf("ok %s\n", msg)
}

func (r *doctorReport) warn(msg, remedy string) {
	r.warnings++
	r.host.Printf("warn %s; fix: %s\n", msg, remedy)
}

func (r *doctorReport) fix(msg, remedy string) {
	r.hard = true
	r.host.Printf("fail: %s; fix: %s\n", msg, remedy)
}

// RunDoctor prints read-only diagnostics and returns ExitError{Code: 1} only
// when a hard failure would prevent a launch. It never builds, downloads, or
// calls Engine.EnsureRuntime.
func RunDoctor(ctx context.Context, host Host, engine Engine) error {
	r := &doctorReport{host: host}

	goos, goarch := host.Platform()
	platform := goos + "/" + goarch
	switch {
	case goos == "linux" && (goarch == "amd64" || goarch == "arm64"),
		goos == "darwin" && goarch == "arm64":
		r.ok("platform: " + platform)
	default:
		r.warn("platform: "+platform+" unsupported", "use linux amd64/arm64 or darwin arm64")
	}

	if goos == "linux" {
		present, accessible := host.KVM()
		switch {
		case !present:
			r.fix("kvm: /dev/kvm missing", "enable KVM/virtualization on this host")
		case !accessible:
			r.fix("kvm: /dev/kvm not accessible", "add your user to the kvm group and log in again, or fix /dev/kvm permissions")
		default:
			r.ok("kvm: /dev/kvm present and accessible")
		}
	}

	cacheDir, cacheErr := CacheDir(host)
	cacheUsable := false
	if cacheErr != nil {
		r.fix("cache dir: cannot determine cache directory ("+doctorOneLine(cacheErr.Error())+")", "set HOME or XDG_CACHE_HOME to a writable directory")
	} else {
		cacheUsable = r.checkDir("cache", cacheDir, "absent; created on launch", "delete "+cacheDir+" to reset")
	}

	configDir, configErr := ConfigDir(host)
	if configErr != nil {
		r.fix("config dir: cannot determine config directory ("+doctorOneLine(configErr.Error())+")", "set HOME or XDG_CONFIG_HOME to a writable directory")
	} else {
		r.checkDir("config", configDir, "absent; built-in defaults apply", "remove or replace "+configDir)
	}

	configPath, configPathErr := ConfigFilePath(host)
	var settings Settings
	settingsOK := false
	if configPathErr != nil {
		r.fix("config file: cannot determine path ("+doctorOneLine(configPathErr.Error())+")", "set HOME or XDG_CONFIG_HOME to a writable directory")
	} else if loaded, err := LoadSettings(host); err != nil {
		r.fix("settings: "+doctorOneLine(err.Error()), "fix or remove "+configPath)
	} else {
		settings = loaded
		settingsOK = true
		if _, err := host.Stat(configPath); err == nil {
			r.ok("config file: " + configPath)
		} else if errors.Is(err, fs.ErrNotExist) {
			r.ok("config file: " + configPath + " (absent; using built-in defaults)")
		}
		r.checkSettings(host, settings, configPath)
	}

	if cacheErr == nil && cacheUsable {
		r.checkBase(ctx, host, engine, cacheDir, settings, settingsOK)
		r.checkClaims(host, cacheDir)
		r.checkCacheSize(host, cacheDir)
	}

	switch {
	case r.hard:
		r.fix("doctor found hard failures", "resolve the problems above before launching sandy")
	case r.warnings > 0:
		r.warn("doctor completed with warnings", "address the warn lines above")
	default:
		r.ok("doctor: all checks passed")
	}

	if r.hard {
		return &ExitError{Code: 1}
	}
	return nil
}

func (r *doctorReport) checkDir(kind, path, absentSuffix, badRemedy string) bool {
	info, err := r.host.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			r.ok(kind + " dir: " + path + " (" + absentSuffix + ")")
			return true
		}
		r.fix(kind+" dir: cannot stat "+path+" ("+doctorOneLine(err.Error())+")", "fix permissions on "+path)
		return false
	}
	if !info.IsDir() {
		r.fix(kind+" dir: "+path+" is not a directory", badRemedy)
		return false
	}
	if info.Mode().Perm()&0o200 == 0 {
		r.fix(kind+" dir: "+path+" is not writable", "fix permissions on "+path)
		return false
	}
	r.ok(kind + " dir: " + path)
	return true
}

func (r *doctorReport) checkSettings(host Host, settings Settings, configPath string) {
	var home string
	var homeErr error
	homeLoaded := false
	loadHome := func() (string, error) {
		if !homeLoaded {
			home, homeErr = host.HomeDir()
			homeLoaded = true
		}
		return home, homeErr
	}

	if len(settings.Agents.Enabled) == 0 {
		r.fix("agents: none enabled", "enable an agent in "+configPath)
	} else {
		names := make([]string, 0, len(settings.Agents.Enabled))
		for _, agent := range settings.Agents.Enabled {
			names = append(names, string(agent))
		}
		r.ok("agents: " + strings.Join(names, ", "))
	}

	r.ok(fmt.Sprintf("resources: %d CPUs, %d MiB", settings.Resources.CPUs, settings.Resources.MemoryMiB))
	r.ok("base image: " + settings.Base.Image)
	r.ok(fmt.Sprintf("tools: node=%s python=%s go=%s claude=%s opencode=%s",
		settings.Tools.Node, settings.Tools.Python, settings.Tools.Go, settings.Tools.Claude, settings.Tools.Opencode))

	pluginNames := make([]string, 0, len(settings.Plugins))
	for name, plugin := range settings.Plugins {
		if plugin.Enabled {
			pluginNames = append(pluginNames, name)
		}
	}
	sort.Strings(pluginNames)
	if len(pluginNames) == 0 {
		r.ok("plugins: none enabled")
	}
	for _, name := range pluginNames {
		plugin := settings.Plugins[name]
		if _, builtin := BuiltinPlugins().Lookup(name); builtin {
			r.ok("plugin " + name + ": enabled (built-in)")
			continue
		}
		home, err := loadHome()
		if err != nil {
			r.fix("plugin "+name+": cannot expand path "+plugin.Path, "fix HOME or the plugin path in "+configPath)
			continue
		}
		path := expandHome(home, plugin.Path)
		if !filepath.IsAbs(path) {
			if abs, absErr := filepath.Abs(path); absErr == nil {
				path = abs
			}
		}
		remedy := "restore " + path + " or disable plugin " + name + " in " + configPath
		info, err := host.Stat(path)
		switch {
		case err != nil:
			r.fix("plugin "+name+": "+path+" not found or not accessible", remedy)
		case info.IsDir():
			r.fix("plugin "+name+": "+path+" is a directory", remedy)
		case info.Mode()&0o111 == 0:
			r.fix("plugin "+name+": "+path+" is not executable", "make "+path+" executable or disable plugin "+name+" in "+configPath)
		default:
			r.ok("plugin " + name + ": enabled (" + path + ")")
		}
	}

	if len(settings.SSH.Keys) == 0 {
		r.ok("ssh keys: none configured")
	}
	for _, key := range settings.SSH.Keys {
		home, err := loadHome()
		if err != nil {
			r.warn("ssh key: cannot expand path "+key, "fix HOME or the ssh.keys path in "+configPath)
			continue
		}
		path := expandHome(home, key)
		info, err := host.Stat(path)
		if err != nil || info.IsDir() {
			r.warn("ssh key: "+path+" not found", "restore "+path+" or remove it from ssh.keys in "+configPath)
			continue
		}
		r.ok("ssh key: " + path)
	}
}

func (r *doctorReport) checkBase(ctx context.Context, host Host, engine Engine, cacheDir string, settings Settings, settingsOK bool) {
	deleteRemedy := "delete " + cacheDir + " to reset"
	stampPath := filepath.Join(cacheDir, baseName()+".sha256")

	fingerprint, canVerify := "", false
	if settingsOK {
		fingerprint, canVerify = doctorFingerprint(host, settings, cacheDir)
	}

	data, err := host.ReadFile(stampPath)
	switch {
	case err != nil && errors.Is(err, fs.ErrNotExist):
		r.warn("base stamp: absent", "run sandy opencode . or sandy claude . to build agent-base")
	case err != nil:
		r.fix("base stamp: cannot read "+stampPath+" ("+doctorOneLine(err.Error())+")", deleteRemedy)
	case !canVerify:
		r.warn("base stamp: present (cannot verify against current settings)", "next launch will rebuild agent-base if needed, or "+deleteRemedy)
	case strings.TrimSpace(string(data)) == fingerprint:
		r.ok("base stamp: matches current settings")
	default:
		r.warn("base stamp: does not match current settings", "next launch will rebuild agent-base, or "+deleteRemedy)
	}

	if engine == nil {
		r.warn("base snapshot: unknown (no engine available)", "next launch will build agent-base if it is missing, or "+deleteRemedy)
		return
	}
	exists, err := engine.SnapshotExists(ctx, baseName())
	switch {
	case err != nil:
		r.warn("base snapshot: unknown ("+doctorOneLine(err.Error())+")", "next launch will rebuild agent-base if it is missing, or "+deleteRemedy)
	case exists:
		r.ok("base snapshot: present")
	default:
		r.warn("base snapshot: absent", "next launch will build agent-base, or "+deleteRemedy)
	}
}

// doctorFingerprint mirrors EnsureAgentBase without invoking external plugins:
// a builtin-only fingerprint can be verified host-side, while external plugin
// contributions would require executing trusted plugin code, so those are
// reported as unverifiable instead.
func doctorFingerprint(host Host, settings Settings, cacheDir string) (string, bool) {
	plugins, err := BuiltinPlugins().Resolve(host, settings.Plugins)
	if err != nil {
		return "", false
	}
	for _, plugin := range plugins {
		if _, external := plugin.(*externalPlugin); external {
			return "", false
		}
	}
	contributions, err := collectBaseContributions(plugins, filepath.Join(cacheDir, "assets"))
	if err != nil {
		return "", false
	}
	image := settings.Base.Image
	if image == "" {
		image = defaultAgentBaseImage
	}
	return agentBaseFingerprint(image, settings.Agents.Enabled, settings.Tools, contributions), true
}

func (r *doctorReport) checkClaims(host Host, cacheDir string) {
	deleteRemedy := "delete " + cacheDir + " to reset"
	r.checkClaimDir(host, "slots", "slot", filepath.Join(cacheDir, "slots"),
		"next launch will reclaim it, or "+deleteRemedy)
	r.checkClaimDir(host, "ports", "port", filepath.Join(cacheDir, "ports"),
		"next launch will reclaim it, or "+deleteRemedy)
	r.checkClaimDir(host, "plannotator ports", "plannotator port", filepath.Join(cacheDir, plannotatorBridgeRoot),
		"next launch will reclaim it, or "+deleteRemedy)
}

func (r *doctorReport) checkClaimDir(host Host, plural, singular, dir, staleRemedy string) {
	entries, err := host.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			r.ok(plural + ": none claimed")
			return
		}
		r.warn(plural+": cannot read "+dir+" ("+doctorOneLine(err.Error())+")", "fix permissions on "+dir)
		return
	}
	type claim struct {
		name string
		path string
	}
	var claims []claim
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".pid") {
			continue
		}
		claims = append(claims, claim{name: strings.TrimSuffix(entry.Name(), ".pid"), path: filepath.Join(dir, entry.Name())})
	}
	sort.Slice(claims, func(i, j int) bool {
		left, leftErr := strconv.Atoi(claims[i].name)
		right, rightErr := strconv.Atoi(claims[j].name)
		if leftErr == nil && rightErr == nil && left != right {
			return left < right
		}
		return claims[i].name < claims[j].name
	})
	if len(claims) == 0 {
		r.ok(plural + ": none claimed")
		return
	}
	for _, claim := range claims {
		subject := singular + " " + claim.name
		data, err := host.ReadFile(claim.path)
		pid, parseErr := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil || parseErr != nil {
			r.warn(subject+": stale claim (unreadable pid in "+claim.path+")", staleRemedy)
			continue
		}
		if host.ProcessAlive(pid) {
			r.ok(fmt.Sprintf("%s: claimed by pid %d", subject, pid))
		} else {
			r.warn(fmt.Sprintf("%s: stale claim by pid %d", subject, pid), staleRemedy)
		}
	}
}

func (r *doctorReport) checkCacheSize(host Host, cacheDir string) {
	info, err := host.Stat(cacheDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			r.ok("cache size: 0 B (cache dir absent)")
			return
		}
		r.warn("cache size: cannot stat "+cacheDir+" ("+doctorOneLine(err.Error())+")", "fix permissions on "+cacheDir)
		return
	}
	if !info.IsDir() {
		return
	}

	walker := &doctorWalker{host: host}
	entries, err := host.ReadDir(cacheDir)
	if err != nil {
		r.warn("cache size: cannot read "+cacheDir+" ("+doctorOneLine(err.Error())+")", "fix permissions on "+cacheDir)
		return
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	var total int64
	categories := map[string]int64{}
	for _, entry := range entries {
		size := walker.walk(filepath.Join(cacheDir, entry.Name()), 1)
		total += size
		if entry.IsDir() {
			categories[entry.Name()] = size
		}
	}

	if walker.truncated {
		r.warn(fmt.Sprintf("cache size: %s (truncated at %d entries)", formatDoctorBytes(total), doctorWalkEntryLimit),
			"delete "+cacheDir+" to reset if space is a problem")
	} else {
		r.ok("cache size: " + formatDoctorBytes(total))
	}
	names := make([]string, 0, len(categories))
	for name := range categories {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		r.ok("cache " + name + ": " + formatDoctorBytes(categories[name]))
	}
}

type doctorWalker struct {
	host      Host
	count     int
	truncated bool
}

func (w *doctorWalker) walk(path string, depth int) int64 {
	if w.count >= doctorWalkEntryLimit {
		w.truncated = true
		return 0
	}
	w.count++
	info, err := w.host.Stat(path)
	if err != nil {
		return 0
	}
	if !info.IsDir() {
		return info.Size()
	}
	if depth > doctorWalkMaxDepth {
		w.truncated = true
		return info.Size()
	}
	entries, err := w.host.ReadDir(path)
	if err != nil {
		return 0
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var total int64
	for _, entry := range entries {
		total += w.walk(filepath.Join(path, entry.Name()), depth+1)
	}
	return total
}

func formatDoctorBytes(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	case n < 1024*1024*1024:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1024*1024))
	default:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1024*1024*1024))
	}
}

func doctorOneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
