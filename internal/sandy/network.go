package sandy

import (
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/BurntSushi/toml"
	"gopkg.in/yaml.v3"
)

type NetworkSettings struct {
	Policy string
	Strict bool
	Allow  []string
}

type BaseSettings struct {
	Image string
}

type SSHSettings struct {
	Keys []string
}

type Settings struct {
	Base    BaseSettings
	Network NetworkSettings
	SSH     SSHSettings
}

type NetworkConfig struct {
	Rules          []PolicyRule
	DefaultEgress  string
	DefaultIngress string
	DisableStrict  bool
}

type PolicyRule struct {
	Action      string
	Direction   string
	Destination string
	Protocol    string
	Protocols   []string
	Port        string
}

type tomlConfig struct {
	Base struct {
		Image string `toml:"image"`
	} `toml:"base"`
	Network struct {
		Policy string    `toml:"policy"`
		Strict *bool     `toml:"strict"`
		Allow  *[]string `toml:"allow"`
	} `toml:"network"`
	SSH struct {
		Keys *[]string `toml:"keys"`
	} `toml:"ssh"`
}

// DefaultSettings returns the built-in configuration.
func DefaultSettings() (Settings, error) {
	data, err := assetsFS.ReadFile("assets/config.toml")
	if err != nil {
		return Settings{}, err
	}
	return parseSettings(data, nil)
}

// LoadSettings reads $XDG_CONFIG_HOME/sandy/config.toml (or
// ~/.config/sandy/config.toml), falling back to the built-in defaults when the
// file does not exist. Omitted fields inherit the built-in defaults.
func LoadSettings(host Host) (Settings, error) {
	defaults, err := DefaultSettings()
	if err != nil {
		return Settings{}, err
	}
	path, err := ConfigFilePath(host)
	if err != nil {
		return Settings{}, err
	}
	data, err := host.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return defaults, nil
		}
		return Settings{}, err
	}
	return parseSettings(data, &defaults)
}

func ConfigFilePath(host Host) (string, error) {
	if xdg := host.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "sandy", "config.toml"), nil
	}
	home, err := host.HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "sandy", "config.toml"), nil
}

func parseSettings(data []byte, defaults *Settings) (Settings, error) {
	settings := Settings{
		Base: BaseSettings{
			Image: defaultAgentBaseImage,
		},
		Network: NetworkSettings{
			Policy: "public",
			Strict: false,
		},
	}
	if defaults != nil {
		settings = *defaults
	}
	var raw tomlConfig
	if err := toml.Unmarshal(data, &raw); err != nil {
		return Settings{}, err
	}
	if raw.Base.Image != "" {
		settings.Base.Image = raw.Base.Image
	}
	if raw.Network.Policy != "" {
		settings.Network.Policy = raw.Network.Policy
	}
	if raw.Network.Strict != nil {
		settings.Network.Strict = *raw.Network.Strict
	}
	if raw.Network.Allow != nil {
		merged := append([]string{}, settings.Network.Allow...)
		seen := make(map[string]bool, len(merged))
		for _, entry := range merged {
			seen[entry] = true
		}
		for _, entry := range *raw.Network.Allow {
			if !seen[entry] {
				merged = append(merged, entry)
				seen[entry] = true
			}
		}
		settings.Network.Allow = merged
	}
	if raw.SSH.Keys != nil {
		settings.SSH.Keys = append([]string{}, (*raw.SSH.Keys)...)
	}
	return settings, nil
}

// NetworkYAML renders the sandbox config accepted by `msb --file`.
func (s Settings) NetworkYAML() ([]byte, error) {
	type networkEntry struct {
		Policy string   `yaml:"policy"`
		Strict bool     `yaml:"strict"`
		Allow  []string `yaml:"allow"`
	}
	type document struct {
		Network networkEntry `yaml:"network"`
	}
	return yaml.Marshal(document{
		Network: networkEntry{
			Policy: s.Network.Policy,
			Strict: s.Network.Strict,
			Allow:  s.Network.Allow,
		},
	})
}
