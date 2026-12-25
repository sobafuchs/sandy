package sandy

import (
	"errors"
	"testing"
)

func TestParseArgsVersion(t *testing.T) {
	for _, arg := range []string{"version", "--version"} {
		if _, err := ParseArgs([]string{arg}); !errors.Is(err, ErrVersion) {
			t.Fatalf("ParseArgs(%q) error = %v, want ErrVersion", arg, err)
		}
	}
}
