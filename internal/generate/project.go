package generate

import (
	"errors"
	"fmt"
	"go/types"
	"os"
	"path/filepath"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
)

const projectFileName = componentresources.ManifestFile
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

// checkAdapterType 按实际导入的泛型 Adapter 契约检查入口类型与构造器，并记录唯一实现。
// 旧 SDK 返回升级错误；值与指针的方法集共享同一具名候选，实例参数允许接口类型。
func (s *scan) checkAdapterType(importer *schemaImporter) error {
	// 1. 从作者工程的依赖读取契约，实例化前核对其类型参数数量。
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

	// 2. 核对可选 New 构造器，其返回类型必须兑现实际契约。
	entry, err := importer.Import(s.entry.ImportPath)
	if err != nil {
		return err
	}
	if s.requireAdapterConstructor {
		constructor := entry.Scope().Lookup("New")
		fn, valid := constructor.(*types.Func)
		if valid {
			sig := fn.Signature()
			valid = sig.Recv() == nil && sig.Params().Len() == 0 && !sig.Variadic() && sig.TypeParams().Len() == 0 && sig.Results().Len() == 1
			if valid {
				valid = implementsAdapter(sig.Results().At(0).Type())
			}
		}
		if !valid {
			position := s.syntax[s.entry.ImportPath][0].Name.Pos()
			if constructor != nil {
				position = constructor.Pos()
			}
			s.diagnostic(position, "entry constructor must return an adapter.Adapter[I] implementation")
		}
	}

	// 3. 在入口包收集具名实现，唯一候选供生成代码绑定资源。
	var candidates []declaration
	for _, name := range entry.Scope().Names() {
		object, ok := entry.Scope().Lookup(name).(*types.TypeName)
		if !ok || object.IsAlias() {
			continue
		}
		named, ok := object.Type().(*types.Named)
		if !ok || named.TypeParams().Len() != 0 {
			continue
		}
		if _, abstract := named.Underlying().(*types.Interface); abstract {
			continue
		}
		if implementsAdapter(named) || implementsAdapter(types.NewPointer(named)) {
			candidates = append(candidates, declaration{name, object.Pos(), s.entry.ImportPath})
		}
	}
	if len(candidates) != 1 {
		var positions []string
		for _, candidate := range candidates {
			positions = append(positions, s.position(candidate.pos))
		}
		files := s.entry.GoFiles
		if len(files) == 0 {
			files = s.entry.CgoFiles
		}
		position := filepath.ToSlash(files[0]) + ":1:1"
		if len(positions) > 0 {
			position = positions[0]
		}
		message := fmt.Sprintf("expected exactly one concrete Adapter type, found %d", len(candidates))
		if len(positions) > 0 {
			message += " at " + strings.Join(positions, ", ")
		}
		s.result.Diagnostics = append(s.result.Diagnostics, Diagnostic{position, message})
		return nil
	}
	s.adapterRoot = candidates[0]
	s.result.AdapterType = s.adapterRoot.pkg + "." + s.adapterRoot.name

	return nil
}
