//go:build !windows

package cmd

import "errors"

func appComputerGlass(string, []appComputerGlassRect) error {
	return errors.New("native glass is available on Windows only")
}
