package probe

import (
	"context"
	"strconv"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/button"
	i18napi "github.com/AlonaBot/AlonaBot/sdk/i18n"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
	ruleapi "github.com/AlonaBot/AlonaBot/sdk/rule"
	sendapi "github.com/AlonaBot/AlonaBot/sdk/send"
	taskapi "github.com/AlonaBot/AlonaBot/sdk/task"
)

// scheduleInterval 是静态任务的触发周期，也是动态提醒相对于创建时的延迟。
const scheduleInterval = 24 * time.Hour

// TaskArgs 保存 Core 持久化并在触发时恢复的发送参数。
type TaskArgs struct {
	Session string `json:"session"`
	Text    string `json:"text"`
}

// registerScenarios 登记按钮、消息发送和任务场景，供测试通过真实 SDK 入口触发。
func registerScenarios(p *sdk.Plugin) {
	// 1. 登记按钮和生成按钮菜单的命令，分开观察普通点击和管理员点击。
	first, second, admin := button.Define[string]("first"), button.Define[string]("second"), button.Define[string]("admin")
	click := func(c *sdk.ButtonContext, value string) error {
		return c.Reply(c.T("choice", "value", value, "user", c.User()))
	}
	button.On(p, first).Handle(click)
	button.On(p, second).Handle(click)
	button.On(p, admin).Permission(permissionapi.Admin).Handle(click)
	p.Command("menu").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		return message.Chain{message.Text(c.T("buttons")), message.Buttons([]message.Button{
			first.Button(c.T("first"), "one"), second.Button(c.T("second"), "two"),
		})}, nil
	})
	p.Command("adminmenu").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		return message.Chain{message.Text(c.T("buttons")), message.Buttons([]message.Button{admin.Button(c.T("admin"), "admin")})}, nil
	})

	// 2. 登记条件回复和多媒体发送场景。
	p.Command("rule").Rule(ruleapi.ToMe()).Handle(func(c *sdk.CommandContext) error { return c.Reply(c.T("pong")) })
	p.Command("album").Handle(func(c *sdk.CommandContext) error {
		_, err := c.Send(message.Chain{message.ImageURL("https://example.com/one.png"), message.ImageURL("https://example.com/two.png")})
		return err
	})

	// 3. 登记静态任务，以及可创建和查询的动态提醒。
	p.Every("tick", scheduleInterval).Handle(func(c *sdk.TaskContext) error {
		_, err := c.SendTo(message.SID("plugintest", "private:alice", ""), message.Text(c.T("tick")))
		return err
	})
	task := taskapi.Define[TaskArgs]("remind")
	taskapi.On(p, task).Handle(func(c *sdk.TaskContext, args TaskArgs) error {
		_, err := c.SendTo(args.Session, message.Text(args.Text))
		return err
	})
	p.Command("remind").Args("key", "text").Handle(func(c *sdk.CommandContext, key, text string) error {
		_, err := task.At(c, time.Now().Add(scheduleInterval), TaskArgs{Session: c.Session(), Text: text}, taskapi.Key(key))
		return err
	})
	p.Command("tasks").Handle(func(c *sdk.CommandContext) error {
		tasks, err := task.List(c)
		if err != nil {
			return err
		}
		return c.Reply(strconv.Itoa(len(tasks)))
	})
}

// Background 让测试在 Start 返回后控制一次插件身份的真实后台发送。
type Background struct {
	Send   <-chan struct{}
	Done   chan<- error
	To     string
	cancel context.CancelFunc
}

// Ready 只登记受插件 context 管理的 goroutine，由测试 channel 决定发送时刻。
func (b *Background) Ready(ctx context.Context) error {
	// OnReady 的调用期限在返回时结束；后台归属插件，通过 OnStop 取消。
	ctx, b.cancel = context.WithCancel(context.WithoutCancel(ctx))
	go func() {
		select { // 停止插件时退出，测试无需为清理再发送信号。
		case <-ctx.Done():
			return
		case <-b.Send:
		}

		_, err := sendapi.Send(ctx, b.To, message.Text(i18napi.T(ctx, "background")))
		select {
		case b.Done <- err:
		case <-ctx.Done():
		}
	}()

	return nil
}

// Stop 结束尚未收到测试信号的后台工作。
func (b *Background) Stop(context.Context) error {
	b.cancel()
	return nil
}
