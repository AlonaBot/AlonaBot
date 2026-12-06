package process

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// signalPermissionError 解释只涉及正在退出或已是僵尸的进程组成员的 EPERM。
// WaitTree 仍须确认进程组清空。
func (t *tree) signalPermissionError(signalErr error) error {
	members, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", t.pgid)
	if err != nil {
		return errors.Join(signalErr, fmt.Errorf("inspect process group %d: %w", t.pgid, err))
	}
	const (
		zombie  = 5          // Darwin sys/proc.h 的 SZOMB。
		exiting = 0x00002000 // Darwin sys/proc.h 的 P_WEXIT。
	)
	for _, member := range members {
		if member.Proc.P_stat != zombie && member.Proc.P_flag&exiting == 0 {
			return signalErr
		}
	}
	return nil
}
