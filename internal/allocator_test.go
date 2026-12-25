package sandy

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

type allocatorTestHost struct {
	Host
	files  map[string][]byte
	dirs   map[string]bool
	ports  map[int]bool
	alive  map[int]bool
	sleeps int
	env    map[string]string
	home   string
	out    strings.Builder
	errOut strings.Builder
}

func newAllocatorTestHost() *allocatorTestHost {
	return &allocatorTestHost{
		files: map[string][]byte{},
		dirs:  map[string]bool{},
		ports: map[int]bool{},
		alive: map[int]bool{},
		env:   map[string]string{},
		home:  "/home/u",
	}
}

func (h *allocatorTestHost) Getenv(key string) string { return h.env[key] }

func (h *allocatorTestHost) HomeDir() (string, error) { return h.home, nil }

func (h *allocatorTestHost) Printf(format string, args ...any) {
	fmt.Fprintf(&h.out, format, args...)
}

func (h *allocatorTestHost) PrintfErr(format string, args ...any) {
	fmt.Fprintf(&h.errOut, format, args...)
}

type fakeDirEntry struct {
	name string
	dir  bool
}

func (e fakeDirEntry) Name() string               { return e.name }
func (e fakeDirEntry) IsDir() bool                { return e.dir }
func (e fakeDirEntry) Type() fs.FileMode          { return 0 }
func (e fakeDirEntry) Info() (fs.FileInfo, error) { return nil, nil }

// ReadDir derives entries from the fake file/dir maps so tests can
// describe a cache tree by seeding paths.
func (h *allocatorTestHost) ReadDir(path string) ([]fs.DirEntry, error) {
	seen := map[string]bool{}
	var entries []fs.DirEntry
	add := func(name string, isDir bool) {
		if seen[name] {
			return
		}
		seen[name] = true
		entries = append(entries, fakeDirEntry{name: name, dir: isDir})
	}
	consider := func(p string, isDir bool) {
		if filepath.Dir(p) == path {
			add(filepath.Base(p), isDir)
			return
		}
		if rel, err := filepath.Rel(path, p); err == nil && !strings.HasPrefix(rel, "..") {
			if first, _, found := strings.Cut(rel, "/"); found {
				add(first, true)
			}
		}
	}
	for p := range h.dirs {
		consider(p, true)
	}
	for p := range h.files {
		consider(p, false)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}

func (h *allocatorTestHost) ReadFile(path string) ([]byte, error) {
	if data, ok := h.files[path]; ok {
		return data, nil
	}
	return nil, os.ErrNotExist
}

func (h *allocatorTestHost) WriteFile(path string, data []byte, _ os.FileMode) error {
	h.files[path] = append([]byte(nil), data...)
	return nil
}

func (h *allocatorTestHost) MkdirAll(path string, _ os.FileMode) error {
	h.dirs[path] = true
	return nil
}

func (h *allocatorTestHost) RemoveAll(path string) error {
	prefix := path + "/"
	for name := range h.files {
		if name == path || strings.HasPrefix(name, prefix) {
			delete(h.files, name)
		}
	}
	for name := range h.dirs {
		if name == path || strings.HasPrefix(name, prefix) {
			delete(h.dirs, name)
		}
	}
	return nil
}

func (h *allocatorTestHost) Link(oldname, newname string) error {
	if _, exists := h.files[newname]; exists {
		return os.ErrExist
	}
	data, ok := h.files[oldname]
	if !ok {
		return os.ErrNotExist
	}
	h.files[newname] = append([]byte(nil), data...)
	return nil
}

func (h *allocatorTestHost) ProcessAlive(pid int) bool {
	return h.alive[pid] || pid == os.Getpid()
}

func (h *allocatorTestHost) PortInUse(port int) bool {
	return h.ports[port]
}

func (h *allocatorTestHost) Sleep(time.Duration) { h.sleeps++ }

func (h *allocatorTestHost) Platform() (string, string) { return "linux", "amd64" }

func (h *allocatorTestHost) KVM() (bool, bool) { return true, true }

func TestAllocatorClaimSlotSkipsOccupiedPortsAndActiveSlots(t *testing.T) {
	host := newAllocatorTestHost()
	host.ports[opencodeHostStart] = true
	req := SlotRequest{
		Max: 3,
		Ports: func(slot int) []int {
			return []int{opencodeHostStart + slot - 1}
		},
	}

	first := NewAllocator(host, "/cache")
	claim, err := first.ClaimSlot(req)
	if err != nil {
		t.Fatal(err)
	}
	if claim.Slot != 2 {
		t.Fatalf("first slot = %d, want 2", claim.Slot)
	}
	if _, ok := host.files["/cache/slots/2.pid"]; !ok {
		t.Fatal("slot lock file was not created")
	}

	second := NewAllocator(host, "/cache")
	claim2, err := second.ClaimSlot(req)
	if err != nil {
		t.Fatal(err)
	}
	if claim2.Slot != 3 {
		t.Fatalf("second slot = %d, want 3", claim2.Slot)
	}

	first.ReleaseAll()
	if _, ok := host.files["/cache/slots/2.pid"]; ok {
		t.Fatal("slot lock file was not cleaned up")
	}
}

func TestAllocatorClaimSlotRemovesStaleLock(t *testing.T) {
	host := newAllocatorTestHost()
	host.files["/cache/slots/1.pid"] = []byte("999999\n")
	host.alive[999999] = false

	allocator := NewAllocator(host, "/cache")
	claim, err := allocator.ClaimSlot(SlotRequest{Max: 1})
	if err != nil {
		t.Fatal(err)
	}
	if claim.Slot != 1 {
		t.Fatalf("slot = %d, want 1", claim.Slot)
	}
	if got := strings.TrimSpace(string(host.files["/cache/slots/1.pid"])); got != strconv.Itoa(os.Getpid()) {
		t.Fatalf("slot lock pid = %q, want %d", got, os.Getpid())
	}
}

func TestAllocatorClaimPortSkipsUsedPortsAndCleansBridge(t *testing.T) {
	host := newAllocatorTestHost()
	host.ports[19432] = true

	allocator := NewAllocator(host, "/cache")
	claim, err := allocator.ClaimPort(PortRequest{Start: 19432, End: 19434, BridgeRoot: "plugin-bridge"})
	if err != nil {
		t.Fatal(err)
	}
	if claim.Port != 19433 {
		t.Fatalf("port = %d, want 19433", claim.Port)
	}
	if want := "/cache/plugin-bridge/19433"; claim.BridgeDir != want {
		t.Fatalf("bridge dir = %q, want %q", claim.BridgeDir, want)
	}
	if !host.dirs[claim.BridgeDir] {
		t.Fatal("bridge directory was not created")
	}
	if _, ok := host.files["/cache/plugin-bridge/19433.pid"]; !ok {
		t.Fatal("port lock file was not created")
	}

	allocator.ReleaseAll()
	if host.dirs[claim.BridgeDir] {
		t.Fatal("bridge directory was not cleaned up")
	}
	if _, ok := host.files["/cache/plugin-bridge/19433.pid"]; ok {
		t.Fatal("port lock file was not cleaned up")
	}
}

func TestAllocatorClaimPortPrefersSlotOffset(t *testing.T) {
	host := newAllocatorTestHost()
	host.ports[opencodeHostStart] = true

	allocator := NewAllocator(host, "/cache")
	slot, err := allocator.ClaimSlot(SlotRequest{
		Max: 3,
		Ports: func(slot int) []int {
			return []int{opencodeHostStart + slot - 1}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if slot.Slot != 2 {
		t.Fatalf("slot = %d, want 2", slot.Slot)
	}

	claim, err := allocator.ClaimPort(PortRequest{Start: 19432, End: 19434, BridgeRoot: "plugin-bridge"})
	if err != nil {
		t.Fatal(err)
	}
	if claim.Port != 19433 {
		t.Fatalf("port = %d, want slot-aligned 19433", claim.Port)
	}
}

func TestAllocatorClaimPortSkipsActiveAndStaleClaims(t *testing.T) {
	host := newAllocatorTestHost()
	host.alive[424242] = true
	host.files["/cache/plugin-bridge/19432.pid"] = []byte("424242\n")
	host.files["/cache/plugin-bridge/19433.pid"] = []byte("999999\n")
	host.alive[999999] = false
	host.dirs["/cache/plugin-bridge/19433"] = true

	allocator := NewAllocator(host, "/cache")
	claim, err := allocator.ClaimPort(PortRequest{Start: 19432, End: 19434, BridgeRoot: "plugin-bridge"})
	if err != nil {
		t.Fatal(err)
	}
	if claim.Port != 19433 {
		t.Fatalf("port = %d, want stale claim reuse at 19433", claim.Port)
	}
	if !host.dirs[claim.BridgeDir] {
		t.Fatal("reclaimed bridge directory was not created")
	}
}

func TestAllocatorClaimPortExhausted(t *testing.T) {
	host := newAllocatorTestHost()
	host.ports[19432] = true

	allocator := NewAllocator(host, "/cache")
	_, err := allocator.ClaimPort(PortRequest{Start: 19432, End: 19432})
	if err == nil {
		t.Fatal("expected port exhaustion error")
	}
	if !strings.Contains(err.Error(), "no free port") {
		t.Fatalf("error = %v", err)
	}
}

func TestAllocatorClaimSlotRejectsSecondClaim(t *testing.T) {
	host := newAllocatorTestHost()
	allocator := NewAllocator(host, "/cache")
	if _, err := allocator.ClaimSlot(SlotRequest{Max: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := allocator.ClaimSlot(SlotRequest{Max: 1}); err == nil {
		t.Fatal("expected duplicate slot claim error")
	}
}
