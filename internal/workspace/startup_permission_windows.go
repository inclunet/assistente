//go:build windows

package workspace

import (
	"errors"
	"golang.org/x/sys/windows"
)

func isPlatformWriteProtected(err error) bool { return errors.Is(err, windows.ERROR_WRITE_PROTECT) }
