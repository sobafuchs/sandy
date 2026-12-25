package sandy

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"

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

type AgentsSettings struct {
	Enabled []Agent
}

type GitSettings struct {
	Config string
}

type ToolsSettings struct {
	Node       string
	Python     string
	Go         string
	Postgresql string
	Claude     string
	Opencode   string
}

type ResourcesSettings struct {
	CPUs      int
	MemoryMiB int
}

type Settings struct {
	Agents    AgentsSettings
	Base      BaseSettings
	Git       GitSettings
	Network   NetworkSettings
	Resources ResourcesSettings
	SSH       SSHSettings
	Tools     ToolsSettings
}

func (s Settings) AgentEnabled(agent Agent) bool {
	for _, enabled := range s.Agents.Enabled {
		if enabled == agent {
			return true
		}
	}
	return false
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

type tomlTools struct {
	Node       *string `toml:"node"`
	Python     *string `toml:"python"`
	Go         *string `toml:"go"`
	Postgresql *string `toml:"postgresql"`
	Claude     *string `toml:"claude"`
	Opencode   *string `toml:"opencode"`
}

type tomlConfig struct {
	Agents struct {
		Enabled *[]string `toml:"enabled"`
	} `toml:"agents"`
	Base struct {
		Image string `toml:"image"`
	} `toml:"base"`
	Git struct {
		Config *string `toml:"config"`
	} `toml:"git"`
	Network struct {
		Policy string    `toml:"policy"`
		Strict *bool     `toml:"strict"`
		Allow  *[]string `toml:"allow"`
	} `toml:"network"`
	Resources struct {
		CPUs   *int    `toml:"cpus"`
		Memory *string `toml:"memory"`
	} `toml:"resources"`
	SSH struct {
		Keys *[]string `toml:"keys"`
	} `toml:"ssh"`
	Tools *tomlTools `toml:"tools"`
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

// LoadProjectSettings loads user settings and adds extra network allow entries
// from <project>/.sandy/config.toml. Only the network allowlist is read from
// the project config.
func LoadProjectSettings(host Host, projectDir string) (Settings, error) {
	settings, err := LoadSettings(host)
	if err != nil {
		return Settings{}, err
	}
	allow, err := loadProjectNetworkAllow(host, projectDir)
	if err != nil {
		return Settings{}, err
	}
	settings.Network.Allow = mergeAllow(settings.Network.Allow, allow)
	return settings, nil
}

func loadProjectNetworkAllow(host Host, projectDir string) ([]string, error) {
	if projectDir == "" {
		return nil, nil
	}
	path := filepath.Join(projectDir, ".sandy", "config.toml")
	data, err := host.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var raw struct {
		Allow   *[]string `toml:"allow"`
		Network struct {
			Allow *[]string `toml:"allow"`
		} `toml:"network"`
	}
	if err := toml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	var allow []string
	if raw.Allow != nil {
		allow = append(allow, *raw.Allow...)
	}
	if raw.Network.Allow != nil {
		allow = append(allow, *raw.Network.Allow...)
	}
	return allow, nil
}

func mergeAllow(existing, extra []string) []string {
	merged := append([]string{}, existing...)
	seen := make(map[string]bool, len(merged)+len(extra))
	for _, entry := range merged {
		seen[entry] = true
	}
	for _, entry := range extra {
		if !seen[entry] {
			merged = append(merged, entry)
			seen[entry] = true
		}
	}
	return merged
}

func parseSettings(data []byte, defaults *Settings) (Settings, error) {
	settings := Settings{
		Agents: AgentsSettings{
			Enabled: []Agent{AgentClaude, AgentOpencode},
		},
		Base: BaseSettings{
			Image: defaultAgentBaseImage,
		},
		Network: NetworkSettings{
			Policy: "public",
			Strict: false,
		},
		Resources: ResourcesSettings{
			CPUs:      2,
			MemoryMiB: 4096,
		},
		Tools: ToolsSettings{
			Node:       "24",
			Python:     "3.15",
			Go:         "1.27",
			Postgresql: "17",
			Claude:     "2",
			Opencode:   "2",
		},
	}
	if defaults != nil {
		settings = *defaults
	}
	var raw tomlConfig
	if err := toml.Unmarshal(data, &raw); err != nil {
		return Settings{}, err
	}
	if raw.Agents.Enabled != nil {
		enabled := make([]Agent, 0, len(*raw.Agents.Enabled))
		seen := make(map[Agent]bool, len(*raw.Agents.Enabled))
		for _, name := range *raw.Agents.Enabled {
			agent := Agent(name)
			if agent != AgentClaude && agent != AgentOpencode {
				return Settings{}, fmt.Errorf("unknown agent %q in agents.enabled", name)
			}
			if !seen[agent] {
				enabled = append(enabled, agent)
				seen[agent] = true
			}
		}
		settings.Agents.Enabled = enabled
	}
	if raw.Resources.CPUs != nil {
		if *raw.Resources.CPUs <= 0 || *raw.Resources.CPUs > 255 {
			return Settings{}, fmt.Errorf("resources.cpus must be between 1 and 255")
		}
		settings.Resources.CPUs = *raw.Resources.CPUs
	}
	if raw.Resources.Memory != nil {
		mib, err := parseMemoryMiB(*raw.Resources.Memory)
		if err != nil {
			return Settings{}, err
		}
		settings.Resources.MemoryMiB = mib
	}
	if raw.Base.Image != "" {
		settings.Base.Image = raw.Base.Image
	}
	if raw.Git.Config != nil {
		settings.Git.Config = *raw.Git.Config
	}
	if raw.Tools != nil {
		values := []struct {
			name  string
			value *string
		}{
			{"node", raw.Tools.Node},
			{"python", raw.Tools.Python},
			{"go", raw.Tools.Go},
			{"postgresql", raw.Tools.Postgresql},
			{"claude", raw.Tools.Claude},
			{"opencode", raw.Tools.Opencode},
		}
		for _, tool := range values {
			if tool.value == nil || *tool.value == "" {
				return Settings{}, fmt.Errorf("tools.%s is required when [tools] is set", tool.name)
			}
		}
		settings.Tools = ToolsSettings{
			Node:       *raw.Tools.Node,
			Python:     *raw.Tools.Python,
			Go:         *raw.Tools.Go,
			Postgresql: *raw.Tools.Postgresql,
			Claude:     *raw.Tools.Claude,
			Opencode:   *raw.Tools.Opencode,
		}
	}
	if raw.Network.Policy != "" {
		settings.Network.Policy = raw.Network.Policy
	}
	if raw.Network.Strict != nil {
		settings.Network.Strict = *raw.Network.Strict
	}
	if raw.Network.Allow != nil {
		settings.Network.Allow = mergeAllow(settings.Network.Allow, *raw.Network.Allow)
	}
	if raw.SSH.Keys != nil {
		settings.SSH.Keys = append([]string{}, (*raw.SSH.Keys)...)
	}
	return settings, nil
}

func parseMemoryMiB(value string) (int, error) {
	raw := strings.TrimSpace(strings.ToUpper(value))
	if raw == "" {
		return 0, errors.New("resources.memory must not be empty")
	}
	multiplier := 1
	suffixes := []struct {
		suffix string
		mult   int
	}{
		{"GIB", 1024},
		{"GB", 1024},
		{"G", 1024},
		{"MIB", 1},
		{"MB", 1},
		{"M", 1},
	}
	for _, s := range suffixes {
		if strings.HasSuffix(raw, s.suffix) {
			raw = strings.TrimSuffix(raw, s.suffix)
			multiplier = s.mult
			break
		}
	}
	amount, err := strconv.Atoi(raw)
	if err != nil || amount <= 0 {
		return 0, fmt.Errorf("invalid resources.memory %q", value)
	}
	return amount * multiplier, nil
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
