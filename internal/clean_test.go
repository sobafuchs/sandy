package sandy

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type cleanTestEngine struct {
	installed bool
	names     []string
	removed   []string
	listErr   error
	removeErr map[string]error
	listCalls int
}

func (e *cleanTestEngine) EnsureRuntime(context.Context) error { return nil }

func (e *cleanTestEngine) CreateSandbox(context.Context, string, SandboxSpec) (Sandbox, error) {
	return nil, nil
}

func (e *cleanTestEngine) SpawnSandbox(context.Context, string, string, RestoreSpec) (Sandbox, error) {
	return nil, nil
}

func (e *cleanTestEngine) LaunchSandbox(context.Context, string, string, RestoreSpec, []byte, string) (Sandbox, error) {
	return nil, nil
}

func (e *cleanTestEngine) SnapshotExists(context.Context, string) (bool, error) {
	return false, nil
}

func (e *cleanTestEngine) RemoveSnapshotGroup(context.Context, string) error { return nil }

func (e *cleanTestEngine) RuntimeInstalled() bool { return e.installed }

func (e *cleanTestEngine) ListSandboxNames(context.Context) ([]string, error) {
	e.listCalls++
	return e.names, e.listErr
}

func (e *cleanTestEngine) RemoveSandbox(_ context.Context, name string) error {
	if err := e.removeErr[name]; err != nil {
		return err
	}
	e.removed = append(e.removed, name)
	return nil
}

func TestParseArgsClean(t *testing.T) {
	if _, err := ParseArgs([]string{"clean"}); !errors.Is(err, ErrClean) {
		t.Fatalf("ParseArgs(clean) error = %v, want ErrClean", err)
	}
	if !strings.Contains(Usage, "sandy clean") {
		t.Fatalf("Usage missing clean:\n%s", Usage)
	}
	if _, err := ParseArgs([]string{"clean", "extra"}); errors.Is(err, ErrClean) {
		t.Fatal("ParseArgs(clean extra) must not be the flag-less clean command")
	}
}

func TestIsLeftoverSandbox(t *testing.T) {
	for name, want := range map[string]bool{
		"agent-base-build":      true,
		"sandy-provision-123":   true,
		"agent-base-verify-123": true,
		"sandy-provision-":      true,
		"agent-base":            false,
		"agent-base-build-2":    false,
		"agent-base-verify":     false,
		"sandy-provision":       false,
		"foo-1":                 false,
		"myproject-1":           false,
		"opencode":              false,
	} {
		if got := isLeftoverSandbox(name); got != want {
			t.Errorf("isLeftoverSandbox(%q) = %v, want %v", name, got, want)
		}
	}
}

func seedCleanClaims(host *allocatorTestHost) string {
	cache := "/home/u/.cache/sandy"
	const (
		dead  = "999991\n"
		alive = "424242\n"
	)
	host.alive[424242] = true
	host.files[cache+"/slots/1.pid"] = []byte(dead)
	host.files[cache+"/slots/2.pid"] = []byte(alive)
	host.files[cache+"/slots/.claim.999991"] = []byte(dead)
	host.files[cache+"/slots/.claim.424242"] = []byte(alive)
	host.files[cache+"/slots/3.pid"] = []byte("not-a-pid\n")
	host.files[cache+"/slots/foo.pid"] = []byte(dead)
	host.files[cache+"/ports/19432.pid"] = []byte(dead)
	host.files[cache+"/ports/19433.pid"] = []byte(alive)
	host.files[cache+"/plannotator-browser/19434.pid"] = []byte(dead)
	host.dirs[cache+"/plannotator-browser/19434"] = true
	host.files[cache+"/plannotator-browser/19434/url.1"] = []byte("http://localhost")
	host.files[cache+"/plannotator-browser/19435.pid"] = []byte(alive)
	host.dirs[cache+"/plannotator-browser/19435"] = true
	// Runtime state is never a claim dir, even with a dead-looking pid.
	host.files[cache+"/runtime/777.pid"] = []byte(dead)
	host.dirs[cache+"/runtime"] = true
	return cache
}

func TestCleanRemovesStaleClaimsAndLeftoverSandboxes(t *testing.T) {
	host := newAllocatorTestHost()
	cache := seedCleanClaims(host)
	engine := &cleanTestEngine{
		installed: true,
		names: []string{
			"foo-1",
			"sandy-provision-42",
			"agent-base",
			"agent-base-build",
			"agent-base-build-2",
			"agent-base-verify-42",
		},
	}

	if err := Clean(context.Background(), host, engine); err != nil {
		t.Fatal(err)
	}

	for _, gone := range []string{
		cache + "/slots/1.pid",
		cache + "/slots/.claim.999991",
		cache + "/ports/19432.pid",
		cache + "/plannotator-browser/19434.pid",
	} {
		if _, ok := host.files[gone]; ok {
			t.Errorf("stale claim %s was kept", gone)
		}
	}
	if host.dirs[cache+"/plannotator-browser/19434"] {
		t.Error("stale bridge dir was kept")
	}
	for _, kept := range []string{
		cache + "/slots/2.pid",
		cache + "/slots/.claim.424242",
		cache + "/slots/3.pid",
		cache + "/slots/foo.pid",
		cache + "/ports/19433.pid",
		cache + "/plannotator-browser/19435.pid",
		cache + "/runtime/777.pid",
	} {
		if _, ok := host.files[kept]; !ok {
			t.Errorf("live/unparseable claim %s was removed", kept)
		}
	}
	if !host.dirs[cache+"/plannotator-browser/19435"] {
		t.Error("live bridge dir was removed")
	}

	wantRemoved := []string{"agent-base-build", "agent-base-verify-42", "sandy-provision-42"}
	if strings.Join(engine.removed, ",") != strings.Join(wantRemoved, ",") {
		t.Fatalf("removed sandboxes = %v, want %v", engine.removed, wantRemoved)
	}
	out := host.out.String()
	for _, want := range []string{
		"removed stale claim " + cache + "/slots/1.pid",
		"removed stale claim " + cache + "/plannotator-browser/19434",
		"removed sandbox agent-base-build",
		"cache dir: " + cache,
		"delete " + cache + " for a full reset",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "removed sandbox agent-base\n") || strings.Contains(out, "removed sandbox foo-1") {
		t.Errorf("output removed a kept sandbox:\n%s", out)
	}
}

func TestCleanSkipsSandboxesWithoutRuntime(t *testing.T) {
	host := newAllocatorTestHost()
	cache := seedCleanClaims(host)
	engine := &cleanTestEngine{
		installed: false,
		names:     []string{"agent-base-build", "sandy-provision-1"},
	}

	if err := Clean(context.Background(), host, engine); err != nil {
		t.Fatal(err)
	}
	if engine.listCalls != 0 {
		t.Fatalf("ListSandboxNames called %d times without runtime, want 0", engine.listCalls)
	}
	if len(engine.removed) != 0 {
		t.Fatalf("removed sandboxes without runtime = %v", engine.removed)
	}
	if _, ok := host.files[cache+"/slots/1.pid"]; ok {
		t.Fatal("stale claim was kept when runtime absent")
	}
	if !strings.Contains(host.out.String(), "skipped sandboxes: microsandbox runtime not installed") {
		t.Fatalf("output missing skipped notice:\n%s", host.out.String())
	}
}

func TestCleanWithNilEngineCleansClaims(t *testing.T) {
	host := newAllocatorTestHost()
	cache := seedCleanClaims(host)

	if err := Clean(context.Background(), host, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := host.files[cache+"/slots/1.pid"]; ok {
		t.Fatal("stale claim was kept with nil engine")
	}
	if !strings.Contains(host.out.String(), "skipped sandboxes") {
		t.Fatalf("output missing skipped notice:\n%s", host.out.String())
	}
}

func TestCleanReportsSandboxErrorsAndContinues(t *testing.T) {
	host := newAllocatorTestHost()
	engine := &cleanTestEngine{
		installed: true,
		names:     []string{"agent-base-build", "sandy-provision-9"},
		removeErr: map[string]error{"agent-base-build": errors.New("boom")},
	}

	if err := Clean(context.Background(), host, engine); err != nil {
		t.Fatal(err)
	}
	if len(engine.removed) != 1 || engine.removed[0] != "sandy-provision-9" {
		t.Fatalf("removed = %v, want only sandy-provision-9", engine.removed)
	}
	if !strings.Contains(host.errOut.String(), "warning: removing sandbox agent-base-build: boom") {
		t.Fatalf("stderr missing warning:\n%s", host.errOut.String())
	}
}
