//go:build browser

package browser

import (
	"context"
	"fmt"
	"os"
)

// OpenHostForTest is exclusively for synthetic tests. It cannot supply OCI evidence.
func OpenHostForTest(ctx context.Context, cfg Config) (*Session, error) {
	if os.Getenv("TASKCHECK_ALLOW_HOST_BROWSER") != "1" {
		return nil, ErrUnsupported
	}
	bin, err := FindChrome(cfg.Chrome)
	if err != nil {
		return nil, err
	}
	cfg.Chrome = bin
	p, err := startPipe(ctx, bin)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrLaunch, err)
	}
	return newSession(ctx, p, cfg, "host_browser")
}
