//go:build !linux && !darwin && !windows

package vault

import "errors"

func renameNoReplace(src, dst string) error {
	return errors.New("safe non-replacing rename is unavailable on this platform")
}
