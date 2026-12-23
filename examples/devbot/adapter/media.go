package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	formatapi "github.com/AlonaBot/AlonaBot/sdk/adapter/format"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// MediaCard 保存回环平台原生图文卡片，图片始终采用通用媒体来源。
type MediaCard struct {
	Title string              `json:"title"`
	Image message.MediaSource `json:"image"`
}

// ImageCard 定义回环平台原生图文格式。
var ImageCard = formatapi.Define[MediaCard](adapter.Namespace("devloop")).Name("image_card")

// MediaReceived 定义带有可读取图片的原生入站事件。
var MediaReceived = event.Chat[MediaCard]("devloop.media_received", 1)

// injectMedia 登记开发用媒体文件，并向实例交付带入站引用的扩展事件。
func (a *loopback) injectMedia(w http.ResponseWriter, r *http.Request) {
	// 1. 读取上传内容。未声明 MIME 时用内容判断，不要求测试方提供。
	id := r.URL.Query().Get("instance")
	content, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	mime := r.Header.Get("Content-Type")
	if mime == "" {
		mime = http.DetectContentType(content)
	}

	// 2. 给目标实例登记文件，再向 Core 暴露文件 ID。找不到该实例时不写入文件表。
	number := fmt.Sprint(a.sequence.Add(1))
	a.mu.Lock()
	core := a.clients[id]
	if core == nil {
		a.mu.Unlock()
		http.Error(w, "instance unavailable", http.StatusServiceUnavailable)
		return
	}
	a.files[id][number] = content
	a.mu.Unlock()

	// 3. 交付携带文件引用的事件。只有 Core 接纳事件才返回成功；队列满和投递错误分别报告。
	incoming := &message.IncomingMedia{Token: number, Size: uint64(len(content)), MIME: mime, Readability: message.Readable}
	event, err := MediaReceived.New(message.Event{ID: number, Source: message.SourceAdapter, OccurredAt: time.Now(), AdapterID: adapterID, AdapterInstanceID: id, AccountID: id, Session: message.SID(id, message.ChatPrivate, "chat", ""), ChatType: message.ChatPrivate, Actor: &message.Actor{ExternalUserID: "user", AdapterInstanceID: id}}, MediaCard{Title: r.URL.Query().Get("title"), Image: incoming.Source()})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	accepted, err := core.Emit(r.Context(), event)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !accepted {
		http.Error(w, "event not accepted: dispatch queue full", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SendMediaCard 在回环平台发送卡片的原生 JSON，便于开发时直接查看内容。
func (i *Instance) SendMediaCard(ctx context.Context, to string, card MediaCard) (*message.SendResult, *errcode.Error) {
	raw, err := json.Marshal(card)
	if err != nil {
		return nil, errcode.InvalidArgument.Errorf("encode media card: %v", err)
	}
	return i.send(ctx, to, message.Chain{message.Text(string(raw))})
}

// ReadPlatformFile 读取本实例通过媒体注入路由接收的文件。
func (i *Instance) ReadPlatformFile(_ context.Context, fileID string, offset uint64, length uint32) (data []byte, next uint64, eof bool, err error) {
	i.owner.mu.Lock()
	defer i.owner.mu.Unlock()
	content, ok := i.owner.files[i.account][fileID]
	if !ok {
		return nil, 0, false, errcode.NotFound.New("platform file not found")
	}
	if offset > uint64(len(content)) {
		return nil, 0, false, errcode.InvalidArgument.New("offset exceeds platform file size")
	}
	end := min(uint64(len(content)), offset+uint64(length))
	return append([]byte(nil), content[offset:end]...), end, end == uint64(len(content)), nil
}
