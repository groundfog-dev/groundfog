//go:build !linux

package gke

import (
	"errors"
	"os"
)

// writeOnce is Linux's alone: only a Linux node container loads AppArmor
// policy.
func writeOnce(*os.File, []byte) error { return errors.ErrUnsupported }
