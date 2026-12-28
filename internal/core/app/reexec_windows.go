//go:build windows

package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/AlonaBot/AlonaBot/internal/shared/oslock"
	"golang.org/x/sys/windows"
)

const (
	windowsParentWaitMillis = 30_000
	windowsLockPollTimeout  = 10 * time.Second
	windowsLockPollInterval = 100 * time.Millisecond
)

// Reexec 通过 DuplicateHandle 与 CreateProcess 拉起同二进制的内部重启助手，不经由 cmd.exe 或 PowerShell。
func Reexec(spec RestartSpec) error {
	// 1. 将启动快照写入私有临时文件；助手读取后负责删除。
	if spec.Executable == "" {
		return errors.New("restart executable path is empty")
	}
	if _, err := os.Stat(spec.Executable); err != nil {
		return fmt.Errorf("inspect restart executable %s: %w", spec.Executable, err)
	}
	specFile, err := writeWindowsRestartSpec(spec)
	if err != nil {
		return err
	}

	// 2. 复制可继承的父进程等待句柄，父进程和助手各自关闭自己的引用。
	currentProcess := windows.CurrentProcess()
	var inheritedParent windows.Handle
	if err := windows.DuplicateHandle(
		currentProcess,
		currentProcess,
		currentProcess,
		&inheritedParent,
		windows.SYNCHRONIZE,
		true,
		0,
	); err != nil {
		_ = os.Remove(specFile)
		return fmt.Errorf("duplicate parent process handle: %w", err)
	}
	defer func() { _ = windows.CloseHandle(inheritedParent) }()

	// 3. 助手脱离当前进程运行，等待父进程与锁退出后启动下一代 Core。
	args := []string{
		spec.Executable,
		"__internal-restart",
		"--parent-handle", strconv.FormatUint(uint64(inheritedParent), 10),
		"--spec", specFile,
	}
	if err := createDetachedWindowsProcess(spec.Executable, args, spec.Environ, true); err != nil {
		_ = os.Remove(specFile)
		return fmt.Errorf("launch Windows restart helper: %w", err)
	}
	return nil
}

// RunWindowsRestartHelper 等待原父进程内核句柄退出并确认 core.lock 释放后，以原启动参数与环境拉起新 Core。
func RunWindowsRestartHelper(parentHandleValue uint64, specPath string) (err error) {
	// 1. 接收并移除一次性交接快照。
	if specPath == "" {
		return errors.New("restart spec path is required")
	}
	raw, readErr := os.ReadFile(specPath)
	removeErr := os.Remove(specPath)
	if readErr != nil {
		return errors.Join(fmt.Errorf("read restart spec: %w", readErr), removeErr)
	}
	var spec RestartSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return fmt.Errorf("parse restart spec: %w", err)
	}

	// 2. 用内核句柄等待原进程退出，避免仅凭 PID 判断时发生复用。
	if parentHandleValue != 0 {
		handle := windows.Handle(parentHandleValue)
		event, waitErr := windows.WaitForSingleObject(handle, windowsParentWaitMillis)
		closeErr := windows.CloseHandle(handle)
		if waitErr != nil {
			return errors.Join(fmt.Errorf("wait for parent process exit: %w", waitErr), closeErr)
		}
		if event != windows.WAIT_OBJECT_0 {
			return errors.Join(fmt.Errorf("timed out waiting for parent process exit (event=%d)", event), closeErr)
		}
		if closeErr != nil {
			return fmt.Errorf("close parent process handle: %w", closeErr)
		}
	}

	// 3. 原进程退出后复核实例锁，再使用捕获的参数和环境启动 Core。
	if spec.DataDir != "" {
		if err := waitWindowsCoreLockReleased(filepath.Join(spec.DataDir, "core.lock")); err != nil {
			return err
		}
	}

	args := spec.Args
	if len(args) == 0 {
		args = []string{spec.Executable}
	}
	return createDetachedWindowsProcess(spec.Executable, args, spec.Environ, false)
}

// writeWindowsRestartSpec 将重启交接参数写入临时文件，写入或关闭失败时移除文件。
func writeWindowsRestartSpec(spec RestartSpec) (string, error) {
	raw, err := json.Marshal(spec)
	if err != nil {
		return "", err
	}
	file, err := os.CreateTemp("", "alonabot-restart-*.json")
	if err != nil {
		return "", fmt.Errorf("create restart spec file: %w", err)
	}
	name := file.Name()
	if _, writeErr := file.Write(raw); writeErr != nil {
		return "", errors.Join(writeErr, file.Close(), os.Remove(name))
	}
	if closeErr := file.Close(); closeErr != nil {
		return "", errors.Join(closeErr, os.Remove(name))
	}
	return name, nil
}

// waitWindowsCoreLockReleased 等待前一进程交还 core.lock，探测出错或等待超时时返回错误。
func waitWindowsCoreLockReleased(lockPath string) error {
	deadline := time.Now().Add(windowsLockPollTimeout)
	for {
		lock, err := oslock.TryLock(lockPath)
		if err == nil {
			return lock.Unlock()
		}
		if !errors.Is(err, oslock.ErrLocked) {
			return fmt.Errorf("probe core.lock: %w", err)
		}
		if time.Now().After(deadline) {
			return errors.New("timed out waiting for core.lock to be released")
		}
		time.Sleep(windowsLockPollInterval)
	}
}

// createDetachedWindowsProcess 按交接参数启动脱离控制台的进程，并关闭返回的进程及线程句柄。
func createDetachedWindowsProcess(executable string, args, environ []string, inheritHandles bool) error {
	appName, err := windows.UTF16PtrFromString(executable)
	if err != nil {
		return err
	}
	cmdLineText := windows.ComposeCommandLine(args)
	cmdLine, err := windows.UTF16PtrFromString(cmdLineText)
	if err != nil {
		return err
	}
	envBlock, err := createWindowsEnvBlock(environ)
	if err != nil {
		return err
	}
	var envPtr *uint16
	if len(envBlock) > 0 {
		envPtr = &envBlock[0]
	}

	startupInfo := windows.StartupInfo{
		Cb: uint32(unsafe.Sizeof(windows.StartupInfo{})),
	}
	var processInfo windows.ProcessInformation
	flags := uint32(windows.DETACHED_PROCESS | windows.CREATE_NO_WINDOW | windows.CREATE_UNICODE_ENVIRONMENT)
	if err := windows.CreateProcess(
		appName,
		cmdLine,
		nil,
		nil,
		inheritHandles,
		flags,
		envPtr,
		nil,
		&startupInfo,
		&processInfo,
	); err != nil {
		return err
	}
	return errors.Join(windows.CloseHandle(processInfo.Thread), windows.CloseHandle(processInfo.Process))
}

// createWindowsEnvBlock 将环境变量按键名排序并编码成双 NUL 结尾的 UTF-16 块。
func createWindowsEnvBlock(environ []string) ([]uint16, error) {
	if len(environ) == 0 {
		return nil, nil
	}
	sorted := slices.Clone(environ)
	slices.SortFunc(sorted, func(a, b string) int {
		aKey, _, _ := strings.Cut(a, "=")
		bKey, _, _ := strings.Cut(b, "=")
		return strings.Compare(strings.ToUpper(aKey), strings.ToUpper(bKey))
	})
	var block []uint16
	for _, entry := range sorted {
		if strings.IndexByte(entry, 0) >= 0 {
			return nil, errors.New("environment entry contains NUL byte")
		}
		encoded, err := syscall.UTF16FromString(entry)
		if err != nil {
			return nil, err
		}
		block = append(block, encoded...)
	}
	block = append(block, 0)
	return block, nil
}
