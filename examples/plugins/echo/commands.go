package main

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
	"github.com/AlonaBot/AlonaBot/sdk/pubsub"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

const (
	askTimeout    = time.Minute
	keywordPhrase = "echo example keyword"
	rawPhrase     = "echo example raw"
)

// Calculation 以结构体标签声明必需参数和默认参数。
type Calculation struct {
	A int64 `arg:"a"`
	B int64 `arg:"b" default:"1"`
}

// NotesQuery 请求当前插件对象的笔记快照。
type NotesQuery struct{}

// NotesSnapshot 携带笔记列表，不包含调用者身份。
type NotesSnapshot struct {
	Notes []string `json:"notes"`
}

var (
	notesService   = rpc.JSON[NotesQuery, NotesSnapshot]("echo/notes")
	notesPublished = pubsub.Define[NotesSnapshot]("echo/notes_published")
)

type notebook struct {
	mu        sync.Mutex // 命令、Service 和 Bus 回调可并发访问同一个对象。
	notes     []string
	published []string
}

// registerCommands 登记回声和笔记功能；命令、服务和订阅共享该插件对象的笔记本。
func registerCommands(p *sdk.Plugin) {
	book := &notebook{}

	// 1. 登记命令和文本路由，发布命令将当前笔记快照发到总线。
	p.Command("echo").Menu().Args("text").Optional("text", "echo").RawTail().Handle(echoText)
	notes := p.Sub("notebook").Permission(permissionapi.User).Group("note")
	notes.Command("add").Alias("n", "add").Args("text").RawTail().Handle(book.add)
	notes.Command("list").Alias("n", "list").Handle(book.list)
	notes.Command("publish").Handle(func(c *sdk.CommandContext) error {
		_, err := notesPublished.Publish(c, book.snapshot())
		if err != nil {
			return err
		}
		return c.Reply(c.T("echo.published"))
	})
	notes.Command("published").Handle(book.listPublished)
	p.Command("calc").Menu().Handle(calculate)
	p.Regex(`^roll (\d+)d(\d+)$`).Handle(func(c *sdk.CommandContext) error {
		match := c.Match()
		return c.Reply(c.T("echo.roll", "count", match[1], "sides", match[2]))
	})
	p.Keyword(keywordPhrase).IgnoreCase().Handle(func(c *sdk.CommandContext) (message.Content, error) {
		return message.Text(c.T("echo.keyword")), nil
	})
	p.Raw().Rule(func(c *sdk.RuleContext) (bool, error) {
		return c.Text() == rawPhrase, nil
	}).Handle(func(c *sdk.CommandContext) error { return c.Reply(c.T("echo.raw")) })
	p.Command("ask").Menu().Permission(permissionapi.User).Continue().Handle(ask)

	// 2. 暴露当前快照，并让订阅维护最近一次接收的快照。
	rpc.Register(p, notesService).Access(rpc.AccessPublic).Handle(func(_ *sdk.RPCContext, _ NotesQuery) (NotesSnapshot, error) {
		return book.snapshot(), nil
	})
	pubsub.Subscribe(p, notesPublished).Handle(func(_ *sdk.SubscriptionContext, snapshot NotesSnapshot) error {
		book.mu.Lock()
		defer book.mu.Unlock()
		book.published = slices.Clone(snapshot.Notes)
		return nil
	})
}

// echoText 用当前命令的默认会话回复传入的文本。
func echoText(c *sdk.CommandContext, text string) error { return c.Reply(text) }

// add 追加一条笔记并回复确认，即使回复失败也保留笔记。
func (b *notebook) add(c *sdk.CommandContext, text string) error {
	b.mu.Lock()
	b.notes = append(b.notes, text)
	b.mu.Unlock()
	return c.Reply(c.T("echo.added"))
}

// snapshot 在持锁期间复制当前笔记，返回与内部切片分离的快照。
func (b *notebook) snapshot() NotesSnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	return NotesSnapshot{Notes: append([]string{}, b.notes...)}
}

// list 回复当前笔记快照，列表为空时发送本地化提示。
func (b *notebook) list(c *sdk.CommandContext) error { return replyNotes(c, b.snapshot().Notes) }

// listPublished 回复最近一次已发布的笔记快照。
func (b *notebook) listPublished(c *sdk.CommandContext) error {
	b.mu.Lock()
	notes := slices.Clone(b.published)
	b.mu.Unlock()
	return replyNotes(c, notes)
}

// replyNotes 逐行回复笔记，无笔记时回复本地化的空列表提示。
func replyNotes(c *sdk.CommandContext, notes []string) error {
	if len(notes) == 0 {
		return c.Reply(c.T("echo.empty"))
	}
	return c.Reply(strings.Join(notes, "\n"))
}

// calculate 返回两个参数的整数和，超出 int64 范围时返回 InvalidArgument。
func calculate(c *sdk.CommandContext, args Calculation) (message.Content, error) {
	if args.B > 0 && args.A > math.MaxInt64-args.B || args.B < 0 && args.A < math.MinInt64-args.B {
		return nil, errcode.InvalidArgument.New("sum overflows int64")
	}
	return message.Text(strconv.FormatInt(args.A+args.B, 10)), nil
}

// ask 发送本地化提示，等待续接事件后将答案填入回复。
func ask(c *sdk.ContinuationContext) error {
	if err := c.Reply(c.T("echo.question")); err != nil {
		return err
	}
	next, err := c.Wait(askTimeout)
	if err != nil {
		return err
	}
	return c.Reply(c.T("echo.answer", "text", next.Text()))
}
