//go:build unix

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	contractmanifest "github.com/AlonaBot/AlonaBot/contracts/manifest"
)

// consoleAdapterID 标识本地控制台的适配器命名空间。
const consoleAdapterID = "console"

// TestDevelopmentConsole 通过真实 CLI 创建工程、输入命令，并核对临时实例与管理员未写入设置。
func TestDevelopmentConsole(t *testing.T) {
	project := developmentConsoleProject(t)
	dataDir := t.TempDir()
	c, input := startDevelopmentConsole(t, project, dataDir)
	if _, err := io.WriteString(input, "/hello\n"); err != nil {
		t.Fatal(err)
	}
	c.waitForWithin(`(?m)^stdout: Hello AlonaBot$`, developmentStartupTimeout)
	var configuration struct {
		Adapters map[string]struct {
			Instances map[string]json.RawMessage `json:"instances"`
		} `json:"adapters"`
		Admins []string `json:"admins"`
	}
	if err := json.Unmarshal(developmentRead(t, filepath.Join(dataDir, "core_config.json")), &configuration); err != nil {
		t.Fatal(err)
	}
	if len(configuration.Adapters[consoleAdapterID].Instances) != 0 {
		t.Fatalf("console instances persisted: %+v", configuration.Adapters)
	}
	for _, admin := range configuration.Admins {
		if admin == "console:local" {
			t.Fatalf("console admin persisted: %v", configuration.Admins)
		}
	}
	if err := c.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := c.wait(15 * time.Second); code != 0 {
		t.Fatalf("Core exit %d:\n%s", code, c.log())
	}
}

// developmentConsoleProject 准备从控制台发送消息的开发工程。
func developmentConsoleProject(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	project, err := os.MkdirTemp(root, "goal-179-console-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(project); err != nil {
			t.Error(err)
		}
	})
	command := exec.Command(filepath.Join(binDir, "alonabot"), "init", project, "--id", "alonabot-plugin-console-test")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("init: %v\n%s", err, output)
	}
	return project
}

// startDevelopmentConsole 复用 Core 的进程观察器，将 stdout 单独标记以核对真实终端回复。
func startDevelopmentConsole(t *testing.T, project, dataDir string, extra ...string) (*core, io.WriteCloser) {
	t.Helper()
	args := append([]string{"run", "--console", "--data-dir", dataDir, "--listen", "127.0.0.1:0"}, extra...)
	c := &core{t: t, cmd: exec.Command(filepath.Join(binDir, "alonabot"), args...), added: make(chan struct{}, 1), done: make(chan struct{})}
	c.cmd.Dir = project
	input, err := c.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := c.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := c.cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var readers sync.WaitGroup
	for prefix, stream := range map[string]io.Reader{"stdout: ": stdout, "": stderr} {
		readers.Go(func() {
			scanner := bufio.NewScanner(stream)
			for scanner.Scan() {
				c.mu.Lock()
				c.lines = append(c.lines, prefix+scanner.Text())
				c.mu.Unlock()
				select { // 通知合并，完整输出保存在 lines 中。
				case c.added <- struct{}{}:
				default:
				}
			}
			if err := scanner.Err(); err != nil {
				t.Error(err)
			}
		})
	}
	go func() {
		readers.Wait()
		_ = c.cmd.Wait()
		close(c.done)
	}()
	t.Cleanup(func() {
		_ = input.Close()
		_ = c.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-c.done:
		case <-time.After(15 * time.Second):
			_ = c.cmd.Process.Kill()
			<-c.done
		}
	})
	return c, input
}

// TestDevelopmentReload 首次贯通目录构建、真实插件/Adapter 进程与热部署；多列理由：现有生命周期测试仅覆盖安装进程。
func TestDevelopmentReload(t *testing.T) {
	plugin, adapter, dataDir := developmentFixture(t)
	c := startDevelopmentCore(t, dataDir, plugin, adapter, "--reload", "--args", "DEV_RELOAD_POLL=50ms")
	pluginPID := c.waitActivation("hello").PID
	adapterPID := c.waitActivation("loop").PID
	corePID := c.cmd.Process.Pid
	developmentReply(t, c, dataDir, "source:default")

	// 1. 源码成功替换只改变插件进程，编译失败保留刚才的可用版本。
	source := filepath.Join(plugin, "main.go")
	raw := developmentRead(t, source)
	developmentWrite(t, source, strings.ReplaceAll(string(raw), `"source:"`, `"changed:"`))
	developmentReply(t, c, dataDir, "changed:default")
	if c.waitActivation("hello").PID == pluginPID {
		t.Fatal("plugin PID did not change")
	}
	if c.waitActivation("loop").PID != adapterPID || c.cmd.Process.Pid != corePID {
		t.Fatal("unrelated process restarted")
	}
	developmentWrite(t, filepath.Join(plugin, "broken.go"), "package main\nfunc broken( {\n")
	c.waitFor(`(?s)development build failed.*broken.go`)
	developmentReply(t, c, dataDir, "changed:default")
	binaries := func() []string {
		paths, err := filepath.Glob(filepath.Join(dataDir, "dev", "bin", "run-*", "hello-*", "hello"))
		if err != nil {
			t.Fatal(err)
		}
		return paths
	}
	previous := c.waitActivation("hello").PID
	beforeRecovery := binaries()
	if err := os.Remove(filepath.Join(plugin, "broken.go")); err != nil {
		t.Fatal(err)
	}
	// 等待恢复构建，下一步的配置观察从稳定版本开始。
	deadline := time.Now().Add(20 * time.Second)
	for c.waitActivation("hello").PID == previous {
		if time.Now().After(deadline) {
			t.Fatalf("recovery build did not restart plugin:\n%s", c.log())
		}
		time.Sleep(20 * time.Millisecond)
	}
	developmentReply(t, c, dataDir, "changed:default")

	// 2. 只改配置保留二进制；Schema 的缺省值改动必须重新嵌入并启动。
	beforeConfig := binaries()
	binary := developmentNewBinary(t, beforeRecovery, beforeConfig)
	before := developmentRead(t, binary)
	info, err := os.Stat(binary)
	if err != nil {
		t.Fatal(err)
	}
	developmentWrite(t, filepath.Join(dataDir, "plugins", "hello", "config.json"), `{"text":"configured"}`)
	developmentReply(t, c, dataDir, "changed:configured")
	afterInfo, err := os.Stat(binary)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(beforeConfig, binaries()) || !bytes.Equal(before, developmentRead(t, binary)) || !info.ModTime().Equal(afterInfo.ModTime()) {
		t.Fatal("config-only change rebuilt executable")
	}
	developmentWrite(t, filepath.Join(dataDir, "plugins", "hello", "config.json"), `{}`)
	developmentReply(t, c, dataDir, "changed:default")
	developmentWrite(t, filepath.Join(plugin, "plugin_config_schema.json"), `{"text":{"type":"string","default":"schema"}}`)
	developmentReply(t, c, dataDir, "changed:schema")
	if bytes.Equal(before, developmentRead(t, developmentNewBinary(t, beforeConfig, binaries()))) {
		t.Fatal("schema change did not rebuild executable")
	}
	if c.waitActivation("loop").PID != adapterPID {
		t.Fatal("schema change restarted Adapter")
	}
	if err := c.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := c.wait(15 * time.Second); code != 0 {
		t.Fatalf("Core exit %d:\n%s", code, c.log())
	}
}

// developmentNewBinary 从两次产物列表中取得本轮唯一发布的可执行文件。
func developmentNewBinary(t *testing.T, previous, current []string) string {
	t.Helper()
	added := slices.DeleteFunc(slices.Clone(current), func(path string) bool { return slices.Contains(previous, path) })
	if len(added) != 1 {
		t.Fatalf("expected one new executable, got %v", added)
	}
	return added[0]
}

// developmentFixture 写入开发命令验收所用的最小组件源码与清单。
func developmentFixture(t *testing.T) (string, string, string) {
	t.Helper()
	repository, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	plugin, adapter, dataDir := t.TempDir(), t.TempDir(), t.TempDir()
	for _, project := range []struct {
		dir, id string
		role    contractmanifest.Role
		source  string
	}{
		{plugin, "hello", "plugin", developmentPluginSource},
		{adapter, "loop", "adapter", developmentAdapterSource},
	} {
		developmentWrite(t, filepath.Join(project.dir, "go.mod"), fmt.Sprintf("module example.com/%s\n\ngo 1.27.5\n\nrequire github.com/AlonaBot/AlonaBot v0.0.0\nreplace github.com/AlonaBot/AlonaBot => %s\n", project.id, filepath.ToSlash(repository)))
		manifest := fmt.Sprintf("id: %s\nname: Development\nversion: 0.1.0\nauthor: AlonaBot\nsource: github.com/AlonaBot/AlonaBot\nrole: %s\n", project.id, project.role)
		if project.role == contractmanifest.RoleAdapter {
			manifest += "adapter_id: loopback\n"
			developmentWrite(t, filepath.Join(project.dir, "adapter_config_schema.json"), `{"output":{"type":"string"}}`)
		}
		developmentWrite(t, filepath.Join(project.dir, "plugin.yaml"), manifest)
		developmentWrite(t, filepath.Join(project.dir, "main.go"), project.source)
		if project.role == contractmanifest.RolePlugin {
			developmentWrite(t, filepath.Join(project.dir, "plugin_config_schema.json"), `{"text":{"type":"string","default":"default"}}`)
		}
		command := exec.CommandContext(t.Context(), "go", "mod", "tidy")
		command.Dir = project.dir
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("tidy fixture: %v\n%s", err, output)
		}
	}
	developmentWrite(t, filepath.Join(dataDir, "core_config.json"), fmt.Sprintf(`{"listen":"127.0.0.1:0","adapters":{"loopback":{"instances":{"one":{"output":%q},"two":{"output":%q}}}}}`, filepath.Join(dataDir, "sent-one"), filepath.Join(dataDir, "sent-two")))
	return plugin, adapter, dataDir
}

// developmentWrite 将测试工程文件写入对应路径。
func developmentWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// developmentRead 读取指定的测试工程文件，失败时终止测试。
func developmentRead(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// developmentReply 等待开发组件在控制台输出预期应答。
func developmentReply(t *testing.T, c *core, dir, want string) {
	t.Helper()
	if err := os.Remove(filepath.Join(dir, "sent-one")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	token := strings.TrimSpace(string(developmentRead(t, filepath.Join(dir, "admin_token"))))
	deadline := time.Now().Add(20 * time.Second)
	for {
		request, err := http.NewRequest(http.MethodPost, "http://"+c.address()+"/plugins/loop/inject?instance=one", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Host = "127.0.0.1:7650"
		request.Header.Set("Authorization", "Bearer "+token)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		body, readErr := io.ReadAll(response.Body)
		closeErr := response.Body.Close()
		if readErr != nil || closeErr != nil {
			t.Fatalf("read injection response: %v %v", readErr, closeErr)
		}
		if response.StatusCode != http.StatusNoContent {
			t.Fatalf("inject: %d %s\n%s", response.StatusCode, body, c.log())
		}
		time.Sleep(20 * time.Millisecond)
		raw, err := os.ReadFile(filepath.Join(dir, "sent-one"))
		if err == nil && string(raw) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("reply = %q, want %q (read %v)\n%s", raw, want, err, c.log())
		}
	}
}

// developmentPluginSource 固定从源码启动的插件入口，不依赖预先安装的归档。
const developmentPluginSource = `package main
import (
 "github.com/AlonaBot/AlonaBot/sdk"
 "github.com/AlonaBot/AlonaBot/sdk/message"
)
func New() *sdk.Plugin {
 p := sdk.NewPlugin()
 p.Command("hello").Handle(func(c *sdk.CommandContext) (message.Content, error) { return message.Chain{message.Text("source:"+c.Config().String("text"))}, nil })
 return p
}
`

// developmentAdapterSource 固定从源码启动的适配器入口，供开发模式测试识别。
const developmentAdapterSource = `package loopback
import (
 "github.com/AlonaBot/AlonaBot/sdk/permission/request"

 "context"
 "encoding/json"
 "fmt"
 "net/http"
 "os"
 "sync"
 "sync/atomic"
 "time"
 "github.com/AlonaBot/AlonaBot/sdk/adapter"
 "github.com/AlonaBot/AlonaBot/sdk/errcode"
 "github.com/AlonaBot/AlonaBot/sdk/message"
 "github.com/AlonaBot/AlonaBot/sdk/web"
)
type Loopback struct { mu sync.Mutex; clients map[string]adapter.Core; sequence atomic.Uint64 }
func New() *Loopback { return &Loopback{clients: map[string]adapter.Core{}} }
func (a *Loopback) Registry()*adapter.Registry[*instance]{return adapter.NewRegistry[*instance]("loopback")}
// RegisterHTTP 登记向回环账号交付命令的私有路由。
func (a *Loopback) RegisterHTTP(routes web.Registrar) {
 routes.HTTP(http.MethodPost, "/inject").Permission(request.WebUI).Handle(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request) {
  id:=r.URL.Query().Get("instance"); a.mu.Lock(); core:=a.clients[id]; a.mu.Unlock()
  if core==nil { http.Error(w,"instance unavailable",http.StatusServiceUnavailable); return }
  number:=fmt.Sprint(a.sequence.Add(1))
  _,err:=core.Emit(r.Context(), &message.Event{ID:number,Type:"message.created",Source:message.SourceAdapter,OccurredAt:time.Now(),AdapterID:"loopback",AdapterInstanceID:id,AccountID:"bot-"+id,Session:message.SID(id,message.ChatPrivate,"chat",""),ChatType:message.ChatPrivate,Actor:&message.Actor{ExternalUserID:"user",AdapterInstanceID:id},Message:&message.PlatformMessage{PlatformMessageID:number,Chain:message.Chain{message.Text("/hello")}},Payload:&message.CreatedPayload{PlatformMessageID:number,Chain:message.Chain{message.Text("/hello")},ToMe:true}})
  if err!=nil { http.Error(w,err.Error(),http.StatusInternalServerError); return }; w.WriteHeader(http.StatusNoContent)
 }))
}
type instance struct { owner *Loopback; id, output string }
func (a *Loopback) Start(ctx *adapter.Context) (*instance,error) {
 var config struct { Output string }; if err:=json.Unmarshal(ctx.ConfigJSON,&config);err!=nil{return nil,err}
 a.mu.Lock(); a.clients[ctx.InstanceID]=ctx.Core; a.mu.Unlock()
 if err:=os.WriteFile(config.Output+".started",[]byte(fmt.Sprintf("%d",time.Now().UnixNano())),0600);err!=nil{return nil,err}
 return &instance{owner:a,id:ctx.InstanceID,output:config.Output},nil
}
func (i *instance) Account() adapter.Account {return adapter.Account{ID:"bot-"+i.id}}
func (i *instance) Stop(context.Context) error {i.owner.mu.Lock();delete(i.owner.clients,i.id);i.owner.mu.Unlock();return nil}
func (i *instance) SendText(_ context.Context,to string,segment message.TextSegment)(*message.SendResult,*errcode.Error){
 text:=segment.Text
 if err:=os.WriteFile(i.output,[]byte(text),0600);err!=nil{return nil,&errcode.Error{Code:errcode.Internal,Message:err.Error()}}
 return &message.SendResult{Status:message.SendAccepted,Session:to,PrimaryPlatformMessageID:"sent",PlatformMessageIDs:[]string{"sent"},PartResults:[]message.PartResult{{PartIndex:0,SegmentIndexes:[]uint32{0},Status:message.PartAccepted,PlatformMessageIDs:[]string{"sent"}}}},nil
}
`
