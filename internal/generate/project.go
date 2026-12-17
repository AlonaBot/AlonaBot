package generate

import (
	"errors"
	"fmt"
	"go/types"
	"os"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
)

// projectFileName 指定组件清单的名称。生成入口和打包都读这份文件。
const projectFileName = componentresources.ManifestFile

// adapterPath 标识生成器认可的适配器构造器和入口接口所属的包。
const adapterPath = sdkPath + "/adapter"

// readProject 读取可选工程清单并记录组件角色，清单格式错误加入扫描诊断。
func (s *scan) readProject() error {
	raw, err := s.resourceFile(projectFileName)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read project manifest: %w", err)
	}
	project, err := manifest.ParseProject(raw)
	if err != nil {
		s.result.Diagnostics = append(s.result.Diagnostics, Diagnostic{projectFileName + ":1:1", err.Error()})
		return nil
	}
	s.projectManifest = raw
	s.adapterProject = project.Manifest.Role == manifest.RoleAdapter
	return nil
}

// checkAdapterType 检查 New 返回的类型是否实现 SDK 的 Adapter 接口。
// 建造者的类型定义在 SDK，不在当前工程。只找当前包的类型会漏掉它。
func (s *scan) checkAdapterType(importer *schemaImporter) error {
	// 1. 热开发允许 main 包直接调用建造者的 Run，由 Go 编译器校验该入口。
	entry, err := importer.Import(s.entry.ImportPath)
	if err != nil {
		return err
	}
	if !s.requireAdapterConstructor && entry.Name() == "main" {
		if _, ok := entry.Scope().Lookup("main").(*types.Func); ok {
			return nil
		}
	}

	// 2. 读取工程实际导入的 Adapter 接口。
	// 用 Start 返回的实例类型确定 I，再检查 New 的返回值是否实现该接口。
	contractPackage, err := importer.Import(adapterPath)
	if err != nil {
		return fmt.Errorf("import Adapter contract: %w", err)
	}
	adapterType := contractPackage.Scope().Lookup("Adapter").Type().(*types.Named)
	if adapterType.TypeParams().Len() != 1 {
		return fmt.Errorf("imported Adapter contract is not generic: upgrade the project SDK to use adapter.Adapter[I]")
	}
	implementsAdapter := func(t types.Type) bool {
		start := types.NewMethodSet(t).Lookup(nil, "Start")
		if start == nil {
			return false
		}
		signature := start.Obj().Type().(*types.Signature)
		if signature.Results().Len() != 2 {
			return false
		}
		instantiated, err := types.Instantiate(nil, adapterType, []types.Type{signature.Results().At(0).Type()}, true)
		if err != nil {
			return false
		}
		return types.Implements(t, instantiated.Underlying().(*types.Interface))
	}

	// 3. CLI 生成的引导只调用 New()，其他同样实现接口的类型不参与选择。
	constructor := entry.Scope().Lookup("New")
	if fn, ok := constructor.(*types.Func); ok {
		sig := fn.Signature()
		if sig.Recv() == nil && sig.Params().Len() == 0 && !sig.Variadic() && sig.TypeParams().Len() == 0 &&
			sig.Results().Len() == 1 && implementsAdapter(sig.Results().At(0).Type()) {
			return nil
		}
	}
	position := s.syntax[s.entry.ImportPath][0].Name.Pos()
	if constructor != nil {
		position = constructor.Pos()
	}
	s.diagnostic(position, "entry constructor must return an adapter.Adapter[I] implementation")
	return nil
}
