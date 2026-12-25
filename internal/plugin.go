package sandy

import "context"

// Plugin is a built-in sandy capability compiled into the binary. A plugin can
// contribute to the shared agent-base snapshot, per-agent provisioning, and each
// launched sandbox, along with host-side hooks for the resources it allocates.
type Plugin interface {
	// Name is the stable identifier used for ordering and future config.
	Name() string
	// Title is the human-readable label shown when the plugin opens host URLs.
	Title() string

	// Base returns the plugin's contributions to the shared agent-base snapshot.
	Base(assetsDir string) (BaseContribution, error)
	// Provision returns the plugin's contributions for one agent's provisioning VM.
	Provision(agent Agent, assetsDir string) (ProvisionContribution, error)
	// Launch allocates host resources and returns the plugin's per-launch setup.
	Launch(LaunchContext) (LaunchContribution, error)
}

// GuestFile is a file written into a sandbox before its scripts run.
type GuestFile struct {
	Path string
	Data []byte
}

// BaseContribution is what a plugin adds to the shared agent-base snapshot.
type BaseContribution struct {
	Env    map[string]string
	Script string
	Files  []GuestFile
	Tools  []string
}

// ProvisionContribution is what a plugin adds to an agent's provisioning VM.
type ProvisionContribution struct {
	Env    map[string]string
	Mounts map[string]MountSpec
	Script string
	Files  []GuestFile
}

// LaunchContext is the host-side input available when preparing a launch.
type LaunchContext struct {
	Host       Host
	Agent      Agent
	ProjectDir string
	CacheDir   string
}

// LaunchContribution is what a plugin adds to a launched sandbox. Host hooks
// start the plugin's background work and release resources it allocated.
type LaunchContribution struct {
	Env     map[string]string
	Mounts  map[string]MountSpec
	Ports   []PortSpec
	Files   []GuestFile
	Slot    int
	Watch   func(ctx context.Context, host Host)
	Cleanup func(host Host)
}

// PluginRegistry holds the built-in plugins compiled into sandy.
type PluginRegistry struct {
	plugins []Plugin
}

// NewPluginRegistry builds a registry from the given plugins.
func NewPluginRegistry(plugins ...Plugin) PluginRegistry {
	return PluginRegistry{plugins: append([]Plugin(nil), plugins...)}
}

// BuiltinPlugins returns the registry of plugins compiled into sandy.
func BuiltinPlugins() PluginRegistry {
	return NewPluginRegistry(plannotatorPlugin{})
}

// All returns the registered plugins in order.
func (r PluginRegistry) All() []Plugin {
	return append([]Plugin(nil), r.plugins...)
}

// Lookup returns the plugin with the given name.
func (r PluginRegistry) Lookup(name string) (Plugin, bool) {
	for _, plugin := range r.plugins {
		if plugin.Name() == name {
			return plugin, true
		}
	}
	return nil, false
}
