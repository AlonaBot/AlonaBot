//go:build ignore

package main

import (
	"encoding/json"
	"fmt"
	"os"
)

// main 从生成器的 JSON 提取指定 Windows 场景入口及其依赖声明，供交叉 vet 使用。
func main() {
	if err := writeOverlaySource(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// writeOverlaySource 从标准输入解码源文件并把原生测试源码写到标准输出。
func writeOverlaySource(root string) error {
	var sources map[string]string
	if err := json.NewDecoder(os.Stdin).Decode(&sources); err != nil {
		return fmt.Errorf("decode windows scenario sources: %w", err)
	}

	generated, err := nativeHarness(sources, []string{"TestMain", root})
	if err != nil {
		return fmt.Errorf("generate windows scenario %s: %w", root, err)
	}

	if _, err := os.Stdout.Write(generated); err != nil {
		return fmt.Errorf("write windows scenario source: %w", err)
	}
	return nil
}
