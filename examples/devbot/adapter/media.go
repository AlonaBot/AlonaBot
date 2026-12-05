package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/adapter"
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
var ImageCard = message.DefineExtension[MediaCard]("devloop.image_card", 1)

// MediaReceived 定义带有可读取图片的原生入站事件。
var MediaReceived = event.Define[MediaCard]("devloop.media_received", 1)

// mediaRoute 提供开发用媒体注入路由，登记实例文件并交付带入站引用的扩展事件。
func (a *loopback) mediaRoute() adapter.HTTPRoute {
	return adapter.HTTPRoute{Method: http.MethodPost, Path: "/inject-media", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 1. 读取注入内容及 MIME，文件编号由示例平台分配。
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

		// 2. 在同一锁内确认实例和登记文件，之后才允许 Core 使用文件 ID。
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

		// 3. 交付扩展事件，并将队列拒绝与交付错误分别返回给调用方。
		incoming := &message.IncomingMedia{Token: number, Size: uint64(len(content)), MIME: mime, Readability: message.Readable}
		event, err := MediaReceived.New(message.Event{ID: number, Source: message.SourceAdapter, OccurredAt: time.Now(), AdapterID: adapterID, AdapterInstanceID: id, AccountID: id, Session: message.SID(adapterID, "chat", ""), ChatType: message.ChatPrivate, Actor: &message.Actor{ExternalUserID: "user", AdapterInstanceID: id}}, MediaCard{Title: r.URL.Query().Get("title"), Image: incoming.Source()})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		accepted, err := core.Deliver(r.Context(), event, nil)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if !accepted {
			http.Error(w, "event not accepted: dispatch queue full", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})}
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
func (i *Instance) ReadPlatformFile(_ context.Context, fileID string, offset uint64, length uint32) ([]byte, uint64, bool, error) {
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
