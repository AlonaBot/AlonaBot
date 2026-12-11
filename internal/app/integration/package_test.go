package integration

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"debug/buildinfo"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/sdk"
)

// installedPlugin 按组件 ID 返回安装包夹具；同一测试二进制充当各组件的入口。
func installedPlugin(id string) (*sdk.Plugin, componentresources.Resources) {
	switch id {
	case remoteID:
		return remotePlugin(), noteResources()
	case sleeperID:
		resources := noteResources()
		resources.I18n = map[string][]byte{"zh-CN.json": []byte(`{"commands":{"nudge":{"description":"唤醒组件"}}}`)}
		return sleeperPlugin(), resources
	case ledgerID:
		return ledgerPlugin(), componentresources.Resources{ConfigSchema: []byte(ledgerSchema)}
	case originalAgentID, replacementAgentID:
		return agentPlugin(id), componentresources.Resources{ServiceSchemas: serviceSchemas()}
	default:
		panic("unknown component fixture " + id)
	}
}

// testBinary 缓存测试二进制及其构建信息，供各安装包共用。
var testBinary = sync.OnceValues(func() ([]byte, string) {
	binary, err := os.ReadFile(os.Args[0])
	if err != nil {
		panic(err)
	}
	info, err := buildinfo.ReadFile(os.Args[0])
	if err != nil {
		panic(err)
	}
	return binary, info.String()
})

// nativePackage 打包以测试二进制为入口的插件；lines 补充清单字段，并可指定角色和迁移方式。
func nativePackage(t *testing.T, id, version string, lines ...string) string {
	t.Helper()
	return writePackage(t, nativeFiles(id, version, lines...))
}

// nativeFiles 返回插件安装包的文件，供用例补充图标等资源。
func nativeFiles(id, version string, lines ...string) map[string][]byte {
	fields := []string{"manifest_version: 1", "os: " + runtime.GOOS, "arch: " + runtime.GOARCH, "entrypoint: bin/component",
		fmt.Sprintf("protocol_min_major: %d", validate.ProtocolMajor), fmt.Sprintf("protocol_max_major: %d", validate.ProtocolMajor),
		"required_capabilities: []"}
	if !slices.ContainsFunc(lines, func(line string) bool { return strings.HasPrefix(line, "migration_mode:") }) {
		fields = append(fields, "migration_mode: none", "prepare_effects: none")
	}
	if !slices.ContainsFunc(lines, func(line string) bool { return strings.HasPrefix(line, "role:") }) {
		fields = append(fields, "role: plugin")
	}
	binary, info := testBinary()
	files := map[string][]byte{"plugin.yaml": projectManifest(id, version, append(fields, lines...)...), "bin/component": binary, "build-info": []byte(info)}
	_, resources := installedPlugin(id)
	if resources.ConfigSchema != nil {
		files["plugin_config_schema.json"] = resources.ConfigSchema
	}
	for name, raw := range resources.I18n {
		files["i18n/"+name] = raw
	}
	return files
}

// writePackage 将文件写成安装归档并返回其路径。
func writePackage(t *testing.T, files map[string][]byte) string {
	t.Helper()
	var archive bytes.Buffer
	compressed, err := gzip.NewWriterLevel(&archive, gzip.NoCompression) // 归档只在本机使用，省去压缩测试二进制的时间。
	if err != nil {
		t.Fatal(err)
	}
	writer := tar.NewWriter(compressed)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		mode := int64(0o600)
		if strings.HasPrefix(name, "bin/") {
			mode = 0o700
		}
		if err := writer.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(files[name]))}); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "component.tar.gz")
	if err := os.WriteFile(path, archive.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// install 经管理 API 安装归档并启用组件。
func (b *bot) install(id, archive string) {
	b.t.Helper()
	b.admin(http.MethodPost, "/api/v2/packages/install", map[string]any{"Archive": archive, "Confirm": true}, http.StatusOK)
	b.packageAction("enable", id, nil)
}

// packageAction 对已安装组件执行管理动作，extra 补充动作参数。
func (b *bot) packageAction(action, id string, extra map[string]any) {
	b.t.Helper()
	body := map[string]any{"id": id, "confirm": true}
	maps.Copy(body, extra)
	b.admin(http.MethodPost, "/api/v2/packages/"+action, body, http.StatusOK)
}

// installed 是组件目录中测试关心的字段。
type installed struct {
	ID, Version, State, Active, RuntimeState string
	Enabled, Signed                          bool
}

// component 返回指定组件的目录状态。
func (b *bot) component(id string) installed {
	b.t.Helper()
	for _, entry := range read[[]installed](b, "/api/v2/packages") {
		if entry.ID == id {
			return entry
		}
	}
	b.t.Fatalf("component %s is not installed", id)
	return installed{}
}
