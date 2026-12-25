package sandy

import (
	"errors"
	"fmt"
	"strings"
)

type Agent string

const (
	AgentOpencode Agent = "opencode"
	AgentClaude   Agent = "claude"
)

const Usage = `usage: sandy {opencode|claude} [-v SOURCE:DEST[:OPTIONS]]... DIR
       sandy version
       sandy help`

var (
	ErrHelp    = errors.New("help requested")
	ErrVersion = errors.New("version requested")
)

type Config struct {
	Agent  Agent
	Dir    string
	Mounts []string
}

// ParseArgs reads `sandy {opencode|claude} [-v SOURCE:DEST[:OPTIONS]]... DIR`.
func ParseArgs(args []string) (Config, error) {
	var cfg Config
	var positional []string

	if len(args) == 1 && (args[0] == "help" || args[0] == "-h" || args[0] == "--help") {
		return cfg, ErrHelp
	}
	if len(args) == 1 && (args[0] == "version" || args[0] == "--version") {
		return cfg, ErrVersion
	}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "help" || arg == "-h" || arg == "--help":
			return cfg, ErrHelp
		case arg == "-v" || arg == "--volume":
			i++
			if i >= len(args) {
				return cfg, fmt.Errorf("%s needs a value", arg)
			}
			cfg.Mounts = append(cfg.Mounts, args[i])
		case strings.HasPrefix(arg, "--volume="):
			cfg.Mounts = append(cfg.Mounts, strings.TrimPrefix(arg, "--volume="))
		case strings.HasPrefix(arg, "-") && arg != "-":
			return cfg, fmt.Errorf("unknown option %q", arg)
		default:
			positional = append(positional, arg)
		}
	}

	if len(positional) != 2 {
		return cfg, errors.New("expected an agent and a directory")
	}

	switch positional[0] {
	case string(AgentOpencode):
		cfg.Agent = AgentOpencode
	case string(AgentClaude):
		cfg.Agent = AgentClaude
	default:
		return cfg, fmt.Errorf("unknown agent %q", positional[0])
	}
	cfg.Dir = positional[1]
	return cfg, nil
}
