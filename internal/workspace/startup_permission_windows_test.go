//go:build windows

package workspace

import (
	"golang.org/x/sys/windows"
	"os"
	"testing"
)

func TestWriteProtectedVolumeIsPermissionFailure(t *testing.T) {
	if !isWorkspacePermissionError(&os.PathError{Op: "create", Err: windows.ERROR_WRITE_PROTECT}) {
		t.Fatal("write-protected volume not recognized")
	}
}
