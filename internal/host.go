package sandy

import (
	"context"
	"io/fs"
	"time"
)

// Cmd describes a host command. Env is appended to the inherited environment.
type Cmd struct {
	Path string
	Args []string
	Env  []string
}

// Host is the host I/O surface not provided by the microsandbox SDK.
type Host interface {
	Getenv(key string) string
	HomeDir() (string, error)
	LookPath(file string) (string, error)

	ReadFile(path string) ([]byte, error)
	WriteFile(path string, data []byte, perm fs.FileMode) error
	MkdirAll(path string, perm fs.FileMode) error
	RemoveAll(path string) error
	ReadDir(path string) ([]fs.DirEntry, error)
	Link(oldname, newname string) error
	Stat(path string) (fs.FileInfo, error)

	// Run inherits stdin, stdout and stderr.
	Run(ctx context.Context, cmd Cmd) error
	// RunNoInput connects stdin to the null device.
	RunNoInput(ctx context.Context, cmd Cmd) error
	// Output captures stdout; stderr is discarded.
	Output(ctx context.Context, cmd Cmd) (string, error)
	// CombinedOutput captures stdout and stderr together.
	CombinedOutput(ctx context.Context, cmd Cmd) (string, error)
	// OutputWithInput attaches stdin and returns stdout and stderr separately.
	OutputWithInput(ctx context.Context, cmd Cmd, stdin []byte) (stdout, stderr []byte, err error)

	Printf(format string, args ...any)
	PrintfErr(format string, args ...any)

	PortInUse(port int) bool
	ProcessAlive(pid int) bool
	OpenURL(label, url string)
	Sleep(d time.Duration)

	// Platform returns the host GOOS and GOARCH (for example "linux", "amd64").
	Platform() (goos, goarch string)
	// KVM reports whether /dev/kvm is present and can be opened for use.
	KVM() (present, accessible bool)
}
