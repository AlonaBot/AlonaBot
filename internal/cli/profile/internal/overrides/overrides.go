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
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/spf13/cobra"
)

// Assign 通过实例 ID 或会话字符串写入指派，nil 表示撤销。
func Assign(cmd *cobra.Command, options *adminclient.Options, target string, id *string) error {
	if !strings.Contains(target, ":") {
		return options.Call(cmd, http.MethodPut, adminapi.Prefix+"/profiles/assignments/instances/"+url.PathEscape(target), struct {
			Profile *string `json:"profile"`
		}{id})
	}
	return options.Call(cmd, http.MethodPut, adminapi.Prefix+"/profiles/assignments/sessions", struct {
		Session string  `json:"session"`
		Profile *string `json:"profile"`
	}{target, id})
}

// Edit 在默认配置中写入 Pending，其余配置写入 Profile 覆盖。
func Edit(cmd *cobra.Command, options *adminclient.Options, profileID, pluginID, path string, value json.RawMessage) error {
	const defaultProfileID = "default"
	if profileID == defaultProfileID {
		return pending(cmd, options, pluginID, path, value)
	}
	return options.Call(cmd, http.MethodPatch, adminapi.Prefix+"/profiles/"+url.PathEscape(profileID)+"/plugins/"+url.PathEscape(pluginID), struct {
		Overrides map[string]json.RawMessage `json:"overrides"`
	}{map[string]json.RawMessage{path: value}})
}

// pending 读取待生效覆盖，更新一个字段后提交完整覆盖。
func pending(cmd *cobra.Command, options *adminclient.Options, pluginID, path string, value json.RawMessage) error {
	// 1. 读取组件 Active 代次及其 Schema，供后续校验与 Pending 请求共同使用。
	client, err := options.Connect(true)
	if err != nil {
		return err
	}
	endpoint := adminapi.Prefix + "/plugins/" + url.PathEscape(pluginID) + "/config"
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
	result, err := client.Request(cmd.Context(), http.MethodPatch, endpoint+"/pending", struct {
		BaseGeneration string `json:"base_generation"`
		Patch          any    `json:"patch"`
	}{current.ActiveGeneration, patch})
	if err != nil {
		return exit.Fail(err)
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(result))
	return exit.Fail(err)
}
