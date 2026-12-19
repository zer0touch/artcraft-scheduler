//go:build windows

package launcher

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

const (
	processQueryLimitedInformation = 0x1000
	stillActive                    = 259
	createNewProcessGroup          = 0x00000200
	detachedProcess                = 0x00000008
)

func isProcessAliveOS(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil || handle == 0 {
		return false
	}
	defer func() {
		_ = syscall.CloseHandle(handle)
	}()

	var exitCode uint32
	if err := syscall.GetExitCodeProcess(handle, &exitCode); err != nil {
		return false
	}
	return exitCode == stillActive
}

func setDetachedSysProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNewProcessGroup | detachedProcess,
	}
}

func terminateProcess(pid int, force bool) error {
	if pid <= 0 {
		return nil
	}
	args := make([]string, 0, 4)
	if force {
		args = append(args, "/F")
	}
	args = append(args, "/PID", strconv.Itoa(pid), "/T")

	err := exec.Command("taskkill", args...).Run()
	if err != nil && force {
		if proc, findErr := os.FindProcess(pid); findErr == nil {
			if killErr := proc.Kill(); killErr == nil {
				return nil
			}
		}
	}
	return err
}
