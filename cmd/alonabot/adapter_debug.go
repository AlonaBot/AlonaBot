package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"

	"github.com/AlonaBot/AlonaBot/sdk/debug"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/spf13/cobra"
)

// adapterDebugCommands 将实例调试、平台动作及命令菜单操作挂到管理命令。
func adapterDebugCommands(command, instance *cobra.Command, options *managementOptions, code *int) {
	// 1. 将实例列表挂到 instance；调试命令共用管理连接的 Host 与凭据。
	instance.AddCommand(&cobra.Command{Use: "list", Short: "List Adapter instances and runtime states", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return managementCall(cmd, code, options, http.MethodGet, "/api/v2/adapter/instances", nil)
	}})
	connect := func() (*debug.Client, error) {
		c, err := options.client(true)
		if err != nil {
			return nil, err
		}
		return &debug.Client{URL: c.base.String(), Host: c.host, Token: c.token}, nil
	}

	// 2. 登记操作发现命令，输出当前实例声明的操作或指定 Schema。
	command.AddCommand(&cobra.Command{Use: "actions <instance> [operation]", Short: "Discover live Adapter operations and schemas", Args: cobra.RangeArgs(1, 2), RunE: func(cmd *cobra.Command, args []string) error {
		*code = exitFailure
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
			return err
		}

		return json.NewEncoder(cmd.OutOrStdout()).Encode(operations)
	}})

	// 3. 登记操作调用命令，接受内联参数或参数文件。
	var params, file, to string
	var version uint32
	call := &cobra.Command{Use: "call [<instance>] <operation>", Short: "Call a live Adapter operation", RunE: func(cmd *cobra.Command, args []string) error {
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
		*code = exitFailure
		c, err := connect()
		if err != nil {
			return err
		}
		result, callErr := c.Invoke(cmd.Context(), request)
		if result.TraceID != "" {
			if err := json.NewEncoder(cmd.OutOrStdout()).Encode(result); err != nil {
				return errors.Join(callErr, err)
			}
		}
		return callErr
	}}

	call.Flags().Uint32Var(&version, "version", 1, "operation version")
	call.Flags().StringVar(&params, "params", "{}", "operation params JSON")
	call.Flags().StringVar(&file, "params-file", "", "file containing operation params JSON")
	call.Flags().StringVar(&to, "to", "", "session string, for example tg1:group:-100123#45")
	call.MarkFlagsMutuallyExclusive("params", "params-file")
	command.AddCommand(call)
}
