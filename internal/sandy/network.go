package sandy

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

type PolicyRule struct {
	Action      string
	Direction   string
	Destination string
	Protocol    string
	Protocols   []string
	Port        string
}

type NetworkConfig struct {
	Rules          []PolicyRule
	DefaultEgress  string
	DefaultIngress string
	DisableStrict  bool
}

type networkYAML struct {
	Network struct {
		Policy string   `yaml:"policy"`
		Strict *bool    `yaml:"strict"`
		Allow  []string `yaml:"allow"`
	} `yaml:"network"`
}

// ParseNetworkYAML translates the launch YAML shape into the SDK network config.
// A non-empty allow list is deny-by-default egress, matching the CLI loader.
func ParseNetworkYAML(data []byte) (*NetworkConfig, error) {
	var raw networkYAML
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	return networkFromParts(raw.Network.Policy, raw.Network.Strict, raw.Network.Allow)
}

func networkFromParts(policy string, strict *bool, allow []string) (*NetworkConfig, error) {
	cfg := &NetworkConfig{
		DefaultEgress:  "deny",
		DefaultIngress: "allow",
	}
	switch policy {
	case "", "public":
	case "none":
		cfg.DefaultEgress = "deny"
		cfg.DefaultIngress = "deny"
	case "open":
		cfg.DefaultEgress = "allow"
		cfg.DefaultIngress = "allow"
	default:
		return nil, fmt.Errorf("unknown network policy %q", policy)
	}
	if strict != nil {
		cfg.DisableStrict = !*strict
	}

	if len(allow) > 0 {
		for _, entry := range allow {
			rule, err := parseAllowRule(entry)
			if err != nil {
				return nil, err
			}
			cfg.Rules = append(cfg.Rules, rule)
		}
		return cfg, nil
	}

	switch policy {
	case "public":
		cfg.Rules = append(cfg.Rules,
			PolicyRule{Action: "allow", Direction: "egress", Destination: "host", Protocols: []string{"udp", "tcp"}, Port: "53"},
			PolicyRule{Action: "allow", Direction: "egress", Destination: "public"},
		)
	case "none":
		cfg.DefaultEgress = "deny"
		cfg.DefaultIngress = "deny"
	}
	return cfg, nil
}

func parseAllowRule(entry string) (PolicyRule, error) {
	if entry == "dns" {
		return PolicyRule{Action: "allow", Direction: "egress", Destination: "host", Protocols: []string{"udp", "tcp"}, Port: "53"}, nil
	}
	parts := strings.Split(entry, ":")
	switch len(parts) {
	case 1:
		if parts[0] == "" {
			return PolicyRule{}, fmt.Errorf("invalid network rule %q", entry)
		}
		return PolicyRule{Action: "allow", Direction: "egress", Destination: parts[0]}, nil
	case 3:
		if parts[0] == "" || (parts[1] != "tcp" && parts[1] != "udp") || parts[2] == "" {
			return PolicyRule{}, fmt.Errorf("invalid network rule %q", entry)
		}
		return PolicyRule{Action: "allow", Direction: "egress", Destination: parts[0], Protocols: []string{parts[1]}, Port: parts[2]}, nil
	default:
		return PolicyRule{}, fmt.Errorf("invalid network rule %q", entry)
	}
}
