package sandy

import "context"

type SandboxSpec struct {
	Image      string
	CPUs       int
	MemoryMiB  int
	Restricted bool
	Env        map[string]string
	Network    *NetworkConfig
	Replace    bool
}

type RestoreSpec struct {
	CPUs       int
	MemoryMiB  int
	Restricted bool
	Env        map[string]string
	Workdir    string
	Network    *NetworkConfig
	Mounts     map[string]MountSpec
	Ports      []PortSpec
	Vsock      []VsockSpec
}

type MountKind string

const (
	MountBind  MountKind = "bind"
	MountNamed MountKind = "named"
)

type MountSpec struct {
	Kind     MountKind `json:"kind"`
	Source   string    `json:"source"`
	Readonly bool      `json:"readonly,omitempty"`
}

type PortSpec struct {
	HostPort  int `json:"hostPort"`
	GuestPort int `json:"guestPort"`
}

type VsockSpec struct {
	HostSocket string
	Port       int
}

// Engine is the microsandbox SDK surface sandy depends on.
type Engine interface {
	EnsureRuntime(ctx context.Context) error
	CreateSandbox(ctx context.Context, name string, spec SandboxSpec) (Sandbox, error)
	SpawnSandbox(ctx context.Context, group, name string, spec RestoreSpec) (Sandbox, error)
	LaunchSandbox(ctx context.Context, group, name string, spec RestoreSpec, networkYAML []byte, restrictedFile string) (Sandbox, error)
	SnapshotExists(ctx context.Context, group string) (bool, error)
	RemoveSnapshotGroup(ctx context.Context, group string) error

	// RuntimeInstalled reports whether a microsandbox runtime already
	// resolves, without installing one. ListSandboxNames returns the
	// persisted sandboxes in sandy's isolated runtime home.
	// RemoveSandbox force-stops and removes one sandbox by name; it
	// must not touch named volumes or snapshots.
	RuntimeInstalled() bool
	ListSandboxNames(ctx context.Context) ([]string, error)
	RemoveSandbox(ctx context.Context, name string) error
}

// Sandbox is one running VM.
type Sandbox interface {
	WriteFile(ctx context.Context, guestPath string, data []byte) error
	RunScript(ctx context.Context, script string, out, errOut func(string)) (int, error)
	AttachShell(ctx context.Context, script, workdir string) (int, error)
	Snapshot(ctx context.Context, group string) error
	Destroy(ctx context.Context) error
	Close() error
}

type ExitError struct{ Code int }

func (e *ExitError) Error() string { return "sandbox command failed" }
