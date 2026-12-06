package generate

import (
	"strings"
	"testing"
)

// TestCheckExportToolchain 校验补丁版本差异触发重新安装提示，并允许相同版本。
func TestCheckExportToolchain(t *testing.T) {
	const cli, project = "go1.27.1", "go1.27.3"
	err := checkExportToolchain(cli, project)
	if err == nil || !strings.Contains(err.Error(), cli) || !strings.Contains(err.Error(), "reinstall alonabot with "+project) {
		t.Fatalf("checkExportToolchain(%q, %q) = %v", cli, project, err)
	}

	if err := checkExportToolchain(project, project); err != nil {
		t.Fatal(err)
	}
}
