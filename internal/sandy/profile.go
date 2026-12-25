package sandy

import "fmt"

const (
	ProfileWork     = "work"
	ProfilePersonal = "personal"
)

// ResolveProfile reads the sandbox profile from the environment.
// SANDBOX_PROFILE wins over HOMEBREW_BREW_PROFILE, and personal is the default.
func ResolveProfile(getenv func(string) string) (string, error) {
	profile := getenv("SANDBOX_PROFILE")
	if profile == "" {
		profile = getenv("HOMEBREW_BREW_PROFILE")
	}
	if profile == "" {
		profile = ProfilePersonal
	}
	if profile != ProfileWork && profile != ProfilePersonal {
		return "", fmt.Errorf("SANDBOX_PROFILE must be work or personal")
	}
	return profile, nil
}
