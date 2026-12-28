package data

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

type dataDownload struct {
	file      *os.File
	name      string
	mediaType string
	cleanup   func() error // 导出临时资源在响应结束后删除。
}

// serve 发送文件下载响应，结束后关闭文件并执行已登记的清理。
func (download *dataDownload) serve(w http.ResponseWriter, r *http.Request) {
	defer func() {
		err := download.file.Close()
		if download.cleanup != nil {
			err = errors.Join(err, download.cleanup())
		}
		if err != nil {
			slog.Error("close plugin data download failed", "error", err)
		}
	}()
	info, err := download.file.Stat()
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	w.Header().Set("Content-Type", download.mediaType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": download.name}))
	w.Header().Set("Content-Length", fmt.Sprint(info.Size()))
	if r.Method == "HEAD" {
		return
	}
	if _, err := io.Copy(w, io.NewSectionReader(download.file, 0, info.Size())); err != nil {
		slog.Error("write plugin data download failed", "error", err)
	}
}

// dataFilePath 校验数据目录内的相对路径，按 allowRoot 决定是否接受空路径。
func dataFilePath(name string, allowRoot bool) error {
	if name == "" && allowRoot {
		return nil
	}
	if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:\x00") || filepath.IsAbs(name) {
		return problem.Invalid("invalid relative file path: " + name)
	}
	return nil
}

// dataFileStat 检查已固定父目录中的单个名称。
func dataFileStat(root *os.Root, name string) (fs.FileInfo, error) {
	info, err := root.Lstat(name)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, problem.Invalid("symbolic link is not allowed: " + name)
	}
	return info, err
}

// dataOpenDirectory 将检查结果与打开后的目录身份绑定，拒绝检查后替换的链接或目录。
func dataOpenDirectory(root *os.Root, name string, checked fs.FileInfo) (*os.Root, error) {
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

// DataDirectory 逐段固定目录，后续操作只相对最后一个句柄执行。
func DataDirectory(root *os.Root, name string) (*os.Root, error) {
	directory, err := root.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	if name == "" || name == "." {
		return directory, nil
	}
	for _, part := range strings.Split(name, "/") {
		info, err := dataFileStat(directory, part)
		if err != nil {
			return nil, errors.Join(err, directory.Close())
		}
		next, openErr := dataOpenDirectory(directory, part, info)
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

// dataOpenFile 打开已检查的普通文件，并核对打开前后的对象身份。
func dataOpenFile(root *os.Root, name string, checked fs.FileInfo) (*os.File, error) {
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

// dataFilesRoot 打开选定组件的数据目录句柄，调用方负责关闭。
func dataFilesRoot(selected *dataSelection) (*os.Root, error) {
	root, err := os.OpenRoot(filepath.Dir(filepath.Dir(selected.directory)))
	if err != nil {
		return nil, err
	}
	directory, err := DataDirectory(root, "plugin_data/"+selected.id)
	if err = errors.Join(err, root.Close()); err != nil {
		if directory != nil {
			err = errors.Join(err, directory.Close())
		}
		return nil, err
	}
	return directory, nil
}

// dataFiles 在受限目录句柄下读取目录与条目元数据。
func (s *Handler) dataFiles(r *http.Request, selected *dataSelection) (result any, err error) {
	// 1. 核对请求路径，在受管根目录内打开目标目录并读取条目。
	name := r.URL.Query().Get("path")
	if err := dataFilePath(name, true); err != nil {
		return nil, err
	}
	root, err := dataFilesRoot(selected)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	directory, err := DataDirectory(root, name)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, directory.Close()) }()

	entries, err := fs.ReadDir(directory.FS(), ".")
	if err != nil {
		return nil, err
	}

	// 2. 读取每个条目的元数据，目录优先并按名称排序后返回。
	type entry struct {
		Name       string    `json:"name"`
		Dir        bool      `json:"dir"`
		Size       int64     `json:"size"`
		ModifiedAt time.Time `json:"modified_at"`
	}
	listed := make([]entry, 0, len(entries))
	for _, item := range entries {
		info, err := item.Info()
		if err != nil {
			return nil, err
		}
		listed = append(listed, entry{Name: item.Name(), Dir: info.IsDir(), Size: info.Size(), ModifiedAt: info.ModTime().UTC()})
	}

	slices.SortFunc(listed, func(a, b entry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return struct {
		Entries []entry `json:"entries"`
	}{listed}, nil
}

// dataContent 按请求方法下载或上传组件数据文件，写入时保留覆盖规则。
func (s *Handler) dataContent(r *http.Request, selected *dataSelection) (result any, err error) {
	name := r.URL.Query().Get("path")
	if err := dataFilePath(name, false); err != nil {
		return nil, err
	}
	root, err := dataFilesRoot(selected)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()

	if r.Method == "GET" || r.Method == "HEAD" {
		directory, openErr := DataDirectory(root, path.Dir(name))
		if openErr != nil {
			return nil, openErr
		}
		defer func() { err = errors.Join(err, directory.Close()) }()
		info, statErr := dataFileStat(directory, path.Base(name))
		if statErr != nil {
			return nil, statErr
		}
		file, openErr := dataOpenFile(directory, path.Base(name), info)
		if openErr != nil {
			return nil, openErr
		}
		return &dataDownload{file: file, name: path.Base(name), mediaType: "application/octet-stream"}, nil
	}

	if err := dataUpload(root, name, r.Body, r.URL.Query().Get("overwrite") == "1"); err != nil {
		return nil, err
	}
	selected.audit = []any{"plugin_id", selected.id, "path", name}
	return struct{}{}, nil
}

// dataUpload 在目标父目录写入完整临时文件，再按覆盖选项发布。
func dataUpload(root *os.Root, name string, body io.Reader, overwrite bool) (err error) {
	// 1. 核对父目录与目标，之后的临时文件和发布共用父目录句柄。
	parent := path.Dir(name)
	directory, err := DataDirectory(root, parent)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, directory.Close()) }()
	target := path.Base(name)
	info, err := dataFileStat(directory, target)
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

// dataFileAction 在选定组件数据目录中创建目录、重命名或删除，成功后记录审计字段。
func (s *Handler) dataFileAction(r *http.Request, selected *dataSelection) (result any, err error) {
	// 1. 解码操作参数，校验操作涉及的所有路径；重命名须先校验源与目标两端。
	action := path.Base(r.URL.Path)
	var request struct {
		Path      string `json:"path"`
		From      string `json:"from"`
		To        string `json:"to"`
		Recursive bool   `json:"recursive"`
	}
	if err := response.Decode(r, &request); err != nil {
		return nil, err
	}
	names := []string{request.Path}
	if action == "rename" {
		names = []string{request.From, request.To}
	}
	for _, name := range names {
		if err := dataFilePath(name, false); err != nil {
			return nil, err
		}
	}

	// 2. 在受管根目录内执行操作，持有已打开的目录直至操作返回。
	root, err := dataFilesRoot(selected)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	switch action {
	case "mkdir":
		directory, openErr := DataDirectory(root, path.Dir(request.Path))
		if openErr != nil {
			return nil, openErr
		}
		defer func() { err = errors.Join(err, directory.Close()) }()
		name := path.Base(request.Path)
		if _, err := dataFileStat(directory, name); err == nil {
			return nil, os.ErrExist
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if err := directory.Mkdir(name, 0o700); err != nil {
			return nil, err
		}

	case "rename":
		from, openErr := DataDirectory(root, path.Dir(request.From))
		if openErr != nil {
			return nil, openErr
		}
		defer func() { err = errors.Join(err, from.Close()) }()
		if _, err := dataFileStat(from, path.Base(request.From)); err != nil {
			return nil, err
		}

		to, openErr := DataDirectory(root, path.Dir(request.To))
		if openErr != nil {
			return nil, openErr
		}
		defer func() { err = errors.Join(err, to.Close()) }()
		if _, err := dataFileStat(to, path.Base(request.To)); err == nil {
			return nil, os.ErrExist
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}

		if selected.beforeDataRename != nil {
			selected.beforeDataRename()
		}
		if err := dataRename(from, path.Base(request.From), to, path.Base(request.To)); err != nil {
			return nil, err
		}

	case "delete":
		directory, openErr := DataDirectory(root, path.Dir(request.Path))
		if openErr != nil {
			return nil, openErr
		}
		defer func() { err = errors.Join(err, directory.Close()) }()
		name := path.Base(request.Path)
		if request.Recursive {
			if err := dataWalk(directory, name, func(*os.Root, string, fs.FileInfo) error { return nil }); err != nil {
				return nil, err
			}
		}

		if err := dataRemove(directory, name, request.Recursive); err != nil {
			return nil, err
		}
	}

	// 3. 操作成功后记录组件、操作和路径，供调用方写审计日志。
	selected.audit = []any{"plugin_id", selected.id, "operation", action}
	for i, name := range names {
		label := "path"
		if action == "rename" {
			label = []string{"from", "to"}[i]
		}
		selected.audit = append(selected.audit, label, name)
	}
	return struct{}{}, nil
}

// dataRename 使用目录句柄执行独占重命名，保留原生错误和关闭错误。
func dataRename(from *os.Root, fromName string, to *os.Root, toName string) (err error) {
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
	if err := dataRenameAt(source, fromName, target, toName); err != nil {
		return &os.LinkError{Op: "rename-noreplace", Old: fromName, New: toName, Err: err}
	}
	return nil
}

// dataWalk 的回调对文件收到父目录句柄，对目录收到已核对身份的自身句柄。
func dataWalk(root *os.Root, name string, visit func(*os.Root, string, fs.FileInfo) error) (err error) {
	info, err := dataFileStat(root, name)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return visit(root, name, info)
	}
	directory, err := dataOpenDirectory(root, name, info)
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
		if err := dataWalk(directory, entry.Name(), func(parent *os.Root, child string, info fs.FileInfo) error {
			return visit(parent, path.Join(name, child), info)
		}); err != nil {
			return err
		}
	}
	return nil
}

// dataArchive 将 SQLite 快照和组件文件写入 ZIP，并保留归档关闭错误。
func dataArchive(ctx context.Context, root *os.Root, snapshot string, destination io.Writer) (err error) {
	// 1. 有 SQLite 快照时写入 ZIP 顶层并关闭源文件，成功后再遍历普通数据目录。
	archive := zip.NewWriter(destination)
	defer func() { err = errors.Join(err, archive.Close()) }()
	if snapshot != "" {
		database, err := os.Open(snapshot)
		if err != nil {
			return err
		}
		entry, err := archive.Create("db.sqlite")
		if err != nil {
			return errors.Join(err, database.Close())
		}
		_, copyErr := io.Copy(entry, database)
		if err := errors.Join(copyErr, database.Close()); err != nil {
			return err
		}
	}

	// 2. 在 plugin_data 下归档目录和普通文件，遍历时尊重请求取消并保留关闭错误。
	return dataWalk(root, ".", func(directory *os.Root, name string, info fs.FileInfo) error {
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

		file, err := dataOpenFile(directory, path.Base(name), info)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(entry, file)
		return errors.Join(copyErr, file.Close())
	})
}

// dataClearFiles 先核对目录树可遍历，再逐项清理组件数据文件。
func dataClearFiles(root *os.Root) error {
	if err := dataWalk(root, ".", func(*os.Root, string, fs.FileInfo) error { return nil }); err != nil {
		return err
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := dataRemove(root, entry.Name(), true); err != nil {
			return err
		}
	}
	return nil
}

// dataRemove 相对于已打开的目录删除目标，递归选项仅对目录生效。
func dataRemove(root *os.Root, name string, recursive bool) (err error) {
	info, err := dataFileStat(root, name)
	if err != nil {
		return err
	}
	if !info.IsDir() || !recursive {
		return root.Remove(name)
	}
	directory, err := dataOpenDirectory(root, name, info)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, directory.Close()) }()
	entries, err := fs.ReadDir(directory.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := dataRemove(directory, entry.Name(), true); err != nil {
			return err
		}
	}
	return root.Remove(name)
}
