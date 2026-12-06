//go:build unix && !darwin

package process

// signalPermissionError 返回该平台收到的进程组信号权限错误。
func (t *tree) signalPermissionError(err error) error { return err }
