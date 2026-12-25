package sandy

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	defaultMaxSlots = 100
	claimLockDelay  = 300 * time.Millisecond
)

// Allocator manages the host resources owned by one launch: the sandbox slot
// used for naming, plugin port claims and their bridge directories. Call
// ReleaseAll when the launch finishes.
type Allocator struct {
	host       Host
	cacheDir   string
	pid        int
	slot       int
	slotLock   string
	portClaims []*PortClaim
}

// NewAllocator builds an allocator rooted in sandy's cache directory.
func NewAllocator(host Host, cacheDir string) *Allocator {
	return &Allocator{host: host, cacheDir: cacheDir, pid: os.Getpid()}
}

// SlotRequest describes a sandbox slot allocation. Ports, when set, reports
// host ports that must be free for a candidate slot.
type SlotRequest struct {
	Max   int
	Ports func(slot int) []int
}

// SlotClaim is a reserved sandbox slot.
type SlotClaim struct {
	Slot int
}

// ClaimSlot reserves the first available slot, skipping slots whose required
// host ports are already in use.
func (a *Allocator) ClaimSlot(req SlotRequest) (*SlotClaim, error) {
	if a.slotLock != "" {
		return nil, errors.New("slot already claimed for this launch")
	}
	max := req.Max
	if max <= 0 {
		max = defaultMaxSlots
	}
	lockDir := filepath.Join(a.cacheDir, "slots")
	for slot := 1; slot <= max; slot++ {
		if !a.slotPortsFree(req.Ports, slot) {
			continue
		}
		lockFile, ok, err := a.claimLock(lockDir, fmt.Sprintf("%d.pid", slot))
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if !a.slotPortsFree(req.Ports, slot) {
			_ = a.host.RemoveAll(lockFile)
			continue
		}
		a.slot = slot
		a.slotLock = lockFile
		return &SlotClaim{Slot: slot}, nil
	}
	return nil, fmt.Errorf("no free sandbox slot in 1..%d", max)
}

func (a *Allocator) slotPortsFree(ports func(int) []int, slot int) bool {
	if ports == nil {
		return true
	}
	for _, port := range ports(slot) {
		if port > 0 && a.host.PortInUse(port) {
			return false
		}
	}
	return true
}

// PortRequest asks for a free host port in Start..End. When BridgeRoot is set,
// the allocator also creates and cleans up a bridge directory for the port
// under the cache directory.
type PortRequest struct {
	Start      int
	End        int
	BridgeRoot string
}

// PortClaim is a reserved host port and optional bridge directory.
type PortClaim struct {
	Port      int
	BridgeDir string
	lockFile  string
}

// ClaimPort reserves the first free port in the requested range, preferring
// the port aligned with the already claimed sandbox slot when possible.
func (a *Allocator) ClaimPort(req PortRequest) (*PortClaim, error) {
	if req.Start <= 0 || req.End < req.Start {
		return nil, fmt.Errorf("invalid port range %d..%d", req.Start, req.End)
	}
	lockDir := filepath.Join(a.cacheDir, "ports")
	bridgeRoot := ""
	if req.BridgeRoot != "" {
		bridgeRoot = filepath.Join(a.cacheDir, req.BridgeRoot)
		lockDir = bridgeRoot
	}
	if err := a.host.MkdirAll(lockDir, 0o755); err != nil {
		return nil, err
	}

	preferred := 0
	if a.slot > 0 {
		if candidate := req.Start + a.slot - 1; candidate >= req.Start && candidate <= req.End {
			preferred = candidate
		}
	}
	if preferred > 0 {
		claim, err := a.tryClaimPort(preferred, lockDir, bridgeRoot)
		if err != nil || claim != nil {
			return claim, err
		}
	}
	for port := req.Start; port <= req.End; port++ {
		if port == preferred {
			continue
		}
		claim, err := a.tryClaimPort(port, lockDir, bridgeRoot)
		if err != nil || claim != nil {
			return claim, err
		}
	}
	return nil, fmt.Errorf("no free port between %d and %d", req.Start, req.End)
}

func (a *Allocator) tryClaimPort(port int, lockDir, bridgeRoot string) (*PortClaim, error) {
	lockFile, ok, err := a.claimLock(lockDir, fmt.Sprintf("%d.pid", port))
	if err != nil || !ok {
		return nil, err
	}
	a.host.Sleep(claimLockDelay)
	data, err := a.host.ReadFile(lockFile)
	if err != nil || strings.TrimSpace(string(data)) != strconv.Itoa(a.pid) {
		return nil, nil
	}
	if a.host.PortInUse(port) {
		_ = a.host.RemoveAll(lockFile)
		return nil, nil
	}
	claim := &PortClaim{Port: port, lockFile: lockFile}
	if bridgeRoot != "" {
		bridgeDir := filepath.Join(bridgeRoot, strconv.Itoa(port))
		_ = a.host.RemoveAll(bridgeDir)
		if err := a.host.MkdirAll(bridgeDir, 0o755); err != nil {
			_ = a.host.RemoveAll(lockFile)
			return nil, err
		}
		claim.BridgeDir = bridgeDir
	}
	a.portClaims = append(a.portClaims, claim)
	return claim, nil
}

func (a *Allocator) claimLock(dir, name string) (string, bool, error) {
	if err := a.host.MkdirAll(dir, 0o755); err != nil {
		return "", false, err
	}
	lockFile := filepath.Join(dir, name)
	if data, err := a.host.ReadFile(lockFile); err == nil {
		if oldPID, convErr := strconv.Atoi(strings.TrimSpace(string(data))); convErr == nil && !a.host.ProcessAlive(oldPID) {
			_ = a.host.RemoveAll(lockFile)
		}
	}
	tmp := filepath.Join(dir, fmt.Sprintf(".claim.%d", a.pid))
	if err := a.host.WriteFile(tmp, []byte(strconv.Itoa(a.pid)+"\n"), 0o644); err != nil {
		return "", false, err
	}
	defer func() { _ = a.host.RemoveAll(tmp) }()

	if err := a.host.Link(tmp, lockFile); err != nil {
		return "", false, nil
	}
	data, err := a.host.ReadFile(lockFile)
	if err != nil || strings.TrimSpace(string(data)) != strconv.Itoa(a.pid) {
		return "", false, nil
	}
	return lockFile, true, nil
}

// ReleaseAll removes every port claim, bridge directory and slot reserved by
// this allocator.
func (a *Allocator) ReleaseAll() {
	for i := len(a.portClaims) - 1; i >= 0; i-- {
		claim := a.portClaims[i]
		if claim.BridgeDir != "" {
			_ = a.host.RemoveAll(claim.BridgeDir)
		}
		_ = a.host.RemoveAll(claim.lockFile)
	}
	a.portClaims = nil
	if a.slotLock != "" {
		_ = a.host.RemoveAll(a.slotLock)
	}
	a.slotLock = ""
	a.slot = 0
}
