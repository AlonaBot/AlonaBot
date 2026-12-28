// Package create 定义 `alonabot adapter instance create` 命令。
package create

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/adminclient"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
	"github.com/spf13/cobra"
)

// New 构造 adapter instance create 命令并绑定参数。
func New(options *adminclient.Options) *cobra.Command {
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
		return options.Call(cmd, http.MethodPost, httpapi.Prefix+"/instances", httpapi.CreateInstance{
			PackageID: args[0], InstanceID: args[1], Config: config, Confirm: confirmInstance,
		})
	}
	return create
}
