//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// revealFile selects the file in Explorer. The command line is built by hand
// because Explorer needs the quotes after "/select,", not around the whole argument.
func revealFile(path string) error {
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
