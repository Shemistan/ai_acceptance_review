//go:build !browser

package browser

import "context"

// OpenHostForTest requires the browser build tag and explicit runtime opt-in.
func OpenHostForTest(context.Context, Config) (*Session, error) {
	return nil, ErrUnsupported
}
