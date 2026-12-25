package sandy

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
)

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
	Path string `json:"path"`
	Data []byte `json:"data,omitempty"`
}

// BaseContribution is what a plugin adds to the shared agent-base snapshot.
type BaseContribution struct {
	Env    map[string]string `json:"env,omitempty"`
	Script string            `json:"script,omitempty"`
	Files  []GuestFile       `json:"files,omitempty"`
	Tools  []string          `json:"tools,omitempty"`
}

// ProvisionContribution is what a plugin adds to an agent's provisioning VM.
type ProvisionContribution struct {
	Env    map[string]string    `json:"env,omitempty"`
	Mounts map[string]MountSpec `json:"mounts,omitempty"`
	Script string               `json:"script,omitempty"`
	Files  []GuestFile          `json:"files,omitempty"`
}

// LaunchContext is the host-side input available when preparing a launch.
// Plugins claim host resources through Allocator.
type LaunchContext struct {
	Host       Host
	Agent      Agent
	ProjectDir string
	CacheDir   string
	Allocator  *Allocator
}

// LaunchContribution is what a plugin adds to a launched sandbox. Host hooks
// start the plugin's background work.
type LaunchContribution struct {
	Env    map[string]string                    `json:"env,omitempty"`
	Mounts map[string]MountSpec                 `json:"mounts,omitempty"`
	Ports  []PortSpec                           `json:"ports,omitempty"`
	Files  []GuestFile                          `json:"files,omitempty"`
	Watch  func(ctx context.Context, host Host) `json:"-"`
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

// Enabled returns the built-in plugins whose configuration enables them, in
// registry order. Unknown configured plugin names are rejected.
func (r PluginRegistry) Enabled(config map[string]PluginSettings) ([]Plugin, error) {
	names := make([]string, 0, len(config))
	for name := range config {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, ok := r.Lookup(name); !ok {
			return nil, fmt.Errorf("unknown plugin %q in plugins configuration", name)
		}
	}
	enabled := make([]Plugin, 0, len(r.plugins))
	for _, plugin := range r.plugins {
		if config[plugin.Name()].Enabled {
			enabled = append(enabled, plugin)
		}
	}
	return enabled, nil
}

// Resolve returns the enabled plugins from built-in registry entries and
// external executable plugins declared with a path in config. Built-ins come
// first in registry order, followed by external plugins sorted by name.
func (r PluginRegistry) Resolve(host Host, config map[string]PluginSettings) ([]Plugin, error) {
	names := make([]string, 0, len(config))
	for name := range config {
		names = append(names, name)
	}
	sort.Strings(names)

	var home string
	var homeLoaded bool
	externals := make([]Plugin, 0)
	for _, name := range names {
		pluginConfig := config[name]
		if _, ok := r.Lookup(name); ok {
			if pluginConfig.Path != "" {
				return nil, fmt.Errorf("plugin %q is built in and cannot set path", name)
			}
			continue
		}
		if pluginConfig.Path == "" {
			return nil, fmt.Errorf("unknown plugin %q in plugins configuration", name)
		}
		if !pluginConfig.Enabled {
			continue
		}
		if !homeLoaded {
			var err error
			home, err = host.HomeDir()
			if err != nil {
				return nil, err
			}
			homeLoaded = true
		}
		pluginPath := expandHome(home, pluginConfig.Path)
		info, err := host.Stat(pluginPath)
		if err != nil {
			return nil, fmt.Errorf("plugin %q path %q: %w", name, pluginPath, err)
		}
		if info.IsDir() {
			return nil, fmt.Errorf("plugin %q path %q is a directory", name, pluginPath)
		}
		if info.Mode()&0o111 == 0 {
			return nil, fmt.Errorf("plugin %q path %q is not executable", name, pluginPath)
		}
		if !filepath.IsAbs(pluginPath) {
			pluginPath, err = filepath.Abs(pluginPath)
			if err != nil {
				return nil, fmt.Errorf("plugin %q path %q: %w", name, pluginPath, err)
			}
		}
		externals = append(externals, &externalPlugin{
			name: name,
			path: pluginPath,
			host: host,
		})
	}

	enabled := make([]Plugin, 0, len(r.plugins)+len(externals))
	for _, plugin := range r.plugins {
		if config[plugin.Name()].Enabled {
			enabled = append(enabled, plugin)
		}
	}
	enabled = append(enabled, externals...)
	return enabled, nil
}
