//go:build windows

package desktopinstance

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func physicalIdentity(file *os.File) (string, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info); err != nil {
		return "", err
	}
	if info.FileIndexHigh == 0 && info.FileIndexLow == 0 {
		return "", fmt.Errorf("unsupported file identity")
	}
	return fmt.Sprintf("windows:%d:%d:%d", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}

// DatabaseFileIdentity identifica o arquivo independentemente do nome usado pelo SQLite.
func DatabaseFileIdentity(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	return physicalIdentity(f)
}
