package pluginkit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/build/generate"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
)

// TestAppFilesRejectLinks 验证库应用拒绝把链接指向的工程外文件编入宿主。
func TestAppFilesRejectLinks(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "index.html"), []byte("private"), fileMode); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"web", "assets/private"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "assets"), privateMode); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(dir, name)); err != nil {
				t.Skipf("create symbolic link: %v", err)
			}
			result := &generate.Result{Binding: &componentresources.Binding{Resources: componentresources.Resources{Assets: os.DirFS(filepath.Join(dir, "assets"))}}}
			if name == "web" {
				result.Pages = &manifest.Pages{Dir: "web", Items: []manifest.Page{{Entry: "index.html"}}}
			}
			overlay := generate.Overlay{}
			_, err := stageAppFiles(dir, t.TempDir(), t.TempDir(), 0, result, overlay)
			if err == nil || !strings.Contains(err.Error(), name) || len(overlay) != 0 {
				t.Fatalf("stage link %q: %v, overlay %v", name, err, overlay)
			}
		})
	}
}
