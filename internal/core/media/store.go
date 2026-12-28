// Package media 管理 Session 所有的媒体对象、授权、发送租约和暂存配额。
//
// [Store] 经 [Store.AddServices] 提供顺序上传，经 [Store.Lookup] 查询已提交文件。
// [Store.LeaseForSend] 准备出站来源，[Store.AddURLService] 与 [Store.ServeHTTP] 提供租约内的临时 URL。
// 调用方负责定期 Sweep 和在 Session 结束时 ReleaseSession。
package media

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

const (
	tokenBytes    = 16
	schemaVersion = 1
	directoryMode = 0700
	fileMode      = 0600
)

// Limits 指定字节配额、未完成上传数量和有效期。
type Limits struct {
	MaxFileBytes, MaxSessionBytes, MaxCoreBytes int64
	MaxUploads                                  int
	TTL                                         time.Duration
}

// NewLimits 读取媒体调优参数的生效值。
func NewLimits(v tune.Values) Limits {
	return Limits{v.MediaMaxObject, v.MediaSessionBudget, v.MediaDiskBudget, v.MediaMaxUploads, v.MediaTTL}
}

// File 描述已提交且尚未过期的媒体文件。
type File struct {
	Path      string
	Size      uint64
	MIME      string
	SHA256    []byte
	ExpiresAt time.Time
}

type entry struct {
	file    File
	owner   string       // owner Session 的 SessionKey
	offset  uint64       // 已确认写入的长度，单位为字节
	leases  int          // 此上传对象的在途发送租约数，由 Store.mu 保护
	grants  int          // 此上传对象尚存的委托令牌数，由 Store.mu 保护
	retired bool         // 原引用已撤销或到期，最后一个消费者负责回收文件
	lease   *mediaLease  // 非 nil 表示绑定 Adapter Session 的只读消费令牌
	grant   *entry       // 非 nil 表示委托令牌，指向原上传对象
	targets []*pb.Target // 委托令牌的发送范围；原上传引用沿用 owner 权利
}

// Store 串行管理文件变更与配额；上传提交后只转移索引，保留原有占用。
// 上传文件每块写入后关闭，Store 无需持有长期文件描述符。
type Store struct {
	mu              sync.Mutex // 同时保护文件、索引与配额，避免释放和写入交错
	dir             string
	lim             Limits
	now             func() time.Time
	uploads         map[string]*entry
	refs            map[string]*entry
	used            map[string]int64 // SessionKey 到预留与引用占用字节数之和，由 mu 保护
	total           int64
	readers         *adapter.Registry
	incoming        map[string]*incomingObject
	bySource        map[platformFile]string
	incomingTokens  map[string]*incomingAccess
	baseURL         *url.URL            // AddURLService 保存的已校验配置
	urls            map[string]urlGrant // 临时 URL 绑定消费租约与签发主机名，由 mu 保护
	acquireActivity func(router.Caller) (func(), error)
}

// SetActivity 接入当前 Core 的 Session 活动登记，须在开放服务前装配。
func (s *Store) SetActivity(acquire func(c router.Caller) (release func(), err error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acquireActivity = acquire
}

// acquire 获取媒体操作期间的 Session 活动引用。未绑定回调时返回空释放函数。
func (s *Store) acquire(c router.Caller) (func(), error) {
	if s.acquireActivity == nil {
		return func() {}, nil
	}
	return s.acquireActivity(c)
}

// operation 为协议媒体操作在实际执行期间持有 Session 活动引用。
func (s *Store) operation(fn router.ServiceFunc) router.ServiceFunc {
	return func(ctx context.Context, c router.Caller, in *wire.Inbound) wire.Response {
		release, err := s.acquire(c)
		if err != nil {
			return failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, err)
		}
		defer release()
		return fn(ctx, c, in)
	}
}

// Open 清空独占媒体目录中的遗留文件；清理失败直接返回原错误。
func Open(dir string, lim Limits, now func() time.Time) (*Store, error) {
	if err := os.MkdirAll(dir, directoryMode); err != nil {
		return nil, fmt.Errorf("create media directory: %w", err)
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list media directory: %w", err)
	}
	for _, f := range files {
		if err := os.RemoveAll(filepath.Join(dir, f.Name())); err != nil {
			return nil, fmt.Errorf("clean media directory: %w", err)
		}
	}
	return &Store{dir: dir, lim: lim, now: now, uploads: make(map[string]*entry), refs: make(map[string]*entry), used: make(map[string]int64)}, nil
}

// AddServices 注册三个 Core 固定上传服务。
func (s *Store) AddServices(m *router.Mux) {
	m.Handle(wire.ServiceMediaBeginUpload, s.operation(s.begin))
	m.Handle(wire.ServiceMediaWriteChunk, s.operation(s.write))
	m.Handle(wire.ServiceMediaCommitUpload, s.operation(s.commit))
}

// decode 核对 Protobuf 编码、Schema 与版本后将请求解码到 msg。
func decode(in *wire.Inbound, msg proto.Message) error {
	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != validate.SchemaID(msg) || in.Payload.SchemaVersion != schemaVersion {
		return fmt.Errorf("expected media protobuf schema version %d", schemaVersion)
	}
	return proto.Unmarshal(in.Payload.Bytes, msg)
}

// failure 用指定错误码和原错误文本构造媒体协议失败响应。
func failure(code pb.ErrorCode, err error) wire.Response {
	return wire.Response{Err: &pb.ErrorInfo{Code: code, SafeMessage: err.Error()}}
}

// response 按本服务的 Protobuf 契约编码媒体响应。
func response(msg proto.Message) wire.Response {
	b, err := proto.Marshal(msg)
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, err)
	}
	return wire.Response{Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(msg), SchemaVersion: schemaVersion, Bytes: b}}
}

// token 生成媒体索引使用的随机十六进制令牌。
func token() string {
	b := make([]byte, tokenBytes)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// begin 校验上传声明并分配临时文件、截止时间和 Session 字节额度。
func (s *Store) begin(_ context.Context, c router.Caller, in *wire.Inbound) wire.Response {
	// 1. 校验上传声明，拒绝无效大小、MIME 和摘要。
	req := &pb.BeginUploadRequest{}
	if err := decode(in, req); err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err)
	}
	if req.Size == 0 || req.Size > uint64(s.lim.MaxFileBytes) || req.Mime == "" || len(req.Sha256) != sha256.Size {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, errors.New("invalid media size, MIME or SHA256"))
	}

	// 2. 准入、建文件和登记共用锁，避免回收或其他请求穿插占用配额。
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep()

	// 3. 先核对上传槽与两级字节余量，再创建临时文件。
	count := 0
	for _, e := range s.uploads {
		if e.owner == c.SessionKey {
			count++
		}
	}
	size := int64(req.Size)
	if count >= s.lim.MaxUploads || size > s.lim.MaxSessionBytes-s.used[c.SessionKey] || size > s.lim.MaxCoreBytes-s.total {
		return failure(pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, errors.New("media quota exceeded"))
	}

	// 4. 创建独占文件；创建或关闭失败时保留原有配额。
	id := token()
	path := filepath.Join(s.dir, id)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fileMode)
	if err != nil {
		return s.storageFailure(path, err)
	}
	if err := f.Close(); err != nil {
		s.remove(path)
		return s.storageFailure(path, err)
	}

	// 5. 文件就绪后登记 Begin 期限与预留，之后才返回上传 ID。
	expires := s.now().Add(s.lim.TTL)
	s.uploads[id] = &entry{file: File{path, req.Size, req.Mime, bytes.Clone(req.Sha256), expires}, owner: c.SessionKey}
	s.used[c.SessionKey] += size
	s.total += size
	return response(&pb.BeginUploadResponse{UploadId: id, ExpiresAtUnixMs: expires.UnixMilli()})
}

// write 按预期偏移追加上传块并更新偏移；分块校验或写入失败时撤销该上传。
func (s *Store) write(_ context.Context, c router.Caller, in *wire.Inbound) wire.Response {
	req := &pb.WriteChunkRequest{}
	if err := decode(in, req); err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep()
	e, ok := s.uploads[req.UploadId]
	if !ok || e.owner != c.SessionKey {
		return failure(pb.ErrorCode_ERROR_CODE_NOT_FOUND, errors.New("upload not found"))
	}
	if req.Offset != e.offset || len(req.Data) > wire.MaxMediaChunk || uint64(len(req.Data)) > e.file.Size-e.offset {
		s.release(s.uploads, req.UploadId, e)
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, errors.New("invalid media chunk offset or size"))
	}
	f, err := os.OpenFile(e.file.Path, os.O_WRONLY|os.O_APPEND, fileMode)
	if err == nil {
		_, writeErr := f.Write(req.Data)
		err = errors.Join(writeErr, f.Close())
	}
	if err != nil {
		s.release(s.uploads, req.UploadId, e)
		return s.storageFailure(e.file.Path, err)
	}
	e.offset += uint64(len(req.Data))
	return response(&pb.WriteChunkResponse{NextOffset: e.offset})
}

// commit 校验已上传文件的大小和摘要，将上传索引换成重新计时的媒体引用。
func (s *Store) commit(_ context.Context, c router.Caller, in *wire.Inbound) wire.Response {
	// 1. 校验请求，在锁内清理过期上传并核对 Session 所有权。
	req := &pb.CommitUploadRequest{}
	if err := decode(in, req); err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep()
	e, ok := s.uploads[req.UploadId]
	if !ok || e.owner != c.SessionKey {
		return failure(pb.ErrorCode_ERROR_CODE_NOT_FOUND, errors.New("upload not found"))
	}

	// 2. 核对真实文件大小与摘要；持锁使校验和签发之间不会发生回收。
	f, err := os.Open(e.file.Path)
	if err != nil {
		s.release(s.uploads, req.UploadId, e)
		return s.storageFailure(e.file.Path, err)
	}
	digest := sha256.New()
	n, readErr := io.Copy(digest, f)
	if err := errors.Join(readErr, f.Close()); err != nil {
		s.release(s.uploads, req.UploadId, e)
		return s.storageFailure(e.file.Path, err)
	}
	if uint64(n) != e.file.Size || !bytes.Equal(digest.Sum(nil), e.file.SHA256) {
		s.release(s.uploads, req.UploadId, e)
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, errors.New("media size or SHA256 mismatch"))
	}

	// 3. 从 Commit 起计算引用期限，转移索引并保留原有配额占用。
	id := token()
	e.file.ExpiresAt = s.now().Add(s.lim.TTL)
	delete(s.uploads, req.UploadId)
	s.refs[id] = e
	return response(&pb.CommitUploadResponse{Ref: &pb.MediaRef{Token: id, Size: e.file.Size, Mime: e.file.MIME, Sha256: bytes.Clone(e.file.SHA256), ExpiresAtUnixMs: e.file.ExpiresAt.UnixMilli()}})
}

// Lookup 校验引用的 Session 所有权与期限，返回独立的摘要副本。
func (s *Store) Lookup(token string, c router.Caller) (File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep()
	e, ok := s.refs[token]
	if !ok || e.owner != c.SessionKey {
		return File{}, &wire.CallError{ErrorInfo: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, SafeMessage: "media reference not found"}}
	}
	f := e.file
	f.SHA256 = bytes.Clone(f.SHA256)
	return f, nil
}

// ReleaseSession 回收指定 Session 的上传与引用，其他 Session 保持原状。
func (s *Store) ReleaseSession(sessionKey string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, entries := range []map[string]*entry{s.uploads, s.refs} {
		for id, e := range entries {
			if e.owner == sessionKey {
				s.release(entries, id, e)
			}
		}
	}
	s.releaseIncomingSession(sessionKey)
}

// Sweep 回收全部到期上传与引用。
func (s *Store) Sweep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep()
}

// sweep 删除过期上传与引用，并回收入站对象。调用方须持有 s.mu。
func (s *Store) sweep() {
	now := s.now()
	for _, entries := range []map[string]*entry{s.uploads, s.refs} {
		for id, e := range entries {
			if !now.Before(e.file.ExpiresAt) {
				s.release(entries, id, e)
			}
		}
	}
	s.sweepIncoming()
}

// release 移除上传或引用索引，释放租约或授权；底层文件和额度等最后一个持有者释放后回收。调用方须持有 s.mu。
func (s *Store) release(entries map[string]*entry, id string, e *entry) {
	delete(entries, id)
	if e.lease != nil {
		s.releaseLease(e.lease)
		return
	}
	if e.grant != nil {
		e.grant.grants--
		if e.grant.retired && e.grant.grants == 0 && e.grant.leases == 0 {
			s.release(nil, "", e.grant)
		}
		return
	}
	if e.leases > 0 || e.grants > 0 {
		e.retired = true
		return
	}
	s.remove(e.file.Path)
	s.total -= int64(e.file.Size)
	s.used[e.owner] -= int64(e.file.Size)
	if s.used[e.owner] == 0 {
		delete(s.used, e.owner)
	}
}

// remove 删除媒体文件，清理失败时记录文件路径和原因。
func (s *Store) remove(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn(fmt.Sprintf("Failed to remove media file %s: %v", path, err), "path", path, "err", err)
	}
}

// storageFailure 记录底层文件错误并向调用方返回通用存储错误。
func (s *Store) storageFailure(path string, err error) wire.Response {
	slog.Error(fmt.Sprintf("Failed to store media at %s: %v", path, err), "path", path, "err", err)
	return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, errors.New("media storage failed"))
}
