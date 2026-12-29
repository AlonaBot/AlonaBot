package plugindata

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// FileEntry 描述组件数据目录中的单个文件或子目录。
type FileEntry struct {
	Name       string    `json:"name"`
	Dir        bool      `json:"dir"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
}

// FileList 返回目录下的全部条目。
type FileList struct {
	Entries []FileEntry `json:"entries"`
}

// validateFilePath 校验数据目录内的相对路径，按 allowRoot 决定是否接受空路径。
func validateFilePath(name string, allowRoot bool) error {
	if name == "" && allowRoot {
		return nil
	}
	if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:\x00") || filepath.IsAbs(name) {
		return problem.Invalid("invalid relative file path: " + name)
	}
	return nil
}

// statEntry 检查已固定父目录中的单个名称，拒绝符号链接。
func statEntry(root *os.Root, name string) (fs.FileInfo, error) {
	info, err := root.Lstat(name)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, problem.Invalid("symbolic link is not allowed: " + name)
	}
	return info, err
}

// openDirectory 将检查结果与打开后的目录身份绑定，拒绝检查后替换的链接或目录。
func openDirectory(root *os.Root, name string, checked fs.FileInfo) (*os.Root, error) {
	directory, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := directory.Stat(".")
	if err == nil && !os.SameFile(checked, opened) {
		err = problem.Invalid("directory changed while opening: " + name)
	}
	if err != nil {
		return nil, errors.Join(err, directory.Close())
	}
	return directory, nil
}

// Directory 逐段固定目录，后续操作只相对最后一个句柄执行；调用方负责关闭返回的目录句柄。
func Directory(root *os.Root, name string) (*os.Root, error) {
	directory, err := root.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	if name == "" || name == "." {
		return directory, nil
	}
	for _, part := range strings.Split(name, "/") {
		info, err := statEntry(directory, part)
		if err != nil {
			return nil, errors.Join(err, directory.Close())
		}
		next, openErr := openDirectory(directory, part, info)
		err = errors.Join(openErr, directory.Close())
		if err != nil {
			if next != nil {
				err = errors.Join(err, next.Close())
			}
			return nil, err
		}
		directory = next
	}
	return directory, nil
}

// openRegularFile 打开已检查的普通文件，并核对打开前后的对象身份。
func openRegularFile(root *os.Root, name string, checked fs.FileInfo) (*os.File, error) {
	if !checked.Mode().IsRegular() {
		return nil, problem.Invalid("file is not a regular file: " + name)
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err == nil && !os.SameFile(checked, opened) {
		err = problem.Invalid("file changed while opening: " + name)
	}
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

// filesRoot 打开选定组件的数据目录句柄，调用方负责关闭。
func filesRoot(selected *selection) (*os.Root, error) {
	root, err := os.OpenRoot(filepath.Dir(filepath.Dir(selected.directory)))
	if err != nil {
		return nil, err
	}
	directory, err := Directory(root, "plugin_data/"+selected.id)
	if err = errors.Join(err, root.Close()); err != nil {
		if directory != nil {
			err = errors.Join(err, directory.Close())
		}
		return nil, err
	}
	return directory, nil
}

// ListFiles 在受限目录句柄下读取目录与条目元数据，目录优先并按名称升序排列。
func (s *Service) ListFiles(ctx context.Context, target Target, relPath string) (FileList, error) {
	var out FileList
	err := s.withSelection(ctx, target, "list_files", func(selected *selection) (err error) {
		// 1. 核对请求路径，在受管根目录内打开目标目录并读取条目。
		if err := validateFilePath(relPath, true); err != nil {
			return err
		}
		root, err := filesRoot(selected)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, root.Close()) }()
		directory, err := Directory(root, relPath)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, directory.Close()) }()

		entries, err := fs.ReadDir(directory.FS(), ".")
		if err != nil {
			return err
		}

		// 2. 读取每个条目的元数据，目录优先并按名称排序后返回。
		listed := make([]FileEntry, 0, len(entries))
		for _, item := range entries {
			info, err := item.Info()
			if err != nil {
				return err
			}
			listed = append(listed, FileEntry{
				Name:       item.Name(),
				Dir:        info.IsDir(),
				Size:       info.Size(),
				ModifiedAt: info.ModTime().UTC(),
			})
		}

		slices.SortFunc(listed, func(a, b FileEntry) int {
			if a.Dir != b.Dir {
				if a.Dir {
					return -1
				}
				return 1
			}
			return strings.Compare(a.Name, b.Name)
		})
		out = FileList{Entries: listed}
		return nil
	})
	return out, err
}

// OpenFile 打开组件数据目录中的普通文件用于下载；成功返回后组件锁持续保持到 Download.Close。
func (s *Service) OpenFile(ctx context.Context, target Target, relPath string) (download *Download, err error) {
	unlock := s.lock(target.PluginID)
	defer func() {
		if err != nil {
			if download != nil {
				err = errors.Join(err, download.File.Close())
				download = nil
			}
			err = dataFailure(err)
			unlock()
		}
	}()

	selected, err := s.selectData(ctx, target)
	if err != nil {
		return nil, err
	}
	if err := validateFilePath(relPath, false); err != nil {
		return nil, err
	}
	root, err := filesRoot(selected)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	directory, err := Directory(root, path.Dir(relPath))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, directory.Close()) }()
	info, err := statEntry(directory, path.Base(relPath))
	if err != nil {
		return nil, err
	}
	file, err := openRegularFile(directory, path.Base(relPath), info)
	if err != nil {
		return nil, err
	}
	return &Download{
		File:      file,
		Name:      path.Base(relPath),
		MediaType: "application/octet-stream",
		release:   unlock,
	}, nil
}

// UploadFile 将正文写入临时文件后按覆盖选项发布到组件数据目录，并记录审计字段。
func (s *Service) UploadFile(ctx context.Context, target Target, relPath string, body io.Reader, overwrite bool) error {
	return s.withSelection(ctx, target, "upload_file", func(selected *selection) (err error) {
		if err := validateFilePath(relPath, false); err != nil {
			return err
		}
		root, err := filesRoot(selected)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, root.Close()) }()
		if err := uploadFile(root, relPath, body, overwrite); err != nil {
			return err
		}
		selected.audit = []any{"plugin_id", selected.id, "path", relPath}
		return nil
	})
}

// uploadFile 在目标父目录写入完整临时文件，再按覆盖选项发布。
func uploadFile(root *os.Root, name string, body io.Reader, overwrite bool) (err error) {
	// 1. 核对父目录与目标，之后的临时文件和发布共用父目录句柄。
	parent := path.Dir(name)
	directory, err := Directory(root, parent)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, directory.Close()) }()
	target := path.Base(name)
	info, err := statEntry(directory, target)
	if err == nil {
		if !overwrite {
			return os.ErrExist
		}
		if !info.Mode().IsRegular() {
			return problem.Invalid("upload target is not a regular file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	// 2. 正文完整写入并关闭后发布，失败只清理本次临时文件。
	temporary := ".upload-" + rand.Text()
	file, err := directory.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cleanup := directory.Remove(temporary); !errors.Is(cleanup, os.ErrNotExist) {
			err = errors.Join(err, cleanup)
		}
	}()
	_, copyErr := io.Copy(file, body)
	if err := errors.Join(copyErr, file.Close()); err != nil {
		return err
	}
	if overwrite {
		return directory.Rename(temporary, target)
	}
	// 硬链接发布具有独占语义，避免检查后新出现的文件被 rename 覆盖。
	return directory.Link(temporary, target)
}

// MakeDir 在组件数据目录中创建新目录，目标已存在时返回冲突错误。
func (s *Service) MakeDir(ctx context.Context, target Target, relPath string) error {
	return s.withSelection(ctx, target, "mkdir", func(selected *selection) (err error) {
		if err := validateFilePath(relPath, false); err != nil {
			return err
		}
		root, err := filesRoot(selected)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, root.Close()) }()
		directory, err := Directory(root, path.Dir(relPath))
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, directory.Close()) }()
		name := path.Base(relPath)
		if _, err := statEntry(directory, name); err == nil {
			return os.ErrExist
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := directory.Mkdir(name, 0o700); err != nil {
			return err
		}
		selected.audit = []any{"plugin_id", selected.id, "operation", "mkdir", "path", relPath}
		return nil
	})
}

// RenameFile 在组件数据目录中以独占方式重命名文件或目录，目标已存在时拒绝覆盖。
func (s *Service) RenameFile(ctx context.Context, target Target, fromPath, toPath string) error {
	return s.withSelection(ctx, target, "rename", func(selected *selection) (err error) {
		for _, name := range []string{fromPath, toPath} {
			if err := validateFilePath(name, false); err != nil {
				return err
			}
		}
		root, err := filesRoot(selected)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, root.Close()) }()
		from, err := Directory(root, path.Dir(fromPath))
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, from.Close()) }()
		if _, err := statEntry(from, path.Base(fromPath)); err != nil {
			return err
		}

		to, err := Directory(root, path.Dir(toPath))
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, to.Close()) }()
		if _, err := statEntry(to, path.Base(toPath)); err == nil {
			return os.ErrExist
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}

		if selected.beforeRename != nil {
			selected.beforeRename()
		}
		if err := renameExclusive(from, path.Base(fromPath), to, path.Base(toPath)); err != nil {
			return err
		}
		selected.audit = []any{"plugin_id", selected.id, "operation", "rename", "from", fromPath, "to", toPath}
		return nil
	})
}

// DeleteFile 删除组件数据目录中的文件或目录，recursive 为 true 时递归清理子项。
func (s *Service) DeleteFile(ctx context.Context, target Target, relPath string, recursive bool) error {
	return s.withSelection(ctx, target, "delete", func(selected *selection) (err error) {
		if err := validateFilePath(relPath, false); err != nil {
			return err
		}
		root, err := filesRoot(selected)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, root.Close()) }()
		directory, err := Directory(root, path.Dir(relPath))
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, directory.Close()) }()
		name := path.Base(relPath)
		if recursive {
			if err := walkFiles(directory, name, func(*os.Root, string, fs.FileInfo) error { return nil }); err != nil {
				return err
			}
		}
		if err := removeEntry(directory, name, recursive); err != nil {
			return err
		}
		selected.audit = []any{"plugin_id", selected.id, "operation", "delete", "path", relPath}
		return nil
	})
}

// renameExclusive 使用目录句柄执行独占重命名，保留原生错误和关闭错误。
func renameExclusive(from *os.Root, fromName string, to *os.Root, toName string) (err error) {
	source, err := from.Open(".")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, source.Close()) }()
	target, err := to.Open(".")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, target.Close()) }()
	if err := renameAt(source, fromName, target, toName); err != nil {
		return &os.LinkError{Op: "rename-noreplace", Old: fromName, New: toName, Err: err}
	}
	return nil
}

// walkFiles 的回调对文件收到父目录句柄，对目录收到已核对身份的自身句柄。
func walkFiles(root *os.Root, name string, visit func(*os.Root, string, fs.FileInfo) error) (err error) {
	info, err := statEntry(root, name)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return visit(root, name, info)
	}
	directory, err := openDirectory(root, name, info)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, directory.Close()) }()
	if err := visit(directory, name, info); err != nil {
		return err
	}
	entries, err := fs.ReadDir(directory.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := walkFiles(directory, entry.Name(), func(parent *os.Root, child string, info fs.FileInfo) error {
			return visit(parent, path.Join(name, child), info)
		}); err != nil {
			return err
		}
	}
	return nil
}

// archiveData 将 SQLite 快照和组件文件写入 ZIP，并保留归档关闭错误。
func archiveData(ctx context.Context, root *os.Root, snapshot string, destination io.Writer) (err error) {
	// 1. 有 SQLite 快照时写入 ZIP 顶层并关闭源文件，成功后再遍历普通数据目录。
	archive := zip.NewWriter(destination)
	defer func() { err = errors.Join(err, archive.Close()) }()
	if snapshot != "" {
		dbFile, err := os.Open(snapshot)
		if err != nil {
			return err
		}
		entry, err := archive.Create("db.sqlite")
		if err != nil {
			return errors.Join(err, dbFile.Close())
		}
		_, copyErr := io.Copy(entry, dbFile)
		if err := errors.Join(copyErr, dbFile.Close()); err != nil {
			return err
		}
	}

	// 2. 在 plugin_data 下归档目录和普通文件，遍历时尊重请求取消并保留关闭错误。
	return walkFiles(root, ".", func(directory *os.Root, name string, info fs.FileInfo) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return problem.Invalid("file is not a regular file: " + name)
		}

		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		header.Name = path.Join("plugin_data", name)
		if info.IsDir() {
			header.Name += "/"
		} else {
			header.Method = zip.Deflate
		}
		entry, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}

		file, err := openRegularFile(directory, path.Base(name), info)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(entry, file)
		return errors.Join(copyErr, file.Close())
	})
}

// clearFiles 先核对目录树可遍历，再逐项清理组件数据文件。
func clearFiles(root *os.Root) error {
	if err := walkFiles(root, ".", func(*os.Root, string, fs.FileInfo) error { return nil }); err != nil {
		return err
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := removeEntry(root, entry.Name(), true); err != nil {
			return err
		}
	}
	return nil
}

// removeEntry 相对于已打开的目录删除目标，递归选项仅对目录生效。
func removeEntry(root *os.Root, name string, recursive bool) (err error) {
	info, err := statEntry(root, name)
	if err != nil {
		return err
	}
	if !info.IsDir() || !recursive {
		return root.Remove(name)
	}
	directory, err := openDirectory(root, name, info)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, directory.Close()) }()
	entries, err := fs.ReadDir(directory.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := removeEntry(directory, entry.Name(), true); err != nil {
			return err
		}
	}
	return root.Remove(name)
}
