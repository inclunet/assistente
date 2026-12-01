package workspace

import (
	"errors"
	"os"
	"syscall"
)

func isWorkspacePermissionError(err error) bool {
	return errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EROFS) || isPlatformWriteProtected(err)
}
