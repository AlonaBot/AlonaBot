// Package overrides 写入 Profile 指派和字段覆盖。
package overrides

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
	"github.com/spf13/cobra"
)

// Assign 通过实例 ID 或会话字符串写入指派，nil 表示撤销。
func Assign(cmd *cobra.Command, options *adminclient.Options, target string, id *string) error {
	if !strings.Contains(target, ":") {
		return options.Call(cmd, http.MethodPut, httpapi.Prefix+"/profiles/assignments/instances/"+url.PathEscape(target), struct {
			Profile *string `json:"profile"`
		}{id})
	}
	return options.Call(cmd, http.MethodPut, httpapi.Prefix+"/profiles/assignments/sessions", struct {
		Session string  `json:"session"`
		Profile *string `json:"profile"`
	}{target, id})
}

// Edit 修改配置文件所绑定的方案，仅在 default 未绑定方案时写入基础配置的 Pending。
func Edit(cmd *cobra.Command, options *adminclient.Options, profileID, pluginID, path string, value json.RawMessage) error {
	client, err := options.Connect(true)
	if err != nil {
		return err
	}
	plugins := httpapi.Prefix + "/profiles/" + url.PathEscape(profileID) + "/plugins"
	endpoint := plugins + "/" + url.PathEscape(pluginID)
	if profileID == profile.Default {
		presetID, err := defaultPreset(cmd, client, plugins, pluginID)
		if err != nil {
			return exit.Fail(err)
		}
		if presetID == "" {
			return pending(cmd, client, pluginID, path, value)
		}
		endpoint = httpapi.Prefix + "/plugins/" + url.PathEscape(pluginID) + "/presets/" + url.PathEscape(presetID)
	}
	return patchField(cmd, client, endpoint, struct {
		Overrides map[string]json.RawMessage `json:"overrides"`
	}{map[string]json.RawMessage{path: value}})
}

// defaultPreset 仅在目标组件明确返回空绑定时允许编辑基础配置。
func defaultPreset(cmd *cobra.Command, client *adminclient.Client, endpoint, pluginID string) (string, error) {
	raw, err := client.Request(cmd.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	var plugins []struct {
		PluginID string  `json:"plugin_id"`
		PresetID *string `json:"preset_id"`
	}
	if err := json.Unmarshal(raw, &plugins); err != nil {
		return "", err
	}
	for _, plugin := range plugins {
		if plugin.PluginID == pluginID && plugin.PresetID != nil {
			return *plugin.PresetID, nil
		}
	}
	return "", fmt.Errorf("missing preset binding for plugin %s in default profile", pluginID)
}

// pending 用基础配置的 Active 代次提交单字段 Merge Patch。
func pending(cmd *cobra.Command, client *adminclient.Client, pluginID, path string, value json.RawMessage) error {
	// 1. 读取组件 Active 代次及其 Schema，供后续校验与 Pending 请求共同使用。
	endpoint := httpapi.Prefix + "/plugins/" + url.PathEscape(pluginID) + "/config"
	raw, err := client.Request(cmd.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		return exit.Fail(err)
	}

	var current struct {
		ActiveGeneration string          `json:"active_generation"`
		Schema           json.RawMessage `json:"schema"`
	}
	if err := json.Unmarshal(raw, &current); err != nil {
		return exit.Fail(err)
	}

	// 2. 按 Active Schema 检查字段是否可覆盖，null 仅用于删除。
	schema, problems := configschema.Parse(current.Schema)
	if len(problems) != 0 {
		return exit.Fail(fmt.Errorf("invalid active config schema: %v", problems))
	}
	if !slices.Contains(schema.ProfilePaths(), path) {
		return exit.Fail(fmt.Errorf("profile validation failed at %s: field is not marked for profiles", path))
	}
	if strings.TrimSpace(string(value)) != "null" {
		if err := schema.ValidateProfileValue(path, value); err != nil {
			return exit.Fail(err)
		}
	}

	// 3. 按 object 路径构造 Merge Patch，以读取到的代次提交，沿用配置 API 的 Pending 与秘密字段处理。
	var patch any = value
	parts := strings.Split(path, ".")
	for i := len(parts) - 1; i >= 0; i-- {
		patch = map[string]any{parts[i]: patch}
	}
	return patchField(cmd, client, endpoint+"/pending", struct {
		BaseGeneration string `json:"base_generation"`
		Patch          any    `json:"patch"`
	}{current.ActiveGeneration, patch})
}

// patchField 沿用查询绑定时的连接与凭据，只输出写入响应。
func patchField(cmd *cobra.Command, client *adminclient.Client, endpoint string, body any) error {
	result, err := client.Request(cmd.Context(), http.MethodPatch, endpoint, body)
	if err != nil {
		return exit.Fail(err)
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(result))
	return exit.Fail(err)
}
