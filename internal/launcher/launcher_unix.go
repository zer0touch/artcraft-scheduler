//go:build unix

package launcher

import (
	"errors"
	"os/exec"
	"syscall"
)

func isProcessAliveOS(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func setDetachedSysProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func terminateProcess(pid int, force bool) error {
	if pid <= 0 {
		return nil
	}
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}

	var groupErr error
	if pgid, err := syscall.Getpgid(pid); err == nil && pgid == pid {
		groupErr = syscall.Kill(-pid, sig)
	}
	procErr := syscall.Kill(pid, sig)
	if procErr != nil && !errors.Is(procErr, syscall.ESRCH) {
		return procErr
	}
	if groupErr != nil && !errors.Is(groupErr, syscall.ESRCH) && procErr != nil {
		return groupErr
	}
	return nil
}
