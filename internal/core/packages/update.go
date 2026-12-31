package packages

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// PublishUpdate 发布更新包并报告本次是否新建目录。保留代次可能仍在引用相同包，复用前须核对完整内容。
func (c *Staged) PublishUpdate(root string) (directory string, created bool, err error) {
	directory = filepath.Join(root, c.Manifest.ID, DirectoryName(c.Manifest.Version, c.Digest))
	info, err := os.Lstat(directory)
	if errors.Is(err, os.ErrNotExist) {
		directory, err = c.MoveTo(root)
		return directory, err == nil, err
	}
	if err != nil {
		return "", false, err
	}
	if !info.IsDir() {
		return "", false, fmt.Errorf("invalid package directory %q", directory)
	}
	if err := verifyDirectory(c.Dir, directory); err != nil {
		return "", false, err
	}
	return directory, false, nil
}

// verifyDirectory 按名称顺序核对两棵目录树，拒绝链接、额外文件和权限变化。
func verifyDirectory(source, target string) error {
	entries, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	existing, err := os.ReadDir(target)
	if err != nil {
		return err
	}
	if len(entries) != len(existing) {
		return fmt.Errorf("package directory differs from archive: %s", target)
	}
	for i, entry := range entries {
		from, to := filepath.Join(source, entry.Name()), filepath.Join(target, entry.Name())
		a, err := entry.Info()
		if err != nil {
			return err
		}
		b, err := existing[i].Info()
		if err != nil {
			return err
		}
		if a.Name() != b.Name() || a.Mode() != b.Mode() {
			return fmt.Errorf("package entry differs from archive: %s", to)
		}
		if a.IsDir() {
			if err := verifyDirectory(from, to); err != nil {
				return err
			}
			continue
		}
		if a.Size() != b.Size() {
			return fmt.Errorf("package size differs from archive: %s", to)
		}
		if err := verifyFile(from, to); err != nil {
			return err
		}
	}
	return nil
}

// verifyFile 分块核对已确认大小相同的普通文件，避免同时载入两个完整的可执行文件。
func verifyFile(source, target string) (err error) {
	left, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, left.Close()) }()
	right, err := os.Open(target)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, right.Close()) }()
	const comparisonBlockSize = 32 * 1024
	var a, b [comparisonBlockSize]byte
	for {
		n, err := left.Read(a[:])
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := io.ReadFull(right, b[:n]); err != nil {
			return err
		}
		if !bytes.Equal(a[:n], b[:n]) {
			return fmt.Errorf("package file differs from archive: %s", target)
		}
	}
}
