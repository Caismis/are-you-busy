//go:build !windows

package api

import (
	"errors"
	"syscall"
)

func isConnectionRefusedError(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED)
}
