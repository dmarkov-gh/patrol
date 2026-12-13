package expert

import (
	"errors"
	"fmt"
	"time"
)

// Config is the experts section.
type Config struct {
	Timeout time.Duration `yaml:"timeout" doc:"how long one call may run; under the caller's 10m Bash limit"`
	Tokens  int           `yaml:"tokens"  doc:"a call that reads more tokens than this stops"`
}

// callerLimit is the Bash tool's limit on the `patrol ask` that waits for the call.
const callerLimit = 10 * time.Minute

var ErrConfig = errors.New("experts config")

// DefaultConfig is what the experts section decodes over.
//
//nolint:mnd // the section's defaults
func DefaultConfig() *Config { return &Config{Timeout: 8 * time.Minute, Tokens: 400_000} }

func (c *Config) Validate() error {
	if c.Timeout <= 0 || c.Timeout >= callerLimit || c.Tokens <= 0 {
		return fmt.Errorf("%w: timeout must be above 0 and under %s, tokens above 0", ErrConfig, callerLimit)
	}

	return nil
}
