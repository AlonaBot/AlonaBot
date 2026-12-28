// Package call 定义 `alonabot adapter call` 命令。
package call

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/sdk/debug"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/spf13/cobra"
)

// New 构造 adapter call 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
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
			c, err := options.Debug()
			if err != nil {
				return err
			}
			result, callErr := c.Invoke(cmd.Context(), request)
			if result.TraceID != "" {
				if err := json.NewEncoder(cmd.OutOrStdout()).Encode(result); err != nil {
					return exit.Fail(errors.Join(callErr, err))
				}
			}
			return exit.Fail(callErr)
		},
	}
	call.Flags().Uint32Var(&version, "version", 1, "operation version")
	call.Flags().StringVar(&params, "params", "{}", "operation params JSON")
	call.Flags().StringVar(&file, "params-file", "", "file containing operation params JSON")
	call.Flags().StringVar(&to, "to", "", "session string, for example tg1:group:-100123#45")
	call.MarkFlagsMutuallyExclusive("params", "params-file")
	return call
}
