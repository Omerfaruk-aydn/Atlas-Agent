//go:build !windows || !amd64

package nativedbg

import "errors"

func pythonAttachSupported() bool { return false }

func injectPythonAttach(pid int, tempDir, host string, port int) error {
	return errors.New("Python attach injection is implemented on Windows x64 only")
}
