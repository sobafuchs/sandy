package sandy

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// excludePattern is one normalized [mounts] exclude glob.
type excludePattern struct {
	normalized string
	segments   []string
	anchored   bool
	dirOnly    bool
}

// ExcludePatterns is a compiled list of mount exclude patterns.
type ExcludePatterns []excludePattern

// MountMask is one path in the guest that should be hidden with an overmount.
type MountMask struct {
	GuestPath string
	IsDir     bool
}

// ParseExcludePatterns validates and normalizes exclude patterns.
//
// Patterns are slash-separated paths relative to a bind mount root. A leading
// "/" or "./" anchors a pattern to the mount root. Patterns without a slash
// match the basename of any path at any depth. A trailing "/" matches
// directories only. "*" and "?" match within one path segment, and "**"
// matches zero or more whole path segments.
func ParseExcludePatterns(raw []string) (ExcludePatterns, error) {
	patterns := make(ExcludePatterns, 0, len(raw))
	for _, entry := range raw {
		pattern, err := parseExcludePattern(entry)
		if err != nil {
			return nil, err
		}
		patterns = append(patterns, pattern)
	}
	return patterns, nil
}

func parseExcludePattern(raw string) (excludePattern, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return excludePattern{}, errors.New("mounts.exclude pattern must not be empty")
	}
	anchored := strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "./")
	value := trimmed
	for strings.HasPrefix(value, "./") {
		value = strings.TrimPrefix(value, "./")
	}
	value = strings.TrimLeft(value, "/")
	dirOnly := strings.HasSuffix(value, "/")
	if dirOnly {
		value = strings.TrimSuffix(value, "/")
	}
	if value == "" {
		return excludePattern{}, fmt.Errorf("invalid mounts.exclude pattern %q", raw)
	}
	segments := strings.Split(value, "/")
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return excludePattern{}, fmt.Errorf("invalid mounts.exclude pattern %q", raw)
		}
		if segment == "**" {
			continue
		}
		if _, err := path.Match(segment, ""); err != nil {
			return excludePattern{}, fmt.Errorf("invalid mounts.exclude pattern %q: %w", raw, err)
		}
	}
	if !anchored {
		anchored = strings.Contains(value, "/")
	}
	normalized := strings.Join(segments, "/")
	if dirOnly {
		normalized += "/"
	}
	return excludePattern{
		normalized: normalized,
		segments:   segments,
		anchored:   anchored,
		dirOnly:    dirOnly,
	}, nil
}

// Raw returns the normalized patterns in their original order.
func (p ExcludePatterns) Raw() []string {
	raw := make([]string, 0, len(p))
	for _, pattern := range p {
		raw = append(raw, pattern.normalized)
	}
	return raw
}

// Match reports whether rel (a slash-separated path relative to a bind mount
// root) is excluded. Matching a directory also excludes every path below it.
func (p ExcludePatterns) Match(rel string, isDir bool) bool {
	rel = strings.TrimPrefix(rel, "/")
	rel = strings.TrimSuffix(rel, "/")
	if rel == "" || rel == "." {
		return false
	}
	parts := strings.Split(rel, "/")
	for _, pattern := range p {
		if pattern.matchesParts(parts, isDir) {
			return true
		}
	}
	return false
}

func (p excludePattern) matchesParts(parts []string, isDir bool) bool {
	for i := 1; i < len(parts); i++ {
		if p.matchOne(strings.Join(parts[:i], "/"), parts[:i], true) {
			return true
		}
	}
	return p.matchOne(strings.Join(parts, "/"), parts, isDir)
}

func (p excludePattern) matchOne(rel string, parts []string, isDir bool) bool {
	if p.dirOnly && !isDir {
		return false
	}
	if !p.anchored {
		base := rel
		if i := strings.LastIndexByte(rel, '/'); i >= 0 {
			base = rel[i+1:]
		}
		matched, _ := path.Match(p.segments[0], base)
		return matched
	}
	return matchExcludeSegments(p.segments, parts)
}

func matchExcludeSegments(pattern, parts []string) bool {
	if len(pattern) == 0 {
		return len(parts) == 0
	}
	if pattern[0] == "**" {
		if matchExcludeSegments(pattern[1:], parts) {
			return true
		}
		return len(parts) > 0 && matchExcludeSegments(pattern, parts[1:])
	}
	if len(parts) == 0 {
		return false
	}
	matched, _ := path.Match(pattern[0], parts[0])
	if !matched {
		return false
	}
	return matchExcludeSegments(pattern[1:], parts[1:])
}

// PlanMountMasks scans every host bind mount and returns the guest paths that
// need to be masked. Named volumes are ignored. Paths are matched relative to
// each bind mount's own source root.
func PlanMountMasks(host Host, mounts map[string]MountSpec, patterns ExcludePatterns) ([]MountMask, error) {
	if len(patterns) == 0 {
		return nil, nil
	}
	destinations := make([]string, 0, len(mounts))
	for dest := range mounts {
		destinations = append(destinations, dest)
	}
	sort.Strings(destinations)

	var masks []MountMask
	seen := make(map[string]bool)
	for _, dest := range destinations {
		mount := mounts[dest]
		if mount.Kind != MountBind {
			continue
		}
		info, err := host.Stat(mount.Source)
		if err != nil {
			return nil, fmt.Errorf("scanning bind mount %q: %w", mount.Source, err)
		}
		if !info.IsDir() {
			continue
		}
		err = walkBindMount(host, mount.Source, "", func(rel string, isDir, isSymlink bool) (bool, error) {
			if !patterns.Match(rel, isDir) {
				return false, nil
			}
			guestPath := path.Join(filepath.ToSlash(dest), rel)
			if !seen[guestPath] {
				seen[guestPath] = true
				masks = append(masks, MountMask{GuestPath: guestPath, IsDir: isDir && !isSymlink})
			}
			return isDir, nil
		})
		if err != nil {
			return nil, fmt.Errorf("scanning bind mount %q: %w", mount.Source, err)
		}
	}
	return masks, nil
}

func walkBindMount(host Host, root, rel string, visit func(rel string, isDir, isSymlink bool) (bool, error)) error {
	dir := root
	if rel != "" {
		dir = filepath.Join(root, filepath.FromSlash(rel))
	}
	entries, err := host.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		entryRel := entry.Name()
		if rel != "" {
			entryRel = rel + "/" + entry.Name()
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		isDir := info.IsDir()
		isSymlink := info.Mode()&fs.ModeSymlink != 0
		skip, err := visit(entryRel, isDir, isSymlink)
		if err != nil {
			return err
		}
		if isDir && !skip {
			if err := walkBindMount(host, root, entryRel, visit); err != nil {
				return err
			}
		}
	}
	return nil
}

// MountMaskScript generates the guest shell script that bind-mounts empty
// placeholder files or directories over the planned paths. It only adds
// overmounts inside the VM; host files are never modified.
func MountMaskScript(masks []MountMask) string {
	if len(masks) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(`set -eu
mask_root=/run/sandy-mask
rm -rf "$mask_root"
mkdir -p "$mask_root/empty-dir"
: > "$mask_root/empty-file"
mask_path() {
  target=$1
  [ -e "$target" ] || return 0
  if [ -d "$target" ]; then
    mount --bind "$mask_root/empty-dir" "$target"
  else
    mount --bind "$mask_root/empty-file" "$target"
  fi
}
`)
	for _, mask := range masks {
		b.WriteString("mask_path ")
		b.WriteString(shellQuote(mask.GuestPath))
		b.WriteByte('\n')
	}
	return b.String()
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
