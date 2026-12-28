package pluginkit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/build/generate"
)

// sdkProtocol 保存构建目标的协议主版本和必需能力。
type sdkProtocol struct {
	major    uint32
	required []manifest.Capability
}

// linkedSDKProtocol 从实际链接 SDK 的声明读取协议主版本和必需能力。
// 这里只检查声明和常量，不运行目标程序，也不为读取私有 sdkOffer 增加 SDK API。
func linkedSDKProtocol(ctx context.Context, options generate.Options, target string, http bool) (sdkProtocol, error) {
	// 1. 枚举目标 SDK 和依赖导出文件，按构建 overlay 解析 SDK 源文件。
	listed, err := targetGoCommand(ctx, options, "list", "-deps", "-export", "-trimpath", "-buildvcs=false", "-json", target)
	if err != nil {
		return sdkProtocol{}, err
	}

	exports := make(map[string]string)
	var sdkFiles, sessionFiles []*ast.File
	const sessionPath = sdkPath + "/internal/session"
	fset := token.NewFileSet()
	decoder := json.NewDecoder(bytes.NewReader(listed))
	for {
		var pkg struct {
			Dir, ImportPath, Export string
			GoFiles                 []string
		}
		if err := decoder.Decode(&pkg); err == io.EOF {
			break
		} else if err != nil {
			return sdkProtocol{}, fmt.Errorf("decode SDK protocol imports: %w", err)
		}
		exports[pkg.ImportPath] = pkg.Export
		if pkg.ImportPath != sdkPath && pkg.ImportPath != sessionPath {
			continue
		}

		for _, name := range pkg.GoFiles {
			file, err := parseBuildFile(fset, filepath.Join(pkg.Dir, name), options.SourceOverlay)
			if err != nil {
				return sdkProtocol{}, err
			}
			if pkg.ImportPath == sessionPath {
				sessionFiles = append(sessionFiles, file)
			} else {
				sdkFiles = append(sdkFiles, file)
			}
		}
	}
	if len(sdkFiles) == 0 {
		return sdkProtocol{}, fmt.Errorf("build target %q does not link the AlonaBot SDK", target)
	}
	checkPath, files := sdkPath, sdkFiles
	if len(sessionFiles) != 0 {
		checkPath, files = sessionPath, sessionFiles
	}

	// 2. 用同一平台的编译类型和依赖加载 SDK 声明，供静态求值。
	info := &types.Info{Types: make(map[ast.Expr]types.TypeAndValue)}
	config := types.Config{IgnoreFuncBodies: true, Sizes: types.SizesFor("gc", options.GOARCH), Importer: importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		return os.Open(exports[path])
	})}
	sdk, err := config.Check(checkPath, fset, files, info)
	if err != nil {
		return sdkProtocol{}, fmt.Errorf("check SDK protocol declarations: %w", err)
	}

	// 3. 读取 sdkOffer 的主版本和必需能力；HTTP 入口另从 SDK 和 wire 的声明追加 Listener 能力。
	var protocol sdkProtocol
	for _, file := range files {
		for _, declaration := range file.Decls {
			group, ok := declaration.(*ast.GenDecl)
			if !ok || group.Tok != token.VAR {
				continue
			}
			for _, spec := range group.Specs {
				value := spec.(*ast.ValueSpec)
				for index, name := range value.Names {
					if name.Name != "sdkOffer" {
						continue
					}
					if index >= len(value.Values) {
						return sdkProtocol{}, fmt.Errorf("SDK sdkOffer must be initialized with a static offer literal")
					}
					protocol, err = offerProtocol(value.Values[index], info)
					if err != nil {
						return sdkProtocol{}, err
					}
				}
			}
		}
	}
	if protocol.major == 0 {
		return sdkProtocol{}, fmt.Errorf("SDK sdkOffer declaration was not found")
	}

	if http {
		capability, err := httpCapability(sdk)
		if err != nil {
			return sdkProtocol{}, err
		}
		protocol.required = append(protocol.required, capability)
	}
	return protocol, nil
}

// httpCapability 从目标 SDK 读取 HTTP Listener 的常量名称与版本。
func httpCapability(sdk *types.Package) (manifest.Capability, error) {
	version, ok := sdk.Scope().Lookup("httpCapabilityVersion").(*types.Const)
	if !ok {
		return manifest.Capability{}, fmt.Errorf("SDK httpCapabilityVersion must be a positive uint32 constant")
	}
	number, ok := positiveUint32(version.Val())
	if !ok {
		return manifest.Capability{}, fmt.Errorf("SDK httpCapabilityVersion must be a positive uint32 constant")
	}

	for _, dependency := range sdk.Imports() {
		if dependency.Path() != modulePath+"/internal/shared/wire" {
			continue
		}
		name, ok := dependency.Scope().Lookup("CapabilityHTTPListener").(*types.Const)
		if ok && name.Val().Kind() == constant.String && constant.StringVal(name.Val()) != "" {
			return manifest.Capability{Name: constant.StringVal(name.Val()), Version: number}, nil
		}
		break
	}
	return manifest.Capability{}, fmt.Errorf("SDK wire.CapabilityHTTPListener must be a non-empty string constant")
}

// positiveUint32 只接受能精确表示为非零 uint32 的整数常量。
func positiveUint32(value constant.Value) (uint32, bool) {
	if value == nil || value.Kind() != constant.Int {
		return 0, false
	}
	number, ok := constant.Uint64Val(value)
	return uint32(number), ok && number != 0 && uint64(uint32(number)) == number
}

// offerProtocol 从 sdkOffer 的常量表达式读取主版本及必需能力。
func offerProtocol(offer ast.Expr, info *types.Info) (sdkProtocol, error) {
	literal, ok := offer.(*ast.CompositeLit)
	if !ok {
		return sdkProtocol{}, fmt.Errorf("SDK sdkOffer must be a static offer literal")
	}

	protocol := sdkProtocol{required: []manifest.Capability{}}
	for _, element := range literal.Elts {
		field, ok := element.(*ast.KeyValueExpr)
		if !ok {
			return sdkProtocol{}, fmt.Errorf("SDK sdkOffer must name its fields")
		}
		switch field.Key.(*ast.Ident).Name {
		case "Major":
			number, ok := positiveUint32(info.Types[field.Value].Value)
			if !ok {
				return sdkProtocol{}, fmt.Errorf("SDK sdkOffer.Major must be a positive uint32 constant")
			}
			protocol.major = number
		case "Required":
			capabilities, err := offerCapabilities(field.Value, info)
			if err != nil {
				return sdkProtocol{}, err
			}
			protocol.required = capabilities
		}
	}
	if protocol.major == 0 {
		return sdkProtocol{}, fmt.Errorf("SDK sdkOffer.Major declaration was not found")
	}
	return protocol, nil
}

// offerCapabilities 读取 sdkOffer.Required 的能力名称和版本常量。
func offerCapabilities(value ast.Expr, info *types.Info) ([]manifest.Capability, error) {
	list, ok := value.(*ast.CompositeLit)
	if !ok {
		return nil, fmt.Errorf("SDK sdkOffer.Required must be a static capability list")
	}

	capabilities := make([]manifest.Capability, 0, len(list.Elts))
	for _, item := range list.Elts {
		if pointer, ok := item.(*ast.UnaryExpr); ok {
			item = pointer.X
		}
		entry, ok := item.(*ast.CompositeLit)
		if !ok {
			return nil, fmt.Errorf("SDK required capability must be a static literal")
		}

		var capability manifest.Capability
		for _, element := range entry.Elts {
			field := element.(*ast.KeyValueExpr)
			value := info.Types[field.Value].Value
			if value == nil {
				return nil, fmt.Errorf("SDK required capability %s must be constant", field.Key)
			}
			switch field.Key.(*ast.Ident).Name {
			case "Name":
				capability.Name = constant.StringVal(value)
			case "Version":
				number, _ := constant.Uint64Val(value)
				capability.Version = uint32(number)
			}
		}

		capabilities = append(capabilities, capability)
	}
	return capabilities, nil
}
