//go:build unix

package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"testing"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

type registryReport struct {
	Mention, Combined, Rejected *message.SendResult
	Echo                        string
	Formats                     []message.Format
	Code                        errcode.Code
	Error                       string
}

// TestAdapterRegistryAcrossProcesses 验证示例 Adapter 的分发、声明和 Core 的签发前检查。
func TestAdapterRegistryAcrossProcesses(t *testing.T) {
	// 1. 使用原样的示例 Adapter，与独立运行的测试插件经 Core 通信。
	plugin, adapter, dir := prepareDevbotExample(t)
	developmentWrite(t, filepath.Join(plugin, "plugin.go"), registryProbe)
	c := startDevelopmentCore(t, dir, plugin, adapter)
	c.waitActivation("alonabot-plugin-devbot")
	c.waitActivation("alonabot-adapter-devbot")
	devbotAdapterSession(t, c)

	// 2. 触发真实入站事件，并通过插件的同步结果入口读取各次调用结果。
	_, status, body := devbotRequest(t, c, dir, http.MethodPost, "/plugins/alonabot-adapter-devbot/inject?instance=one&text=/hello")
	if status != http.StatusNoContent {
		t.Fatalf("inject registry probe: %d %s\n%s", status, body, c.log())
	}
	_, status, body = devbotRequest(t, c, dir, http.MethodGet, "/plugins/alonabot-plugin-devbot/registry-result")
	var report registryReport
	if status != http.StatusOK {
		t.Fatalf("registry probe response: %d %s\n%s", status, body, c.log())
	}
	if err := json.Unmarshal(body, &report); err != nil || report.Error != "" {
		t.Fatalf("registry probe: %v %s", err, body)
	}

	// 3. 核对独立发送、原片段下标、物理 ID、动作和冻结描述，再核对实际签发存储。
	for _, check := range []struct {
		result *message.SendResult
		parts  int
	}{{report.Mention, 1}, {report.Combined, 2}} {
		result := check.result
		if result == nil || result.Status != message.SendAccepted || len(result.PartResults) != check.parts ||
			len(result.PlatformMessageIDs) != check.parts || result.ProviderAcceptedAt.IsZero() || result.PrimaryPlatformMessageID != result.PlatformMessageIDs[0] {
			t.Fatalf("wanted %d accepted operations, got %+v", check.parts, result)
		}
		for i, part := range result.PartResults {
			if part.Status != message.PartAccepted || part.PartIndex != uint32(i) ||
				!slices.Equal(part.SegmentIndexes, []uint32{uint32(i)}) ||
				!slices.Equal(part.PlatformMessageIDs, []string{result.PlatformMessageIDs[i]}) {
				t.Fatalf("part %d: %+v", i, part)
			}
		}
	}
	if report.Combined.PlatformMessageIDs[0] == report.Combined.PlatformMessageIDs[1] || report.Echo != "typed echo" {
		t.Fatalf("combined IDs or action result: %+v", report)
	}
	for _, want := range []struct {
		name   message.StandardFormat
		status message.SupportStatus
	}{
		{message.StandardText, message.SupportSupported},
		{message.StandardMention, message.SupportSupported},
		{message.StandardImage, message.SupportSupported},
		{message.StandardButtons, message.SupportUnsupported},
	} {
		if !slices.ContainsFunc(report.Formats, func(got message.Format) bool {
			return got.Name == string(want.name) && got.Status == want.status
		}) {
			t.Fatalf("missing format %s with status %s", want.name, want.status)
		}
	}
	if report.Code != errcode.Unsupported || report.Rejected == nil || report.Rejected.Status != message.SendRejected || len(report.Rejected.PartResults) > 0 {
		t.Fatalf("rewritten chain was not rejected before dispatch: %+v", report)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "state.sqlite")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	var issued int
	if err := db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM button_token").Scan(&issued); err != nil || issued != 0 {
		t.Fatalf("issued buttons = %d, error = %v", issued, err)
	}
	stopTestCore(t, c)
}

// registryProbe 提供可独立编译的插件入口，启动后向适配器查询登记结果。
const registryProbe = `package plugin

import (
 "github.com/AlonaBot/AlonaBot/sdk/permission/request"

	"encoding/json"
    "errors"
	"net/http"

	example "example.com/devbot/adapter"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/button"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

type report struct {
	Mention, Combined, Rejected *message.SendResult
	Echo                        string
	Formats                     []message.Format
	Code                        errcode.Code
	Error                       string
}

func New() *sdk.Plugin {
	p := sdk.NewPlugin()
	reports := make(chan report, 1)
	submit := button.New[struct{}]("apply")
	p.OnButton(submit).Handle(func(*sdk.ButtonContext, struct{}) error { return nil })
	p.BeforeSend().ID("rewrite").Handle(func(_ *sdk.SendContext, _ string, chain message.Chain) (message.Chain, error) {
		if chain.Text() != "rewrite" {
			return nil, nil
		}
		return append(chain, message.Buttons([]message.Button{submit.Button("Apply", struct{}{})})), nil
	})
	p.Command("hello").Description("Probe the example adapter").Handle(func(c *sdk.CommandContext) (err error) {
		var r report
		defer func() {
			if err != nil {
				r.Error = err.Error()
			}
			reports <- r
		}()
		r.Mention, err = c.Send(message.Mention("user"))
		if err != nil {
			return err
		}
		r.Combined, err = c.Send(message.Chain{message.Text("pair"), message.ImageURL("https://example.com/image.jpg")})
		if err != nil {
			return err
		}
		client, err := c.AdapterFor(c.Session())
        if err != nil {
            return err
        }
        catalog, err := client.Discover()
        if err != nil {
            return err
        }
        echoAction, actionFound := catalog.Action("devloop.echo", 1)
        _, futureVersion := catalog.Action("devloop.echo", 2)
        card, cardFound := catalog.Message("devloop.image_card", 1)
        _, eventFound := catalog.Event("devloop.media_received")
        if client.AdapterID() != "devloop" || client.AccountID() == "" || !actionFound || futureVersion || echoAction.Status != message.SupportSupported || len(echoAction.ExampleJSON) == 0 || !cardFound || !card.Outbound || card.Inbound || !eventFound {
            return errors.New("unexpected live adapter discovery")
        }
        echo, err := example.CallEcho(client, example.EchoParams{Text:"typed echo"})
		if err != nil {
			return err
		}
		r.Echo = echo.Text
		desc, err := c.MessageFormats(c.Session())
		if err != nil {
			return err
		}
		r.Formats = desc.Formats
		r.Rejected, err = c.Send(message.Text("rewrite"))
		r.Code = errcode.Of(err)
		return nil
	})
	p.HTTP(http.MethodGet, "/registry-result").Permission(request.WebUI).Handle(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case result := <-reports:
			if err := json.NewEncoder(w).Encode(result); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		case <-r.Context().Done():
			return
		}
	}))
	return p
}
`
