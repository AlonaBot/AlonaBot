package api

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestAPILayerBoundaries 锁定管理 API 层与 Core 领域服务之间的单向依赖边界：
// 1. internal/api/... 非测试代码禁止直接依赖 internal/core/state/... 或 modernc.org/sqlite；
// 2. internal/core/... 非测试代码除组合根 app/{api,assembly,http}.go 外禁止反向依赖 internal/api/...。
func TestAPILayerBoundaries(t *testing.T) {
	const (
		statePrefix  = "github.com/AlonaBot/AlonaBot/internal/core/state"
		sqlitePrefix = "modernc.org/sqlite"
		apiPrefix    = "github.com/AlonaBot/AlonaBot/internal/api"
	)

	internalRoot := filepath.Clean("..")
	apiRoot := filepath.Join(internalRoot, "api")
	coreRoot := filepath.Join(internalRoot, "core")
	allowedCoreToAPI := map[string]bool{
		filepath.ToSlash(filepath.Join("app", "api.go")):      true,
		filepath.ToSlash(filepath.Join("app", "assembly.go")): true,
		filepath.ToSlash(filepath.Join("app", "http.go")):     true,
	}

	var violations []string
	fset := token.NewFileSet()

	checkTree := func(root string, check func(rel, imp string)) {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			for _, spec := range file.Imports {
				imp, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					continue
				}
				check(rel, imp)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}

	checkTree(apiRoot, func(rel, imp string) {
		if imp == statePrefix || strings.HasPrefix(imp, statePrefix+"/") {
			violations = append(violations, "internal/api/"+rel+" imports forbidden state package "+imp)
		}
		if imp == sqlitePrefix || strings.HasPrefix(imp, sqlitePrefix+"/") {
			violations = append(violations, "internal/api/"+rel+" imports forbidden sqlite driver "+imp)
		}
	})

	checkTree(coreRoot, func(rel, imp string) {
		if allowedCoreToAPI[rel] {
			return
		}
		if imp == apiPrefix || strings.HasPrefix(imp, apiPrefix+"/") {
			violations = append(violations, "internal/core/"+rel+" reverse-imports API package "+imp)
		}
	})

	if len(violations) > 0 {
		t.Fatalf("API/Core layer boundary violations:\n%s", strings.Join(violations, "\n"))
	}
}
