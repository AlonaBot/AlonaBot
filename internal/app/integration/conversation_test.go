package integration

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk"
	conversationapi "github.com/AlonaBot/AlonaBot/sdk/conversation"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// historian 把测试步骤放进插件 Handler 执行，使历史按真实组件身份读写。
func historian(id string, steps <-chan func(context.Context) error) development.Component {
	p := sdk.NewPlugin()
	p.Command(id).Handle(func(c *sdk.CommandContext) error { return (<-steps)(c) })
	return native(id, p, componentresources.Resources{})
}

// readConversation 读完一个会话的全部分页。
func readConversation(ctx context.Context, key string) (entries []string, pages int, err error) {
	for from, more := uint64(1), true; more; pages++ {
		var page []conversationapi.Entry
		if page, from, more, err = conversationapi.List(ctx, key, from); err != nil {
			return nil, pages, err
		}
		for _, entry := range page {
			if entry.Seq != uint64(len(entries)+1) {
				return nil, pages, errors.New("conversation sequence has a gap")
			}
			entries = append(entries, string(entry.Entry))
		}
	}
	return entries, pages, nil
}

// TestConversationHistory 验证历史写入的原子性、分页、组件隔离、重启保留与管理清理。
func TestConversationHistory(t *testing.T) {
	const key = "chat/一"
	steps := make(chan func(context.Context) error, 1)
	components := []development.Component{historian("first", steps), historian("second", steps)}
	b := boot(t, setup{components: components})
	in := func(plugin string, step func(context.Context) error) {
		t.Helper()
		steps <- step
		b.expect("alice", "/"+plugin)
	}
	require := func(plugin, key string, want []string) {
		t.Helper()
		in(plugin, func(ctx context.Context) error {
			got, _, err := readConversation(ctx, key)
			if err == nil && !slices.Equal(got, want) {
				t.Errorf("%s %s has %d entries, want %d", plugin, key, len(got), len(want))
			}
			return err
		})
	}

	// 1. 整批写入原样保留 JSON；含无效条目的批次全部回滚且不占用序号。
	want := []string{`{ "index": 1 }`, `{"index":2}`}
	in("first", func(ctx context.Context) error {
		if last, err := conversationapi.Append(ctx, key, json.RawMessage(want[0]), json.RawMessage(want[1])); err != nil || last != 2 {
			t.Errorf("append = %d, %v", last, err)
		}
		if _, err := conversationapi.Append(ctx, key, json.RawMessage(`{"rollback":true}`), json.RawMessage(`{"broken":`)); errcode.Of(err) != errcode.InvalidArgument {
			t.Errorf("invalid batch error = %v", err)
		}
		return nil
	})
	require("first", key, want)

	// 2. 总量超过单帧的历史分页读取，内容与顺序不变。
	for size := 0; size <= wire.MaxFrame; size += 1 << 20 {
		want = append(want, `{"text":"`+strings.Repeat("x", 1<<20)+`"}`)
	}
	in("first", func(ctx context.Context) error {
		for _, entry := range want[2:] {
			if _, err := conversationapi.Append(ctx, key, json.RawMessage(entry)); err != nil {
				return err
			}
		}
		got, pages, err := readConversation(ctx, key)
		if err == nil && (pages < 2 || !slices.Equal(got, want)) {
			t.Errorf("paged history: pages=%d entries=%d, want %d", pages, len(got), len(want))
		}
		return err
	})

	// 3. 同名会话按组件隔离，组件只能清除自己的历史。
	own := []string{`{"owner":"second"}`}
	in("second", func(ctx context.Context) error {
		if _, err := conversationapi.Append(ctx, key, json.RawMessage(`{"cleared":true}`)); err != nil {
			return err
		}
		if err := conversationapi.Clear(ctx, key); err != nil {
			return err
		}
		_, err := conversationapi.Append(ctx, key, json.RawMessage(own[0]))
		return err
	})

	// 4. Core 重启后内容不变，管理清理只影响选定组件的会话。
	b.stop()
	b = boot(t, setup{dir: b.dir, components: components})
	require("first", key, want)
	summaries := read[[]struct {
		Key     string `json:"key"`
		Entries int    `json:"entries"`
	}](b, "/api/v1/plugins/first/conversations")
	if len(summaries) != 1 || summaries[0].Key != key || summaries[0].Entries != len(want) {
		t.Fatalf("conversation summaries = %+v", summaries)
	}
	b.admin(http.MethodDelete, "/api/v1/plugins/first/conversations/"+url.PathEscape(key), nil, http.StatusOK)
	require("first", key, nil)
	in("second", func(ctx context.Context) error {
		page, _, _, err := conversationapi.List(ctx, key, 0)
		if err == nil && (len(page) != 1 || string(page[0].Entry) != own[0]) {
			t.Errorf("second history = %+v", page)
		}
		return err
	})
}
