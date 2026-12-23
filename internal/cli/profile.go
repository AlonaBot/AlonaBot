package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/internal/adminapi"
	"github.com/spf13/cobra"
)

const (
	defaultProfileID    = "default"
	defaultProfileColor = "teal"
)

// newProfileCommand 构造 Profile 管理和待生效覆盖的命名空间命令。
func newProfileCommand() *cobra.Command {
	options := &managementOptions{}
	command := &cobra.Command{
		Use:     "profile",
		Short:   "Manage conversation profiles",
		GroupID: groupManagement,
		Args:    cobra.NoArgs,
	}
	options.bindPersistent(command)

	list := func(cmd *cobra.Command, _ []string) error {
		return options.call(cmd, http.MethodGet, adminapi.Prefix+"/profiles", nil)
	}
	command.RunE = list
	command.AddCommand(&cobra.Command{Use: "list", Short: "List profiles and session counts", Args: cobra.NoArgs, RunE: list})

	var from string
	create := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return options.call(cmd, http.MethodPost, adminapi.Prefix+"/profiles", struct {
				Name     string `json:"name"`
				Color    string `json:"color"`
				CopyFrom string `json:"copy_from,omitempty"`
			}{args[0], defaultProfileColor, from})
		},
	}
	create.Flags().StringVar(&from, "from", "", "profile ID to copy")
	command.AddCommand(create)

	command.AddCommand(&cobra.Command{
		Use:   "rename <id> <name>",
		Short: "Rename a profile",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return options.call(cmd, http.MethodPatch, adminapi.Prefix+"/profiles/"+url.PathEscape(args[0]), struct {
				Name string `json:"name"`
			}{args[1]})
		},
	})

	command.AddCommand(&cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return options.call(cmd, http.MethodDelete, adminapi.Prefix+"/profiles/"+url.PathEscape(args[0]), nil)
		},
	})

	for _, assign := range []bool{true, false} {
		use, short := "unassign <instance-or-sid>", "Remove a profile assignment"
		argsSpec := cobra.ExactArgs(1)
		if assign {
			use, short = "assign <id> <instance-or-sid>", "Assign a profile to an instance or session"
			argsSpec = cobra.ExactArgs(2)
		}
		command.AddCommand(&cobra.Command{
			Use:   use,
			Short: short,
			Args:  argsSpec,
			RunE: func(cmd *cobra.Command, args []string) error {
				var id *string
				if assign {
					id = &args[0]
					args = args[1:]
				}

				target := args[0]
				if !strings.Contains(target, ":") {
					return options.call(cmd, http.MethodPut, adminapi.Prefix+"/profiles/assignments/instances/"+url.PathEscape(target), struct {
						Profile *string `json:"profile"`
					}{id})
				}
				return options.call(cmd, http.MethodPut, adminapi.Prefix+"/profiles/assignments/sessions", struct {
					Session string  `json:"session"`
					Profile *string `json:"profile"`
				}{target, id})
			},
		})
	}

	for _, unset := range []bool{false, true} {
		use, short := "set <id> <plugin-id> <field-path> <json-value>", "Set a profile field override"
		argsSpec := cobra.ExactArgs(4)
		if unset {
			use, short = "unset <id> <plugin-id> <field-path>", "Remove a profile field override"
			argsSpec = cobra.ExactArgs(3)
		}
		command.AddCommand(&cobra.Command{
			Use:   use,
			Short: short,
			Args:  argsSpec,
			RunE: func(cmd *cobra.Command, args []string) error {
				value := json.RawMessage("null")
				if !unset {
					value = json.RawMessage(args[3])
					if !json.Valid(value) {
						return errors.New("field value must contain one valid JSON value")
					}
				}

				if args[0] == defaultProfileID {
					return profilePending(cmd, options, args[1], args[2], value)
				}
				return options.call(cmd, http.MethodPatch, adminapi.Prefix+"/profiles/"+url.PathEscape(args[0])+"/plugins/"+url.PathEscape(args[1]), struct {
					Overrides map[string]json.RawMessage `json:"overrides"`
				}{map[string]json.RawMessage{args[2]: value}})
			},
		})
	}
	return command
}

// profilePending 读取待生效覆盖，更新一个字段后提交完整覆盖。
func profilePending(cmd *cobra.Command, options *managementOptions, pluginID, path string, value json.RawMessage) error {
	// 1. 读取组件 Active 代次及其 Schema，供后续校验与 Pending 请求共同使用。
	client, err := options.client(true)
	if err != nil {
		return err
	}
	endpoint := adminapi.Prefix + "/plugins/" + url.PathEscape(pluginID) + "/config"
	raw, err := client.request(cmd.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		return fail(err)
	}

	var current struct {
		ActiveGeneration string          `json:"active_generation"`
		Schema           json.RawMessage `json:"schema"`
	}
	if err := json.Unmarshal(raw, &current); err != nil {
		return fail(err)
	}

	// 2. 按 Active Schema 检查字段是否可覆盖，null 仅用于删除。
	schema, problems := configschema.Parse(current.Schema)
	if len(problems) != 0 {
		return fail(fmt.Errorf("invalid active config schema: %v", problems))
	}
	if !slices.Contains(schema.ProfilePaths(), path) {
		return fail(fmt.Errorf("profile validation failed at %s: field is not marked for profiles", path))
	}
	if strings.TrimSpace(string(value)) != "null" {
		if err := schema.ValidateProfileValue(path, value); err != nil {
			return fail(err)
		}
	}

	// 3. 按 object 路径构造 Merge Patch，以读取到的代次提交，沿用配置 API 的 Pending 与秘密字段处理。
	var patch any = value
	parts := strings.Split(path, ".")
	for i := len(parts) - 1; i >= 0; i-- {
		patch = map[string]any{parts[i]: patch}
	}
	result, err := client.request(cmd.Context(), http.MethodPatch, endpoint+"/pending", struct {
		BaseGeneration string `json:"base_generation"`
		Patch          any    `json:"patch"`
	}{current.ActiveGeneration, patch})
	if err != nil {
		return fail(err)
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(result))
	return fail(err)
}
