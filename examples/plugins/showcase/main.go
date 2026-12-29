// showcase 演示 SDK 全部公共签名的组合方式；可以真实运行的最小插件见 examples/plugins/lifecycle。
//
// 示例包括一个根插件、两类 Handler、StopPropagation、配置回调、HTTP Handler 与静态及动态任务。
// New 登记路由与生命周期回调。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/task"
)

// OnConfigLoad 检查 interval_seconds 非负，原样返回完整配置。
func (*Demo) OnConfigLoad(_ context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var c struct {
		Interval int64 `json:"interval_seconds"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}
	if c.Interval < 0 {
		return nil, errors.New("interval_seconds must not be negative")
	}
	return raw, nil
}

// Demo 作为根插件注册命令、HTTP 路由与定时任务；插件 ID 来自 plugin.yaml。
type Demo struct {
	plugin   *sdk.Plugin
	reminder task.Type[ReminderArgs]
}

// ReminderArgs 保存提醒发送所需的会话与完整文本。
type ReminderArgs struct {
	Session string `json:"session"`
	Text    string `json:"text"`
}

// New 每次创建独立的插件和示例状态。
func New() *sdk.Plugin {
	p := sdk.NewPlugin()

	demo := &Demo{plugin: p, reminder: task.New[ReminderArgs]("remind")}
	p.OnTask(demo.reminder).Handle(demo.Remind)
	p.OnConfigLoad(demo.OnConfigLoad)
	p.OnStart(demo.OnStart)
	g := p.Group("demo")
	g.Command("hello").Handle(demo.Hello)
	g.Command("echo").Handle(demo.Echo)
	g.Command("remind").Handle(demo.CreateReminder)
	g.Command("cancel").Handle(demo.CancelReminder)
	p.HTTP(http.MethodGet, "/status").Handle(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	p.Every("tick", time.Minute).Handle(func(*sdk.TaskContext) error { return nil })
	return p
}

// CreateReminder 在当前用户与会话内创建提醒，回复用户输入的 key。
func (p *Demo) CreateReminder(c *sdk.CommandContext, key string, seconds int64, text string) (message.Content, error) {
	internalKey, err := reminderKey(c, key)
	if err != nil {
		return nil, err
	}
	_, err = p.reminder.At(c, time.Now().Add(time.Duration(seconds)*time.Second),
		ReminderArgs{Session: c.Session(), Text: text}, task.Key(internalKey))
	if err != nil {
		return nil, err
	}
	return message.Text(key), nil
}

// CancelReminder 取消当前用户在当前会话的提醒，成功后回显用户输入的 key。
func (p *Demo) CancelReminder(c *sdk.CommandContext, key string) (message.Content, error) {
	internalKey, err := reminderKey(c, key)
	if err != nil {
		return nil, err
	}
	if err := p.reminder.Cancel(c, internalKey); err != nil {
		return nil, err
	}
	return message.Text(key), nil
}

// reminderKey 生成带用户和会话作用域的任务键，超过 128 字节时返回 InvalidArgument。
func reminderKey(c *sdk.CommandContext, key string) (string, error) {
	user, session := c.User(), c.Session()
	// 长度前缀保留各段边界，用户 key 中的分隔符也无法改变身份作用域。
	internalKey := fmt.Sprintf("%d:%s/%d:%s/%s", len(user), user, len(session), session, key)
	if len(internalKey) > 128 { // 按 UTF-8 字节限制完整内部 key。
		return "", errcode.InvalidArgument.New("reminder key with user and session scope exceeds 128 bytes")
	}
	return internalKey, nil
}

// Remind 使用参数保存的会话显式发送提醒。
func (*Demo) Remind(c *sdk.TaskContext, args ReminderArgs) error {
	_, err := c.SendTo(args.Session, message.Text(args.Text))
	return err
}

// Hello 响应 /demo hello，返回要自动回复的 Chain；成功且非空时由 Core 发送一次。
func (p *Demo) Hello(c *sdk.CommandContext) (message.Content, error) {
	c.StopPropagation()
	return message.Chain{message.Text(p.plugin.Config(c).String("greeting"))}, nil
}

// Echo 响应 /demo echo <text> <times>，在 Handler 内主动发送 times 次 text。
func (p *Demo) Echo(c *sdk.CommandContext, text string, times int64) error {
	for i := int64(0); i < times; i++ {
		if _, err := c.Send(message.Chain{message.Text(text)}); err != nil {
			return err
		}
	}
	return nil
}

// OnStart 演示生命周期 Hook 的签名，不做任何事。
func (p *Demo) OnStart(context.Context) error { return nil }

// main 把根插件交给 SDK 运行，失败时打印原因并退出。
func main() {
	if err := sdk.Run(New()); err != nil {
		log.Fatal(err)
	}
}
