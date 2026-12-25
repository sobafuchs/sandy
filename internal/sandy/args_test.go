package sandy

import (
	"testing"
)

func TestParseArgs(t *testing.T) {
	cfg, err := ParseArgs([]string{"opencode", "-v", "./a:/workspace/a:ro", "-v", "../b:/workspace/b", "."})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Agent != AgentOpencode {
		t.Fatalf("agent = %q", cfg.Agent)
	}
	if cfg.Dir != "." {
		t.Fatalf("dir = %q", cfg.Dir)
	}
	if len(cfg.Mounts) != 2 || cfg.Mounts[0] != "./a:/workspace/a:ro" {
		t.Fatalf("mounts = %v", cfg.Mounts)
	}

	if _, err := ParseArgs([]string{"opencode"}); err == nil {
		t.Fatal("expected usage error")
	}
	if _, err := ParseArgs([]string{"other", "."}); err == nil {
		t.Fatal("expected unknown agent error")
	}
	if _, err := ParseArgs([]string{"claude", "--scratch", "."}); err == nil {
		t.Fatal("expected unknown option error")
	}
}

func TestResolveProfile(t *testing.T) {
	if p, err := ResolveProfile(func(string) string { return "" }); err != nil || p != ProfilePersonal {
		t.Fatalf("default = %q, %v", p, err)
	}
	if p, _ := ResolveProfile(func(k string) string {
		if k == "HOMEBREW_BREW_PROFILE" {
			return "work"
		}
		return ""
	}); p != ProfileWork {
		t.Fatalf("brew profile = %q", p)
	}
	if _, err := ResolveProfile(func(string) string { return "bogus" }); err == nil {
		t.Fatal("expected invalid profile error")
	}
}

func TestNameVM(t *testing.T) {
	if got := NameVM("/Users/me/projects/dotfiles", 1); got != "dotfiles-1" {
		t.Fatalf("got %q", got)
	}
	if got := NameVM("/tmp/my repo", 2); got != "my-repo-2" {
		t.Fatalf("got %q", got)
	}
}

func TestParseMount(t *testing.T) {
	m, err := ParseMount("~/x:/workspace/x:ro")
	if err != nil {
		t.Fatal(err)
	}
	if !m.ReadOnly || m.Source != "~/x" || m.Dest != "/workspace/x" {
		t.Fatalf("mount = %+v", m)
	}
}
