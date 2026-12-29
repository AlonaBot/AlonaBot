// Package data 提供组件数据库与文件管理入口。
package data

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/plugindata"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// Register 注册组件的数据文件、受管数据库、KV、导出和清理入口。
func (s *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+httpapi.Prefix+"/plugins/{id}/data/export", s.dataExport)
	mux.HandleFunc("POST "+httpapi.Prefix+"/plugins/{id}/data/clear", s.dataClear)

	mux.HandleFunc("GET "+httpapi.Prefix+"/plugins/{id}/data/files", s.dataFiles)
	for _, method := range []string{"GET", "PUT"} {
		mux.HandleFunc(method+" "+httpapi.Prefix+"/plugins/{id}/data/files/content", s.dataContent)
	}
	for _, action := range []string{"mkdir", "rename", "delete"} {
		mux.HandleFunc("POST "+httpapi.Prefix+"/plugins/{id}/data/files/"+action, s.dataFileAction)
	}

	mux.HandleFunc("GET "+httpapi.Prefix+"/plugins/{id}/data/kv", s.dataKVList)
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		mux.HandleFunc(method+" "+httpapi.Prefix+"/plugins/{id}/data/kv/{key...}", s.dataKV)
	}

	mux.HandleFunc("GET "+httpapi.Prefix+"/plugins/{id}/data/tables", s.dataTables)
	for _, method := range []string{"GET", "POST"} {
		mux.HandleFunc(method+" "+httpapi.Prefix+"/plugins/{id}/data/tables/{table}/rows", s.dataRows)
	}
	for _, method := range []string{"PATCH", "DELETE"} {
		mux.HandleFunc(method+" "+httpapi.Prefix+"/plugins/{id}/data/tables/{table}/rows/{rowid}", s.dataRows)
	}
}

// DataKVRequest 在 ServeMux 规范化路径前接收不透明的键；管理认证与 CSRF 已完成。
func (s *Handler) DataKVRequest(w http.ResponseWriter, r *http.Request, requestPath string) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPut && r.Method != http.MethodDelete {
		return false
	}
	parts := strings.SplitN(requestPath, "/", 4)
	if len(parts) != 4 || parts[1] != "data" || parts[2] != "kv" {
		return false
	}
	id, err := url.PathUnescape(parts[0])
	if err != nil {
		response.Respond(w, nil, problem.Invalid(err.Error()))
		return true
	}
	key, err := url.PathUnescape(parts[3])
	if err != nil {
		response.Respond(w, nil, problem.Invalid(err.Error()))
		return true
	}
	r.SetPathValue("id", id)
	r.SetPathValue("key", key)
	s.dataKV(w, r)
	return true
}

// dataTarget 从 HTTP 请求提取目标组件标识与可选代次。
func dataTarget(r *http.Request) plugindata.Target {
	return plugindata.Target{
		PluginID:   r.PathValue("id"),
		Generation: r.URL.Query().Get("generation"),
	}
}

// parsePage 解析数据查询的偏移量和页长，省略时交由领域服务使用缺省值。
func parsePage(query url.Values) (plugindata.Page, error) {
	var page plugindata.Page
	for _, name := range []string{"offset", "limit"} {
		raw := query.Get(name)
		if raw == "" {
			continue
		}
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 || (name == "limit" && value == 0) {
			return plugindata.Page{}, problem.Invalid("invalid " + name)
		}
		if name == "offset" {
			page.Offset = value
		} else {
			page.Limit = value
		}
	}
	return page, nil
}

// serveDownload 发送文件下载响应，结束后关闭文件并释放归档临时资源或组件锁。
func serveDownload(w http.ResponseWriter, r *http.Request, download *plugindata.Download) {
	defer func() {
		if err := download.Close(); err != nil {
			slog.Error("close plugin data download failed", "error", err)
		}
	}()
	info, err := download.File.Stat()
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	w.Header().Set("Content-Type", download.MediaType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": download.Name}))
	w.Header().Set("Content-Length", fmt.Sprint(info.Size()))
	if r.Method == http.MethodHead {
		return
	}
	if _, err := io.Copy(w, io.NewSectionReader(download.File, 0, info.Size())); err != nil {
		slog.Error("write plugin data download failed", "error", err)
	}
}

// dataExport 导出选定组件的受管数据库快照和普通数据文件。
func (s *Handler) dataExport(w http.ResponseWriter, r *http.Request) {
	download, err := s.Service.Export(r.Context(), dataTarget(r))
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	serveDownload(w, r, download)
}

// dataClear 解码危险操作确认后清理选定组件的数据。
func (s *Handler) dataClear(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Confirm bool `json:"confirm"`
	}
	if err := response.Decode(r, &request); err != nil {
		response.Respond(w, nil, err)
		return
	}
	err := s.Service.Clear(r.Context(), dataTarget(r), request.Confirm)
	response.Respond(w, struct{}{}, err)
}

// dataFiles 列出选定组件数据目录中的文件与子目录。
func (s *Handler) dataFiles(w http.ResponseWriter, r *http.Request) {
	result, err := s.Service.ListFiles(r.Context(), dataTarget(r), r.URL.Query().Get("path"))
	response.Respond(w, result, err)
}

// dataContent 按请求方法下载或上传组件数据文件。
func (s *Handler) dataContent(w http.ResponseWriter, r *http.Request) {
	target := dataTarget(r)
	relPath := r.URL.Query().Get("path")
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		download, err := s.Service.OpenFile(r.Context(), target, relPath)
		if err != nil {
			response.Respond(w, nil, err)
			return
		}
		serveDownload(w, r, download)
		return
	}
	err := s.Service.UploadFile(r.Context(), target, relPath, r.Body, r.URL.Query().Get("overwrite") == "1")
	response.Respond(w, struct{}{}, err)
}

// dataFileAction 在选定组件数据目录中创建目录、重命名或删除条目。
func (s *Handler) dataFileAction(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Path      string `json:"path"`
		From      string `json:"from"`
		To        string `json:"to"`
		Recursive bool   `json:"recursive"`
	}
	if err := response.Decode(r, &request); err != nil {
		response.Respond(w, nil, err)
		return
	}

	target := dataTarget(r)
	var err error
	switch path.Base(r.URL.Path) {
	case "mkdir":
		err = s.Service.MakeDir(r.Context(), target, request.Path)
	case "rename":
		err = s.Service.RenameFile(r.Context(), target, request.From, request.To)
	case "delete":
		err = s.Service.DeleteFile(r.Context(), target, request.Path, request.Recursive)
	}
	response.Respond(w, struct{}{}, err)
}

// dataKVList 按前缀与分页参数列出受管 KV 条目。
func (s *Handler) dataKVList(w http.ResponseWriter, r *http.Request) {
	page, err := parsePage(r.URL.Query())
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	result, err := s.Service.ListKV(r.Context(), dataTarget(r), r.URL.Query().Get("prefix"), page)
	response.Respond(w, result, err)
}

// dataKV 按请求方法读取、写入或删除单条 KV。
func (s *Handler) dataKV(w http.ResponseWriter, r *http.Request) {
	target := dataTarget(r)
	key := r.PathValue("key")
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		result, err := s.Service.GetKV(r.Context(), target, key)
		response.Respond(w, result, err)
	case http.MethodPut:
		var request plugindata.KVWrite
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		err := s.Service.PutKV(r.Context(), target, key, request)
		response.Respond(w, struct{}{}, err)
	case http.MethodDelete:
		err := s.Service.DeleteKV(r.Context(), target, key)
		response.Respond(w, struct{}{}, err)
	}
}

// dataTables 列出选定受管库的表与列元数据。
func (s *Handler) dataTables(w http.ResponseWriter, r *http.Request) {
	result, err := s.Service.ListTables(r.Context(), dataTarget(r))
	response.Respond(w, result, err)
}

// dataRows 按请求方法读取或修改选定受管表中的记录。
func (s *Handler) dataRows(w http.ResponseWriter, r *http.Request) {
	target := dataTarget(r)
	table := r.PathValue("table")
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		query := r.URL.Query()
		page, err := parsePage(query)
		if err != nil {
			response.Respond(w, nil, err)
			return
		}
		where := make(map[string][]string)
		for key, values := range query {
			if column, ok := strings.CutPrefix(key, "where."); ok {
				where[column] = values
			}
		}
		result, err := s.Service.ListRows(r.Context(), target, table, plugindata.RowQuery{
			Where: where,
			Order: query.Get("order"),
			Desc:  query.Get("desc") == "1",
			Page:  page,
		})
		response.Respond(w, result, err)

	case http.MethodPost:
		var request struct {
			Values map[string]json.RawMessage `json:"values"`
		}
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		result, err := s.Service.InsertRow(r.Context(), target, table, request.Values)
		response.Respond(w, result, err)

	case http.MethodPatch:
		rowID, err := strconv.ParseInt(r.PathValue("rowid"), 10, 64)
		if err != nil {
			response.Respond(w, nil, problem.Invalid("invalid rowid"))
			return
		}
		var request struct {
			Values map[string]json.RawMessage `json:"values"`
		}
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		err = s.Service.UpdateRow(r.Context(), target, table, rowID, request.Values)
		response.Respond(w, struct{}{}, err)

	case http.MethodDelete:
		rowID, err := strconv.ParseInt(r.PathValue("rowid"), 10, 64)
		if err != nil {
			response.Respond(w, nil, problem.Invalid("invalid rowid"))
			return
		}
		err = s.Service.DeleteRow(r.Context(), target, table, rowID)
		response.Respond(w, struct{}{}, err)
	}
}
