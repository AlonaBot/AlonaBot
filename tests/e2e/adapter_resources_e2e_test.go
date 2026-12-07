//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// TestAdapterResourcesAcrossProcesses 验证原生扩展资源经真实 Core、Adapter 和插件完成授权与读取。
func TestAdapterResourcesAcrossProcesses(t *testing.T) {
	// 1. 原样示例 Adapter 声明媒体格式、媒体事件及平台读取能力。
	plugin, adapter, dir := prepareDevbotExample(t)
	developmentWrite(t, filepath.Join(plugin, "plugin.go"), resourceProbe)
	c := startDevelopmentCore(t, dir, plugin, adapter)
	c.waitActivation("alonabot-plugin-devbot")
	c.waitActivation("alonabot-adapter-devbot")
	devbotAdapterSession(t, c)

	// 2. 真实平台输入先登记对象，插件通过逐 Session 授权的令牌读取内容并类型化回复。
	content := []byte("native extension media")
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+c.address()+"/plugins/alonabot-adapter-devbot/inject-media?instance=one&title=card", bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	request.Host = "127.0.0.1:7650"
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(developmentRead(t, filepath.Join(dir, "admin_token")))))
	request.Header.Set("Content-Type", "image/png")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, readErr := io.ReadAll(response.Body)
	closeErr := response.Body.Close()
	if readErr != nil || closeErr != nil || response.StatusCode != http.StatusNoContent {
		t.Fatalf("inject media: %d %s %v %v\n%s", response.StatusCode, body, readErr, closeErr, c.log())
	}
	_, status, body := devbotRequest(t, c, dir, http.MethodGet, "/plugins/alonabot-plugin-devbot/resource-result")
	var report struct {
		Text, Token, Error string
		Result             *message.SendResult
	}
	if status != http.StatusOK || json.Unmarshal(body, &report) != nil || report.Error != "" || report.Text != string(content) || report.Token == "" {
		t.Fatalf("resource result: %d %s\n%s", status, body, c.log())
	}
	if report.Result == nil || report.Result.Status != message.SendAccepted || len(report.Result.PartResults) != 1 {
		t.Fatalf("resource send result: %+v", report.Result)
	}

	// 3. 同实例租约解析为平台文件，Adapter 看到定义原生 JSON 及 Core 填写的可信 MIME。
	var card struct {
		Title string              `json:"title"`
		Image message.MediaSource `json:"image"`
	}
	raw := developmentRead(t, filepath.Join(dir, "sent-one"))
	if err := json.Unmarshal(raw, &card); err != nil {
		t.Fatalf("native card: %v %s", err, raw)
	}
	if card.Title != "card" || card.Image.PlatformFile == "" || card.Image.PlatformFile == report.Token || card.Image.Incoming != nil || card.Image.MediaRef != "" || card.Image.MIME != "image/png" {
		t.Fatalf("resolved native payload: %s", raw)
	}
	if bytes.Contains(raw, []byte("$alonabot_resource")) {
		t.Fatalf("wrapped native payload: %s", raw)
	}
	stopTestCore(t, c)
}

const resourceProbe = `package plugin

import (
 "encoding/json"
 "io"
 "net/http"

 example "example.com/devbot/adapter"
 "github.com/AlonaBot/AlonaBot/sdk"
 "github.com/AlonaBot/AlonaBot/sdk/media"
 "github.com/AlonaBot/AlonaBot/sdk/message"
 "github.com/AlonaBot/AlonaBot/sdk/web"
)

type resourceReport struct{Text,Token,Error string;Result *message.SendResult}

func New()*sdk.Plugin{
 p:=sdk.NewPlugin()
 p.Command("hello").Description("Probe native media resources").Handle(func(*sdk.CommandContext)error{return nil})
 reports:=make(chan resourceReport,1)
 p.On(example.MediaReceived.Subscription()).Handle(func(c *sdk.EventContext,payload *example.MediaCard)(err error){
  var report resourceReport
  defer func(){if err!=nil{report.Error=err.Error()};reports<-report}()
  report.Token=payload.Image.Incoming.Token
  reader,err:=media.Open(c,payload.Image);if err!=nil{return err}
  content,readErr:=io.ReadAll(reader);closeErr:=reader.Close()
  if readErr!=nil{return readErr};if closeErr!=nil{return closeErr}
  report.Text=string(content)
  report.Result,err=c.Send(example.ImageCard.Segment(*payload))
  return err
 })
 web.Register(p, web.Route{Method: http.MethodGet, Path: "/resource-result", Handler: http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  select{case result:=<-reports:if err:=json.NewEncoder(w).Encode(result);err!=nil{http.Error(w,err.Error(),http.StatusInternalServerError)};case <-r.Context().Done():return}
 })})
 return p
}
`
