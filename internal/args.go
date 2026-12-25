package sandy

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

type Agent string

const (
	AgentOpencode Agent = "opencode"
	AgentClaude   Agent = "claude"
)

const Usage = `usage: sandy opencode [-v SOURCE:DEST[:OPTIONS]]... [DIR]
       sandy claude [-v SOURCE:DEST[:OPTIONS]]... [DIR]
       sandy [DIR]
       sandy clean
       sandy doctor
       sandy version
       sandy help`

var ErrHelp = errors.New("help requested")

// ErrClean requests the flag-less stale-claim/leftover-sandbox cleanup.
var ErrClean = errors.New("clean requested")

type Config struct {
	Agent  Agent
	Dir    string
	Mounts []string
	Doctor bool
}

// ParseArgs reads `sandy {opencode|claude} [-v SOURCE:DEST[:OPTIONS]]... [DIR]`.
// DIR defaults to ".". When no agent is given (no positionals, or a single
// non-agent positional taken as DIR), Config.Agent is left empty for
// ResolveArgs to fill from the last-used agent; ParseArgs itself stays pure.
func ParseArgs(args []string) (Config, error) {
	var cfg Config
	var positional []string

	if len(args) == 1 && (args[0] == "help" || args[0] == "-h" || args[0] == "--help") {
		return cfg, ErrHelp
	}
	if len(args) == 1 && args[0] == "clean" {
		return cfg, ErrClean
	}
	if len(args) == 1 && args[0] == "doctor" {
		cfg.Doctor = true
		return cfg, nil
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

	switch len(positional) {
	case 0:
		cfg.Dir = "."
	case 1:
		if agent, ok := parseAgent(positional[0]); ok {
			cfg.Agent = agent
			cfg.Dir = "."
		} else {
			cfg.Dir = positional[0]
		}
	case 2:
		agent, ok := parseAgent(positional[0])
		if !ok {
			return cfg, fmt.Errorf("unknown agent %q", positional[0])
		}
		cfg.Agent = agent
		cfg.Dir = positional[1]
	default:
		return cfg, errors.New("expected an agent and a directory")
	}
	return cfg, nil
}

func parseAgent(s string) (Agent, bool) {
	switch Agent(s) {
	case AgentOpencode, AgentClaude:
		return Agent(s), true
	default:
		return "", false
	}
}

// ResolveArgs is ParseArgs plus last-agent resolution: when the command line
// named no agent, it fills Config.Agent from the last-agent file in the cache
// dir. With no usable history it returns ErrHelp so callers print Usage.
func ResolveArgs(host Host, args []string) (Config, error) {
	cfg, err := ParseArgs(args)
	// Launch configs always carry a Dir; non-launch commands parse with an
	// empty Dir and must not trigger last-agent resolution (ErrHelp on a
	// machine with no history).
	if err != nil || cfg.Agent != "" || cfg.Dir == "" {
		return cfg, err
	}
	agent, err := readLastAgent(host)
	if err != nil {
		return cfg, err
	}
	if agent == "" {
		return cfg, ErrHelp
	}
	cfg.Agent = agent
	return cfg, nil
}

func lastAgentPath(host Host) (string, error) {
	cacheDir, err := CacheDir(host)
	if err != nil {
		return "", err
	}
	return filepath.Join(cacheDir, "last-agent"), nil
}

// readLastAgent returns the recorded agent, or "" when there is none (missing
// file or unrecognised contents).
func readLastAgent(host Host) (Agent, error) {
	path, err := lastAgentPath(host)
	if err != nil {
		return "", err
	}
	data, err := host.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	agent, _ := parseAgent(strings.TrimSpace(string(data)))
	return agent, nil
}

func recordLastAgent(host Host, agent Agent) error {
	if _, ok := parseAgent(string(agent)); !ok {
		return fmt.Errorf("unknown agent %q", agent)
	}
	path, err := lastAgentPath(host)
	if err != nil {
		return err
	}
	if err := host.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return host.WriteFile(path, []byte(string(agent)+"\n"), 0o644)
}
