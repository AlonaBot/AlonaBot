package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"

	"github.com/AlonaBot/AlonaBot/internal/adminapi"
	"github.com/AlonaBot/AlonaBot/sdk/debug"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/spf13/cobra"
)

// newAdapterCommand 构造 Adapter 实例管理与调试命名空间命令。
func newAdapterCommand() *cobra.Command {
	// 1. 在 Adapter 父命令绑定公共管理连接参数。
	options := &managementOptions{}
	adapter := &cobra.Command{
		Use:     "adapter",
		Short:   "Manage Adapter instance configuration and debug operations",
		GroupID: groupManagement,
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	options.bindPersistent(adapter)

	// 2. 登记实例查询、创建与生命周期操作。
	instance := &cobra.Command{
		Use:   "instance",
		Short: "List, create or manage Adapter instances",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	instance.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List Adapter instances and runtime states",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return options.call(cmd, http.MethodGet, adminapi.Prefix+"/instances", nil)
		},
	})

	var configFile string
	var confirmInstance bool
	create := &cobra.Command{Use: "create <adapter-package-id> <instance-id>", Short: "Save an Adapter instance configuration", Args: cobra.ExactArgs(2)}
	create.Flags().StringVar(&configFile, "config", "", "file containing the instance JSON configuration (default: {})")
	create.Flags().BoolVar(&confirmInstance, "yes", false, "confirm discarding instances owned by the previous Adapter component")
	create.RunE = func(cmd *cobra.Command, args []string) error {
		config := json.RawMessage("{}")
		if configFile != "" {
			raw, err := os.ReadFile(configFile)
			if err != nil {
				return fmt.Errorf("read instance config: %w", err)
			}
			config = raw
		}
		if !json.Valid(config) {
			return errors.New("instance config must contain valid JSON")
		}
		return options.call(cmd, http.MethodPost, adminapi.Prefix+"/instances", struct {
			PackageID  string          `json:"package_id"`
			InstanceID string          `json:"instance_id"`
			Config     json.RawMessage `json:"config"`
			Confirm    bool            `json:"confirm"`
		}{args[0], args[1], config, confirmInstance})
	}
	instance.AddCommand(create)

	for _, action := range []string{"delete", "start", "stop"} {
		command := &cobra.Command{
			Use:   action + " <instance-id>",
			Short: "Manage an Adapter instance",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				path := adminapi.Prefix + "/instances/" + url.PathEscape(args[0])
				if action == "delete" {
					return options.call(cmd, http.MethodDelete, path, nil)
				}
				return options.call(cmd, http.MethodPost, path+"/"+action, nil)
			},
		}
		instance.AddCommand(command)
	}

	// 3. 追加 Adapter 调试命令并挂载实例子命令组。
	connect := func() (*debug.Client, error) {
		c, err := options.client(true)
		if err != nil {
			return nil, err
		}
		return &debug.Client{URL: c.base.String(), Host: c.host, Token: c.token}, nil
	}

	adapter.AddCommand(&cobra.Command{
		Use:   "actions <instance> [operation]",
		Short: "Discover live Adapter operations and schemas",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			name := ""
			if len(args) > 1 {
				name = args[1]
			}
			operations, err := c.Operations(cmd.Context(), args[0], name)
			if err != nil {
				return fail(err)
			}
			return fail(json.NewEncoder(cmd.OutOrStdout()).Encode(operations))
		},
	})

	var params, file, to string
	var version uint32
	call := &cobra.Command{
		Use:   "call [<instance>] <operation>",
		Short: "Call a live Adapter operation",
		RunE: func(cmd *cobra.Command, args []string) error {
			// 1. 先核对调用写法与会话格式，再读取操作参数。
			request := debug.Call{Version: version}
			hasTarget := cmd.Flags().Changed("to")
			switch {
			case len(args) == 1 && hasTarget:
				if _, _, _, _, err := message.ParseSID(to); err != nil {
					return fmt.Errorf("invalid --to: %w", err)
				}
				request.Name, request.To = args[0], to
			case len(args) == 2 && !hasTarget:
				request.Instance, request.Name = args[0], args[1]
			default:
				return errors.New("use adapter call <operation> --to '<sid>' for a session or adapter call <instance> <operation> for an account")
			}

			raw := json.RawMessage(params)
			if file != "" {
				data, err := os.ReadFile(file)
				if err != nil {
					return fmt.Errorf("read params file: %w", err)
				}
				raw = data
			}
			if !json.Valid(raw) {
				return errors.New("params must contain one JSON value")
			}
			request.Params = raw

			// 2. 建立管理连接并调用操作；结果带 Trace ID 时保留回执，包括部分成功。
			c, err := connect()
			if err != nil {
				return err
			}
			result, callErr := c.Invoke(cmd.Context(), request)
			if result.TraceID != "" {
				if err := json.NewEncoder(cmd.OutOrStdout()).Encode(result); err != nil {
					return fail(errors.Join(callErr, err))
				}
			}
			return fail(callErr)
		},
	}
	call.Flags().Uint32Var(&version, "version", 1, "operation version")
	call.Flags().StringVar(&params, "params", "{}", "operation params JSON")
	call.Flags().StringVar(&file, "params-file", "", "file containing operation params JSON")
	call.Flags().StringVar(&to, "to", "", "session string, for example tg1:group:-100123#45")
	call.MarkFlagsMutuallyExclusive("params", "params-file")

	adapter.AddCommand(call, instance)
	return adapter
}
