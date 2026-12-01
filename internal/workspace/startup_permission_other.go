//go:build !windows

package workspace

func isPlatformWriteProtected(error) bool { return false }
