package sandy

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type fsTestHost struct {
	Host
}

func (fsTestHost) ReadDir(path string) ([]fs.DirEntry, error) { return os.ReadDir(path) }
func (fsTestHost) Stat(path string) (fs.FileInfo, error)      { return os.Stat(path) }
func (fsTestHost) Platform() (string, string)                 { return "linux", "amd64" }
func (fsTestHost) KVM() (bool, bool)                          { return true, true }

func mustPatterns(t *testing.T, raw ...string) ExcludePatterns {
	t.Helper()
	patterns, err := ParseExcludePatterns(raw)
	if err != nil {
		t.Fatal(err)
	}
	return patterns
}

func TestParseExcludePatternsNormalizesAndValidates(t *testing.T) {
	patterns := mustPatterns(t, "./.env", "/secrets/", "src/**/*.go")
	if got, want := patterns.Raw(), []string{".env", "secrets/", "src/**/*.go"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("raw = %v, want %v", got, want)
	}
	for _, bad := range []string{"", "   ", "/", "./", "a//b", "../secret", "a/./b", "[bad"} {
		if _, err := ParseExcludePatterns([]string{bad}); err == nil {
			t.Fatalf("ParseExcludePatterns(%q) succeeded, want error", bad)
		}
	}
}

func TestExcludePatternsMatch(t *testing.T) {
	tests := []struct {
		pattern string
		path    string
		isDir   bool
		want    bool
	}{
		{".env", ".env", false, true},
		{".env", "sub/.env", false, true},
		{".env", ".env.local", false, false},
		{".env", "app.env", false, false},
		{".env.*", ".env.local", false, true},
		{".env.*", "sub/.env.production", false, true},
		{".env.*", ".env", false, false},
		{"secrets/", "secrets", true, true},
		{"secrets/", "secrets", false, false},
		{"secrets/", "sub/secrets", true, true},
		{"secrets/", "secrets/key", false, true},
		{"config/.env", "config/.env", false, true},
		{"config/.env", "sub/config/.env", false, false},
		{"config/.env", "config/app.env", false, false},
		{"config/.env", "config/.env/child", false, true},
		{"/root.txt", "root.txt", false, true},
		{"/root.txt", "sub/root.txt", false, false},
		{"**/.env", ".env", false, true},
		{"**/.env", "a/b/.env", false, true},
		{"**/.env", "a/b/.env.local", false, false},
		{"src/**/*.go", "src/main.go", false, true},
		{"src/**/*.go", "src/a/b/main.go", false, true},
		{"src/**/*.go", "other/main.go", false, false},
		{"a/*/c", "a/b/c", false, true},
		{"a/*/c", "a/b/d/c", false, false},
	}
	for _, tc := range tests {
		got := mustPatterns(t, tc.pattern).Match(tc.path, tc.isDir)
		if got != tc.want {
			t.Errorf("Match(%q, %q, isDir=%v) = %v, want %v", tc.pattern, tc.path, tc.isDir, got, tc.want)
		}
	}
}

func writeTreeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPlanMountMasksAppliesPerBindRoot(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	extra := filepath.Join(root, "extra")
	named := filepath.Join(root, "named")
	writeTreeFile(t, filepath.Join(project, ".env"))
	writeTreeFile(t, filepath.Join(project, "sub", ".env"))
	writeTreeFile(t, filepath.Join(project, ".env.local"))
	writeTreeFile(t, filepath.Join(project, "secrets", "key"))
	writeTreeFile(t, filepath.Join(project, "secrets", ".env"))
	writeTreeFile(t, filepath.Join(project, "config", ".env"))
	writeTreeFile(t, filepath.Join(extra, ".env"))
	writeTreeFile(t, filepath.Join(extra, "nested", "secrets", "token"))
	writeTreeFile(t, filepath.Join(named, ".env"))

	mounts := map[string]MountSpec{
		"/workspace": {Kind: MountBind, Source: project},
		"/extra":     {Kind: MountBind, Source: extra},
		"/named":     {Kind: MountNamed, Source: named},
	}
	patterns := mustPatterns(t, ".env", "secrets/", "config/.env")
	masks, err := PlanMountMasks(fsTestHost{}, mounts, patterns)
	if err != nil {
		t.Fatal(err)
	}
	want := []MountMask{
		{GuestPath: "/extra/.env"},
		{GuestPath: "/extra/nested/secrets", IsDir: true},
		{GuestPath: "/workspace/.env"},
		{GuestPath: "/workspace/config/.env"},
		{GuestPath: "/workspace/secrets", IsDir: true},
		{GuestPath: "/workspace/sub/.env"},
	}
	if !reflect.DeepEqual(masks, want) {
		t.Fatalf("masks = %+v, want %+v", masks, want)
	}
}

func TestPlanMountMasksEmptyPatternsSkipsScan(t *testing.T) {
	mounts := map[string]MountSpec{
		"/workspace": {Kind: MountBind, Source: "/does/not/exist"},
	}
	masks, err := PlanMountMasks(fsTestHost{}, mounts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(masks) != 0 {
		t.Fatalf("masks = %+v, want none", masks)
	}
}

func TestMountMaskScriptQuotesPaths(t *testing.T) {
	if got := MountMaskScript(nil); got != "" {
		t.Fatalf("empty script = %q", got)
	}
	script := MountMaskScript([]MountMask{
		{GuestPath: "/workspace/.env"},
		{GuestPath: "/workspace/it's", IsDir: true},
	})
	for _, want := range []string{
		"set -eu",
		"mask_path '/workspace/.env'",
		`mask_path '/workspace/it'\''s'`,
		`mount --bind "$mask_root/empty-file" "$target"`,
		`mount --bind "$mask_root/empty-dir" "$target"`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("script missing %q:\n%s", want, script)
		}
	}
}
