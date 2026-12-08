package generate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/token"
	"go/types"
	"go/version"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/jsonschema-go/jsonschema"
)

// schemaImporter 对扫描包、SDK 声明所在包及回引它们的包检查源码，其他包读取导出数据。
type schemaImporter struct {
	scan     *scan
	compiled types.Importer
	sizes    types.Sizes
	checked  map[string]*types.Package
	info     *types.Info
}

// Import 返回同一构建视图中的包；检查过的源码包缓存于 i.checked，失败不写入缓存。
func (i *schemaImporter) Import(path string) (*types.Package, error) {
	if pkg := i.checked[path]; pkg != nil {
		return pkg, nil
	}
	syntax, local := i.scan.syntax[path]
	if !local {
		return i.compiled.Import(path)
	}
	options := &types.Config{
		Importer: i, Sizes: i.sizes,
		Error: func(err error) {
			problem := err.(types.Error)
			i.scan.diagnostic(problem.Pos, problem.Msg)
		},
	}
	pkg, err := options.Check(path, i.scan.files, syntax, i.info)
	if err != nil {
		return nil, err
	}
	i.checked[path] = pkg
	return pkg, nil
}

// schemaImporter 加载依赖的导出数据，并把 SDK 包装链的源码加入 s.syntax。
func (s *scan) schemaImporter(ctx context.Context, toolchain Toolchain, list *exec.Cmd) (*schemaImporter, error) {
	toolchain.Go = list.Path
	if len(toolchain.Env) == 0 {
		toolchain.Stderr = nil // 保留开发命令仅在错误中返回此阶段诊断的行为。
	}

	// 1. 在相同 GOOS/GOARCH、tags 与 overlay 下取得依赖构建视图。
	external := map[string]bool{"encoding": true, "encoding/json": true}
	if s.adapterProject {
		external[adapterPath] = true
	}
	for _, files := range s.syntax {
		for _, file := range files {
			for _, spec := range file.Imports {
				path, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					continue // 语法诊断已由 readFile 保留。
				}
				if _, local := s.syntax[path]; !local {
					external[path] = true
				}
			}
		}
	}
	var paths []string
	for path := range external {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	args := append(slices.Clone(list.Args[1:len(list.Args)-1]), "-export", "-compiled")
	args = append(args, paths...)
	var stderr bytes.Buffer
	command := toolchain.Command(ctx, list.Dir, &stderr, args...)
	command.Env = list.Env
	output, err := toolchain.Output(ctx, command, &stderr)
	if err != nil {
		return nil, fmt.Errorf("go list schema imports: %w\n%s", err, stderr.String())
	}
	exports := make(map[string]string)
	var goRoot string
	decoder := json.NewDecoder(bytes.NewReader(output))
	for {
		var pkg listedPackage
		if err := decoder.Decode(&pkg); err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("decode schema imports: %w", err)
		}
		exports[pkg.ImportPath] = pkg.Export
		if pkg.ImportPath == "encoding/json" {
			goRoot = pkg.Root
		}
		if _, source := s.syntax[pkg.ImportPath]; source {
			continue
		}
		// go list -deps 按依赖优先输出；回引源码包的整条链共用同一份类型身份。
		if !slices.ContainsFunc(pkg.Imports, func(path string) bool {
			switch path {
			case sdkPath, rpcPath, taskPath, webPath:
				return true
			default:
				_, source := s.syntax[path]
				return source
			}
		}) {
			continue
		}
		for _, name := range pkg.CompiledGoFiles {
			path := name
			if !filepath.IsAbs(path) {
				path = filepath.Join(pkg.Dir, path)
			}
			file, err := s.parseFile(path)
			if err != nil {
				return nil, err
			}
			s.syntax[pkg.ImportPath] = append(s.syntax[pkg.ImportPath], file)
		}
	}

	// 2. 在读取导出数据前核对实际编译它的工具链；go list 可能按项目或依赖的版本要求切换 Go。
	goBinary := "go"
	if runtime.GOOS == "windows" {
		goBinary += ".exe"
	}
	toolchain.Go = filepath.Join(goRoot, "bin", goBinary)
	stderr.Reset()
	command = toolchain.Command(ctx, list.Dir, &stderr, "env", "-json", "GOARCH", "GOVERSION")
	command.Env = append(slices.Clone(list.Env), "GOTOOLCHAIN=local", "GOROOT="+goRoot)
	output, err = toolchain.Output(ctx, command, &stderr)
	if err != nil {
		return nil, fmt.Errorf("go env GOARCH GOVERSION: %w\n%s%s", err, output, stderr.String())
	}
	var env struct{ GOARCH, GOVERSION string }
	if err := json.Unmarshal(output, &env); err != nil {
		return nil, fmt.Errorf("decode go env GOARCH GOVERSION: %w", err)
	}
	if err := checkExportToolchain(runtime.Version(), env.GOVERSION); err != nil {
		return nil, err
	}

	// 3. 共用目标位宽和类型身份，按需打开各依赖的导出数据。
	i := &schemaImporter{
		info: &types.Info{
			Defs:      make(map[*ast.Ident]types.Object),
			Instances: make(map[*ast.Ident]types.Instance), Uses: make(map[*ast.Ident]types.Object),
			Types: make(map[ast.Expr]types.TypeAndValue), Selections: make(map[*ast.SelectorExpr]*types.Selection),
		}, scan: s, sizes: types.SizesFor("gc", env.GOARCH), checked: make(map[string]*types.Package),
		compiled: importer.ForCompiler(s.files, "gc", func(path string) (io.ReadCloser, error) {
			file, err := os.Open(exports[path])
			if err != nil {
				return nil, fmt.Errorf("open export data for %s: %w", path, err)
			}
			return file, nil
		}),
	}
	return i, nil
}

// checkExportToolchain 拒绝由比 alonabot 构建版本更新的 Go 工具链生成的导出数据。
func checkExportToolchain(cliVersion, projectVersion string) error {
	cli, _, _ := strings.Cut(strings.TrimPrefix(cliVersion, "devel "), " ")
	project, _, _ := strings.Cut(strings.TrimPrefix(projectVersion, "devel "), " ")
	if version.IsValid(cli) && version.Compare(project, cli) > 0 {
		return fmt.Errorf("project uses %s but alonabot was built with %s; reinstall alonabot with %s or newer", projectVersion, cliVersion, project)
	}
	return nil
}

const rpcPath = sdkPath + "/rpc"
const taskPath = sdkPath + "/task"

const serviceSchemaDraft = "https://json-schema.org/draft/2020-12/schema"

// schemas 检查组件声明，并为本模块及依赖中的 JSON 声明生成 Schema。
func (s *scan) schemas(ctx context.Context, toolchain Toolchain, list *exec.Cmd) error {
	// 1. 用构建目标的导入器检查源码及包装包，后续扫描共用类型信息。
	paths := make([]string, 0, len(s.syntax))
	for path := range s.syntax {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	importer, err := s.schemaImporter(ctx, toolchain, list)
	if err != nil {
		return err
	}

	// 导入入口时，导入器也会检查涉及的外部包装包函数体。
	for _, path := range paths {
		if _, err := importer.Import(path); err != nil {
			return nil
		}
	}

	// 2. 按组件角色检查入口，并核对路由、迁移与翻译登记。
	if s.adapterProject {
		if err := s.checkAdapterType(importer); err != nil {
			return err
		}
	} else {
		s.checkConstructor(importer.checked[s.entry.ImportPath])
		s.checkCommandContexts(importer.info, paths)
	}
	s.httpCalls(importer)
	s.handlerParamNames(importer.info, paths)
	s.migrationCalls(importer.info, paths)
	s.translationCalls(importer.info, paths)

	// 3. 将类型已解析的服务与工具声明交给 Schema 生成。
	return s.serviceSchemasFrom(importer, paths)
}

// serviceSchemasFrom 收集服务及工具的具体 JSON 类型，将生成的 Schema 写入 s.serviceSchemas。
func (s *scan) serviceSchemasFrom(importer *schemaImporter, paths []string) error {
	// 1. 使用共同的 JSON 规则编译服务和工具载荷。
	b := &serviceBuilder{scan: s, sizes: importer.sizes, active: make(map[types.Type]bool), bounds: make(map[*jsonschema.Schema][2]json.Number), published: make(map[string]publishedSchema)}
	for _, entry := range []struct{ path, name string }{{"encoding/json", "Marshaler"}, {"encoding/json", "Unmarshaler"}, {"encoding", "TextMarshaler"}, {"encoding", "TextUnmarshaler"}} {
		pkg, err := importer.Import(entry.path)
		if err != nil {
			return fmt.Errorf("import service codec: %w", err)
		}
		b.codecs = append(b.codecs, serviceCodec{entry.path + "." + entry.name, pkg.Scope().Lookup(entry.name).Type().Underlying().(*types.Interface)})
	}

	// 2. 从构造器沿实际引用生成 RPC Schema；Tool 与 Task/PubSub 保留独立类型规则。
	if err := b.rpcSchemasFrom(importer, paths); err != nil {
		return err
	}
	b.checkMessageDeclarations(importer.info, paths)
	return b.toolSchemasFrom(importer.info)
}

// checkMessageDeclarations 保留 Task 与 PubSub 的具名类型检查；Task 另要求参数编码为对象。
func (b *serviceBuilder) checkMessageDeclarations(info *types.Info, paths []string) {
	const pubsubPath = sdkPath + "/pubsub"

	// 1. 收集本模块引用的 Task 类型，使依赖模块的对应声明进入同一检查范围。
	s := b.scan
	localFiles := make(map[string]bool)
	for _, path := range append(slices.Clone(paths), sdkPath+"/llm", sdkPath+"/agent", sdkPath+"/agent/hook", sdkPath+"/agent/goal") {
		for _, file := range s.syntax[path] {
			localFiles[s.files.Position(file.Pos()).Filename] = true
		}
	}
	var referenced []types.Type
	for expr, value := range info.Types {
		if !value.IsValue() {
			continue
		}
		if !localFiles[s.files.Position(expr.Pos()).Filename] {
			switch expr.(type) {
			case *ast.Ident, *ast.SelectorExpr:
			default:
				continue
			}
		}
		if namedType(value.Type, taskPath, "Type") != nil {
			referenced = append(referenced, value.Type)
		}
	}

	// 2. 按源码位置校验实际的声明函数实例；两类声明均无需生成资源。
	instances := slices.SortedFunc(maps.Keys(info.Instances), func(a, b *ast.Ident) int { return int(a.Pos() - b.Pos()) })
	for _, ident := range instances {
		fn, ok := info.Uses[ident].(*types.Func)
		if !ok || fn.Pkg() == nil {
			continue
		}
		path := fn.Pkg().Path()
		switch {
		case path == taskPath && fn.Name() == "Task", path == pubsubPath && fn.Name() == "Topic":
		default:
			continue
		}
		instance := info.Instances[ident]
		if !localFiles[s.files.Position(ident.Pos()).Filename] {
			result := instance.Type.(*types.Signature).Results().At(0).Type()
			if path != taskPath || !slices.ContainsFunc(referenced, func(typ types.Type) bool { return types.Identical(typ, result) }) {
				continue
			}
		}
		typ := types.Unalias(instance.TypeArgs.At(0))
		if _, generic := typ.(*types.TypeParam); generic {
			continue
		}
		if schemaNamedType(typ) == nil {
			s.diagnostic(ident.Pos(), "service type must be a package-level named non-generic type: "+typ.String())
			continue
		}
		if path == taskPath {
			schema := b.schema(typ, ident.Pos())
			if schema != nil && schema.Type != "object" && !slices.Contains(schema.Types, "object") {
				s.diagnostic(ident.Pos(), "task parameters must encode a JSON object: "+typ.String())
			}
		}
	}
}

// rpcSchemaWalker 跟踪可达的函数与包级值；同一声明在不同具体实参下分别检查。
type rpcSchemaWalker struct {
	builder      *serviceBuilder
	info         *types.Info
	declarations map[types.Object][]ast.Node
	visited      map[types.Object][][]types.Type
}

// rpcSchemasFrom 索引构建视图中的声明，从本模块展开 RPC 构造器的实际来源。
func (b *serviceBuilder) rpcSchemasFrom(importer *schemaImporter, paths []string) error {
	info := importer.info
	walker := rpcSchemaWalker{builder: b, info: info, declarations: make(map[types.Object][]ast.Node), visited: make(map[types.Object][][]types.Type)}

	// 1. 先索引全部函数体与包级初始值，使 init 能找到其他文件中的辅助函数。
	var initializers []*types.Func
	for path := range importer.checked {
		if path == sdkPath || path == rpcPath {
			continue // RPC 公开入口由声明身份识别，库内编解码细节无需展开。
		}
		for _, file := range b.scan.syntax[path] {
			for _, declaration := range file.Decls {
				switch declaration := declaration.(type) {
				case *ast.FuncDecl:
					if declaration.Body != nil {
						function := info.Defs[declaration.Name].(*types.Func)
						walker.declarations[function] = []ast.Node{declaration.Body}
						if declaration.Recv == nil && declaration.Name.Name == "init" {
							initializers = append(initializers, function)
						}
					}
				case *ast.GenDecl:
					if declaration.Tok == token.VAR {
						for _, spec := range declaration.Specs {
							walker.indexValueSpec(spec.(*ast.ValueSpec))
						}
					}
				}
			}
		}
	}

	// 2. 将 init 及同包辅助函数中的赋值关联到各自变量。
	visited := make(map[*types.Func]bool)
	for _, function := range initializers {
		walker.indexInitAssignments(function, visited)
	}

	// 3. 本模块的组件源码和显式引入的 SDK 声明是扫描入口，库内登记实现不生成组件资源。
	roots := rpcSchemaRoots(importer, paths)
	for _, path := range paths {
		if path == rpcPath || !roots[path] {
			continue
		}
		for _, file := range b.scan.syntax[path] {
			for _, declaration := range file.Decls {
				switch declaration := declaration.(type) {
				case *ast.FuncDecl:
					function := info.Defs[declaration.Name].(*types.Func)
					if wrapperTypeParams(function).Len() == 0 {
						if err := walker.follow(function, nil, nil); err != nil {
							return err
						}
					}
				case *ast.GenDecl:
					if err := walker.inspect(declaration, nil, nil); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// rpcSchemaRoots 排除仅因根 SDK 链接而出现的库包，保留组件直接或经依赖引用的 SDK 声明。
func rpcSchemaRoots(importer *schemaImporter, paths []string) map[string]bool {
	roots := make(map[string]bool)
	var visit func(*types.Package)
	visit = func(pkg *types.Package) {
		path := pkg.Path()
		if path == sdkPath || roots[path] {
			return
		}
		roots[path] = true
		for _, dependency := range pkg.Imports() {
			visit(dependency)
		}
	}
	for _, path := range paths {
		if path != sdkPath && !strings.HasPrefix(path, sdkPath+"/") {
			visit(importer.checked[path])
		}
	}
	return roots
}

// indexInitAssignments 沿 init 可达的同包函数记录变量赋值；visited 避免重复索引和递归环。
func (w *rpcSchemaWalker) indexInitAssignments(function *types.Func, visited map[*types.Func]bool) {
	sources := w.declarations[function]
	if len(sources) == 0 || visited[function] {
		return
	}
	visited[function] = true

	ast.Inspect(sources[0], func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			for index, lhs := range node.Lhs {
				if ident, ok := ast.Unparen(lhs).(*ast.Ident); ok {
					w.indexInitialValue(ident, index, node.Rhs)
				}
			}
		case *ast.ValueSpec:
			w.indexValueSpec(node)
		case *ast.CallExpr:
			callee := ast.Unparen(node.Fun)
			switch indexed := callee.(type) {
			case *ast.IndexExpr:
				callee = indexed.X
			case *ast.IndexListExpr:
				callee = indexed.X
			}

			var ident *ast.Ident
			switch callee := ast.Unparen(callee).(type) {
			case *ast.Ident:
				ident = callee
			case *ast.SelectorExpr:
				ident = callee.Sel
			}
			if helper, ok := w.info.Uses[ident].(*types.Func); ok && helper.Pkg() == function.Pkg() {
				w.indexInitAssignments(helper.Origin(), visited)
			}
		}
		return true
	})
}

// indexValueSpec 记录包级或 init 局部变量声明的初始值。
func (w *rpcSchemaWalker) indexValueSpec(spec *ast.ValueSpec) {
	for index, ident := range spec.Names {
		w.indexInitialValue(ident, index, spec.Values)
	}
}

// indexInitialValue 追加变量对应的初始化表达式，多返回值赋值共享同一个表达式。
func (w *rpcSchemaWalker) indexInitialValue(ident *ast.Ident, index int, expressions []ast.Expr) {
	if len(expressions) == 0 {
		return
	}
	variable, ok := w.info.ObjectOf(ident).(*types.Var)
	if !ok {
		return
	}
	if len(expressions) == 1 {
		index = 0
	}
	w.declarations[variable] = append(w.declarations[variable], expressions[index])
}

// follow 展开可达声明并按具体实参去重；局部变量沿用所在函数的类型参数映射。
func (w *rpcSchemaWalker) follow(object types.Object, params *types.TypeParamList, args []types.Type) error {
	sources, ok := w.declarations[object]
	if !ok {
		return nil
	}

	switch object := object.(type) {
	case *types.Func:
		params = wrapperTypeParams(object)
	case *types.Var:
		if object.Parent() == object.Pkg().Scope() {
			params, args = nil, nil // 包级变量独立于引用它的函数实例。
		}
	}
	if slices.ContainsFunc(w.visited[object], func(previous []types.Type) bool {
		return slices.EqualFunc(previous, args, types.Identical)
	}) {
		return nil
	}

	w.visited[object] = append(w.visited[object], args)
	for _, source := range sources {
		if err := w.inspect(source, params, args); err != nil {
			return err
		}
	}
	return nil
}

// inspect 从当前声明读取变量、函数实例和方法接收者，将包装实参代入下一层引用。
func (w *rpcSchemaWalker) inspect(source ast.Node, params *types.TypeParamList, args []types.Type) error {
	var err error
	ast.Inspect(source, func(node ast.Node) bool {
		if err != nil {
			return false
		}

		switch node := node.(type) {
		case *ast.Ident:
			object := w.info.Uses[node]
			switch object := object.(type) {
			case *types.Var:
				err = w.follow(object, params, args)
			case *types.Func:
				// 方法选择由 SelectorExpr 展开，包含接收者的实际类型。
				if object.Signature().Recv() != nil {
					break
				}
				funcArgs := w.info.Instances[node].TypeArgs
				if object.Pkg() != nil && object.Pkg().Path() == rpcPath {
					err = w.constructor(object, node, params, args)
				} else {
					err = w.follow(object.Origin(), nil, instantiateTypes(funcArgs, params, args))
				}
			}
		case *ast.SelectorExpr:
			if selection := w.info.Selections[node]; selection != nil && selection.Kind() != types.FieldVal {
				method := selection.Obj().(*types.Func)
				if receiver, generic := types.Unalias(selection.Recv()).(*types.TypeParam); generic {
					actual := substituteToolType(receiver, params, args)
					resolved, _, _ := types.LookupFieldOrMethod(actual, false, method.Pkg(), method.Name())
					method, _ = resolved.(*types.Func)
				}
				if method != nil {
					err = w.method(method, params, args)
				}
			}
		}
		return err == nil
	})
	return err
}

// constructor 按真实 SDK 入口和实例签名辨认编码；登记的 Schema 来自其声明值的构造器。
func (w *rpcSchemaWalker) constructor(fn *types.Func, ident *ast.Ident, params *types.TypeParamList, args []types.Type) error {
	instance := w.info.Instances[ident]
	switch fn.Origin().Name() {
	case "JSON", "Proto", "StreamJSON":
	default:
		return nil
	}

	name := "Method"
	if fn.Name() == "StreamJSON" {
		name = "Stream"
	}
	result := instance.Type.(*types.Signature).Results().At(0).Type()
	declaration := namedType(result, rpcPath, name)
	return w.builder.publishRPCSchemas(instantiateTypes(declaration.TypeArgs(), params, args), ident.Pos(), fn.Name() == "Proto")
}

// method 展开包装接收者的方法；RPC Call 的 Schema 由其接收者引用的实际构造器提供。
func (w *rpcSchemaWalker) method(method *types.Func, params *types.TypeParamList, args []types.Type) error {
	receiver := method.Signature().Recv().Type()
	if method.Name() == "Call" && (namedType(receiver, rpcPath, "Method") != nil || namedType(receiver, rpcPath, "Stream") != nil) {
		return nil
	}
	actual := substituteToolType(receiver, params, args)
	if pointer, ok := actual.(*types.Pointer); ok {
		actual = types.Unalias(pointer.Elem())
	}
	if named, ok := actual.(*types.Named); ok {
		return w.follow(method.Origin(), nil, slices.Collect(named.TypeArgs().Types()))
	}
	return nil
}

// instantiateTypes 以外层包装的实参替换下一层声明中的类型参数，保留实参顺序。
func instantiateTypes(list *types.TypeList, params *types.TypeParamList, args []types.Type) []types.Type {
	var actual []types.Type
	for typ := range list.Types() {
		actual = append(actual, substituteToolType(typ, params, args))
	}
	return actual
}

// namedType 按原始具名声明与包身份匹配，返回去别名后的具体实例。
func namedType(typ types.Type, path string, name string) *types.Named {
	if named, ok := types.Unalias(typ).(*types.Named); ok {
		origin := named.Origin().Obj()
		if origin.Pkg() != nil && origin.Pkg().Path() == path && origin.Name() == name {
			return named
		}
	}
	return nil
}

// schemaNamedType 识别生成资源使用的包级具名非泛型类型。
func schemaNamedType(typ types.Type) *types.Named {
	named, ok := types.Unalias(typ).(*types.Named)
	if ok && named.Obj().Pkg() != nil && named.Obj().Parent() == named.Obj().Pkg().Scope() && named.TypeParams().Len() == 0 && named.TypeArgs().Len() == 0 {
		return named
	}
	return nil
}

// publishRPCSchemas 按构造器编码检查输入、输出与可选增量类型，只发布 JSON Schema。
func (b *serviceBuilder) publishRPCSchemas(args []types.Type, pos token.Pos, protobuf bool) error {
	for _, arg := range args {
		typ := types.Unalias(arg)
		if protobuf {
			if pointer, ok := typ.(*types.Pointer); ok {
				typ = types.Unalias(pointer.Elem())
			}
			if schemaNamedType(typ) == nil || types.IsInterface(typ) {
				b.scan.diagnostic(pos, "protobuf type must be a package-level concrete named message type: "+arg.String())
			}
			continue
		}
		named := schemaNamedType(typ)
		if named == nil {
			b.scan.diagnostic(pos, "service type must be a package-level named non-generic type: "+typ.String())
			continue
		}
		if err := b.publishSchema(named, pos, false); err != nil {
			return err
		}
	}
	return nil
}

type serviceCodec struct {
	name     string
	contract *types.Interface
}

// serviceBuilder 仅按 Go 类型与 json 标签转换；active 记录当前递归路径。
type serviceBuilder struct {
	scan      *scan
	sizes     types.Sizes
	active    map[types.Type]bool
	codecs    []serviceCodec
	bounds    map[*jsonschema.Schema][2]json.Number // 序列化时恢复精确整数端点。
	published map[string]publishedSchema
}

// publishedSchema 记住类型身份与根类型，供同一生成键的服务和工具共用。
type publishedSchema struct {
	typ      *types.Named
	rootType string
}

// publishSchema 以类型身份去重，校验指定的对象输入约束，并保存唯一 Schema 原文。
// 类型或 Schema 不合法时记录诊断；序列化失败返回错误。
func (b *serviceBuilder) publishSchema(named *types.Named, pos token.Pos, toolInput bool) error {
	pkgPath := named.Obj().Pkg().Path()
	if named.Obj().Pkg().Name() == "main" {
		pkgPath = "main"
	}
	id := pkgPath + "." + named.Obj().Name()
	if previous, ok := b.published[id]; ok {
		if !types.Identical(previous.typ, named) {
			b.scan.diagnostic(pos, "conflicting service schema_id "+id)
		} else if toolInput && previous.rootType != "object" {
			b.scan.diagnostic(pos, "tool input must encode a JSON object: "+named.String())
		}
		return nil
	}

	schema := b.schema(named, pos)
	if schema == nil {
		b.published[id] = publishedSchema{typ: named}
		return nil
	}
	b.published[id] = publishedSchema{typ: named, rootType: schema.Type}
	if toolInput && schema.Type != "object" {
		b.scan.diagnostic(pos, "tool input must encode a JSON object: "+named.String())
		return nil
	}
	schema.Schema = serviceSchemaDraft
	if _, err := schema.Resolve(nil); err != nil {
		b.scan.diagnostic(pos, "invalid service schema: "+err.Error())
		return nil
	}

	encoded, err := b.marshal(schema)
	if err != nil {
		return err
	}
	if b.scan.serviceSchemas == nil {
		b.scan.serviceSchemas = make(map[string][]byte)
	}
	b.scan.serviceSchemas[id] = encoded
	return nil
}

// toolInstantiation 保留类型检查所得的实参，receiver 记录需按实际类型解析的约束方法接收者。
type toolInstantiation struct {
	function *types.Func
	args     []types.Type
	pos      token.Pos
	receiver *types.TypeParam
}

// toolSchemasFrom 查找直接工具声明及泛型包装内的工具声明，共用服务生成的 Schema 资源。
func (b *serviceBuilder) toolSchemasFrom(info *types.Info) error {
	// 1. 按声明归集调用模板；普通函数和包级声明已具备完整类型身份。
	var roots []toolInstantiation
	wrappers := make(map[*types.Func][]toolInstantiation)
	paths := slices.Sorted(maps.Keys(b.scan.syntax))
	for _, path := range paths {
		for _, file := range b.scan.syntax[path] {
			for _, declaration := range file.Decls {
				var wrapper *types.Func
				if fn, ok := declaration.(*ast.FuncDecl); ok {
					if object, ok := info.Defs[fn.Name].(*types.Func); ok && wrapperTypeParams(object).Len() > 0 {
						wrapper = object
					}
				}

				ast.Inspect(declaration, func(node ast.Node) bool {
					use, ok := toolSchemaUse(info, node)
					if ok && wrapper == nil {
						roots = append(roots, use)
					} else if ok {
						wrappers[wrapper] = append(wrappers[wrapper], use)
					}
					return true
				})
			}
		}
	}

	// 2. 将每次调用的实参传入包装模板，展开到工具 Handle 的具体类型。
	visited := make(map[*types.Func][][]types.Type)
	for index := 0; index < len(roots); index++ {
		use := roots[index]
		if use.function == nil {
			if err := b.publishToolSchemas(use); err != nil {
				return err
			}
			continue
		}
		templates := wrappers[use.function]
		if len(templates) == 0 || slices.ContainsFunc(visited[use.function], func(args []types.Type) bool {
			return slices.EqualFunc(args, use.args, types.Identical)
		}) {
			continue
		}
		visited[use.function] = append(visited[use.function], use.args)
		params := wrapperTypeParams(use.function)
		for _, template := range templates {
			if template.receiver != nil {
				receiver := substituteToolType(template.receiver, params, use.args)
				object, _, _ := types.LookupFieldOrMethod(receiver, false, template.function.Pkg(), template.function.Name())
				if method, ok := object.(*types.Func); ok {
					if resolved, ok := toolMethodInstance(method, template.pos); ok {
						roots = append(roots, resolved)
					}
				}
				continue
			}

			args := slices.Clone(template.args)
			for i, arg := range args {
				args[i] = substituteToolType(arg, params, use.args)
			}
			roots = append(roots, toolInstantiation{function: template.function, args: args, pos: template.pos})
		}
	}
	return nil
}

// substituteToolType 将包装的实参代入类型参数、具名实例和指针接收者。
func substituteToolType(typ types.Type, params *types.TypeParamList, args []types.Type) types.Type {
	switch typ := types.Unalias(typ).(type) {
	case *types.TypeParam:
		if index := typ.Index(); index < params.Len() && params.At(index) == typ {
			return args[index]
		}
	case *types.Pointer:
		elem := substituteToolType(typ.Elem(), params, args)
		if elem != typ.Elem() {
			return types.NewPointer(elem)
		}
	case *types.Named:
		typeArgs := typ.TypeArgs()
		var replaced []types.Type
		for i := range typeArgs.Len() {
			arg := typeArgs.At(i)
			actual := substituteToolType(arg, params, args)
			if actual != arg && replaced == nil {
				replaced = slices.Collect(typeArgs.Types())
			}
			if replaced != nil {
				replaced[i] = actual
			}
		}
		if replaced != nil {
			// 原类型已通过 Go 类型检查，替换后的实参沿用创建该实例的约束。
			instance, _ := types.Instantiate(nil, typ.Origin(), replaced, false)
			return instance
		}
	}
	return typ
}

// wrapperTypeParams 返回函数自己的类型参数或方法接收者声明的类型参数。
func wrapperTypeParams(fn *types.Func) *types.TypeParamList {
	signature := fn.Signature()
	if signature.Recv() != nil {
		return signature.RecvTypeParams()
	}
	return signature.TypeParams()
}

// toolSchemaUse 读取泛型标识符及方法选择；约束方法延后按实际接收者解析。
func toolSchemaUse(info *types.Info, node ast.Node) (toolInstantiation, bool) {
	switch node := node.(type) {
	case *ast.Ident:
		if instance, ok := info.Instances[node]; ok {
			return toolSchemaInstance(info.Uses[node], instance, node.Pos())
		}
	case *ast.SelectorExpr:
		if selection := info.Selections[node]; selection != nil && selection.Kind() != types.FieldVal {
			method := selection.Obj().(*types.Func)
			if receiver, ok := types.Unalias(selection.Recv()).(*types.TypeParam); ok {
				return toolInstantiation{function: method, pos: node.Pos(), receiver: receiver}, true
			}
			return toolMethodInstance(method, node.Pos())
		}
	}
	return toolInstantiation{}, false
}

// toolMethodInstance 以已实例化的声明接收者取得方法体身份和实参，支持指针及嵌入提升方法。
func toolMethodInstance(method *types.Func, pos token.Pos) (toolInstantiation, bool) {
	origin := method.Origin()
	if origin.Signature().RecvTypeParams().Len() == 0 {
		return toolInstantiation{}, false
	}
	receiver := types.Unalias(method.Signature().Recv().Type())
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = types.Unalias(pointer.Elem())
	}
	if named, ok := receiver.(*types.Named); ok && named.TypeArgs().Len() > 0 {
		return toolInstantiation{function: origin, args: slices.Collect(named.TypeArgs().Types()), pos: pos}, true
	}
	return toolInstantiation{}, false
}

// toolSchemaInstance 读取工具 Handle 推断的类型，以及普通泛型包装函数的实参。
func toolSchemaInstance(object types.Object, instance types.Instance, pos token.Pos) (toolInstantiation, bool) {
	function, ok := object.(*types.Func)
	if !ok {
		return toolInstantiation{}, false
	}
	origin := function.Origin()
	args := slices.Collect(instance.TypeArgs.Types())
	if receiver := origin.Signature().Recv(); receiver != nil {
		if origin.Name() == "Handle" && declarationReceiver(receiver.Type(), sdkPath, "toolBuilder") {
			return toolInstantiation{args: args, pos: pos}, true
		}
		return toolInstantiation{}, false
	}
	return toolInstantiation{function: origin, args: args, pos: pos}, true
}

// publishToolSchemas 按输入、输出顺序生成具名 JSON 契约，并要求输入根类型为 object。
func (b *serviceBuilder) publishToolSchemas(use toolInstantiation) error {
	for _, arg := range use.args {
		if _, generic := types.Unalias(arg).(*types.TypeParam); generic {
			return nil
		}
	}
	for index, arg := range use.args {
		typ := types.Unalias(arg)
		named, ok := typ.(*types.Named)
		if !ok || named.Obj().Pkg() == nil || named.Obj().Parent() != named.Obj().Pkg().Scope() || named.TypeParams().Len() != 0 || named.TypeArgs().Len() != 0 {
			b.scan.diagnostic(use.pos, "tool type must be a package-level named non-generic type: "+typ.String())
			continue
		}
		if err := b.publishSchema(named, use.pos, index == 0); err != nil {
			return err
		}
	}
	return nil
}

// schema 依据目标位宽和 JSON 编码规则构建 Schema；不支持的类型记录诊断并返回 nil。
func (b *serviceBuilder) schema(typ types.Type, pos token.Pos) *jsonschema.Schema {
	// 1. 先识别有固定 JSON 表示的内置类型，避免交给通用编码限制。
	typ = types.Unalias(typ)
	special := typ
	if pointer, ok := special.(*types.Pointer); ok {
		special = types.Unalias(pointer.Elem())
	}
	if named, ok := special.(*types.Named); ok && named.Obj().Pkg() != nil {
		path, name := named.Obj().Pkg().Path(), named.Obj().Name()
		// Go 的 RawMessage 可别名为 jsontext.Value，二者保留任意完整 JSON 值。
		if path == "encoding/json" && name == "RawMessage" || path == "encoding/json/jsontext" && name == "Value" {
			return &jsonschema.Schema{}
		}
		if path == "time" && name == "Time" {
			if _, ok := typ.(*types.Pointer); ok {
				return &jsonschema.Schema{Types: []string{"string", "null"}, Format: "date-time"}
			}
			return &jsonschema.Schema{Type: "string", Format: "date-time"}
		}
	}

	// 2. 拒绝自定义编码、递归类型及 json.Number，再用底层 Go 类型推导 JSON。
	for _, codec := range b.codecs {
		if types.Implements(typ, codec.contract) || types.Implements(types.NewPointer(typ), codec.contract) {
			b.scan.diagnostic(pos, fmt.Sprintf("service type %s implements %s", typ, codec.name))
			return nil
		}
	}
	if b.active[typ] {
		b.scan.diagnostic(pos, "recursive service type "+typ.String())
		return nil
	}
	if named, ok := typ.(*types.Named); ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "encoding/json" && named.Obj().Name() == "Number" {
		b.scan.diagnostic(pos, "unsupported service type "+typ.String())
		return nil
	}
	b.active[typ] = true
	defer delete(b.active, typ)

	// 3. 按底层类型生成 Schema，并在递归时沿用目标位宽和字段规则。
	switch u := typ.Underlying().(type) {
	case *types.Basic:
		switch {
		case u.Info()&types.IsString != 0:
			return &jsonschema.Schema{Type: "string"}
		case u.Info()&types.IsBoolean != 0:
			return &jsonschema.Schema{Type: "boolean"}
		case u.Info()&types.IsInteger != 0:
			bits := int(b.sizes.Sizeof(typ) * 8)
			minimum, maximum := int64(0), ^uint64(0)>>(64-bits)
			if u.Info()&types.IsUnsigned == 0 {
				maximum >>= 1
				minimum = -int64(maximum) - 1
			}
			lower, upper := float64(minimum), float64(maximum)
			schema := &jsonschema.Schema{Type: "integer", Minimum: &lower, Maximum: &upper}
			b.bounds[schema] = [2]json.Number{json.Number(strconv.FormatInt(minimum, 10)), json.Number(strconv.FormatUint(maximum, 10))}
			return schema
		case u.Info()&types.IsFloat != 0:
			return &jsonschema.Schema{Type: "number"}
		}
	case *types.Pointer:
		schema := b.schema(u.Elem(), pos)
		if schema != nil && schema.Type != "" {
			schema.Types, schema.Type = []string{schema.Type, "null"}, ""
		}
		return schema
	case *types.Slice:
		if element, ok := u.Elem().Underlying().(*types.Basic); ok && element.Kind() == types.Uint8 {
			break
		}
		if items := b.schema(u.Elem(), pos); items != nil {
			return &jsonschema.Schema{Types: []string{"array", "null"}, Items: items}
		}
		return nil
	case *types.Map:
		key, ok := u.Key().Underlying().(*types.Basic)
		if !ok || key.Kind() != types.String {
			b.scan.diagnostic(pos, "service map key must be string: "+typ.String())
			return nil
		}
		for _, codec := range b.codecs {
			if types.Implements(u.Key(), codec.contract) || types.Implements(types.NewPointer(u.Key()), codec.contract) {
				b.scan.diagnostic(pos, "service map key has custom codec: "+typ.String())
				return nil
			}
		}
		if value := b.schema(u.Elem(), pos); value != nil {
			return &jsonschema.Schema{Types: []string{"object", "null"}, AdditionalProperties: value}
		}
		return nil
	case *types.Struct:
		return b.structure(u)
	}
	b.scan.diagnostic(pos, "unsupported service type "+typ.String())
	return nil
}

// structure 按 JSON 字段名和省略规则生成对象 Schema，展开匿名结构体。
func (b *serviceBuilder) structure(typ *types.Struct) *jsonschema.Schema {
	schema := &jsonschema.Schema{Type: "object", Properties: make(map[string]*jsonschema.Schema)}

	for index := range typ.NumFields() {
		// 1. 确定字段是否参与 JSON 编码，并解析名称与省略选项。
		field := typ.Field(index)
		underlying := types.Unalias(field.Type()).Underlying()
		pointer, indirect := underlying.(*types.Pointer)
		if indirect {
			underlying = pointer.Elem().Underlying()
		}
		_, embeddedStruct := underlying.(*types.Struct)
		if !field.Exported() && (!field.Embedded() || !embeddedStruct) {
			continue
		}
		tag := reflect.StructTag(typ.Tag(index)).Get("json")
		if tag == "-" {
			continue
		}
		name, options, _ := strings.Cut(tag, ",")
		if strings.IndexFunc(name, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("!#$%&()*+-./:;<=>?@[]^_{|}~ ", r)
		}) >= 0 {
			name = ""
		}
		if slices.Contains(strings.Split(options, ","), "string") {
			if basic, ok := underlying.(*types.Basic); ok && basic.Info()&(types.IsString|types.IsBoolean|types.IsInteger|types.IsFloat) != 0 {
				b.scan.diagnostic(field.Pos(), "json string option is unsupported for service type "+field.Type().String())
				continue
			}
		}

		// 2. 生成字段 Schema。匿名结构体在此展开为父对象的字段。
		child := b.schema(field.Type(), field.Pos())
		if child == nil {
			continue
		}
		if field.Embedded() && embeddedStruct && name == "" {
			for _, key := range child.PropertyOrder {
				b.property(schema, key, child.Properties[key], field.Pos())
			}
			// nil 匿名指针会省略整个展开字段集合。
			if !indirect {
				schema.Required = append(schema.Required, child.Required...)
			}
			continue
		}

		// 3. 将未展开的字段按 JSON 名称加入对象，记录是否必填。
		if name == "" {
			name = field.Name()
		}
		b.property(schema, name, child, field.Pos())
		opts := strings.Split(options, ",")
		if !slices.Contains(opts, "omitempty") && !slices.Contains(opts, "omitzero") {
			schema.Required = append(schema.Required, name)
		}
	}
	return schema
}

// property 按声明顺序追加字段，名称冲突时保留已有字段并记录诊断。
func (b *serviceBuilder) property(schema *jsonschema.Schema, name string, child *jsonschema.Schema, pos token.Pos) {
	if _, exists := schema.Properties[name]; exists {
		b.scan.diagnostic(pos, "duplicate service JSON name "+strconv.Quote(name))
		return
	}
	schema.Properties[name] = child
	schema.PropertyOrder = append(schema.PropertyOrder, name)
}

// marshal 排序所有对象键，并修正库中 float64 无法精确表示的整数边界。
func (b *serviceBuilder) marshal(schema *jsonschema.Schema) ([]byte, error) {
	raw, err := json.Marshal(schema)
	if err != nil {
		return nil, fmt.Errorf("marshal service schema: %w", err)
	}
	var object map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&object); err != nil {
		return nil, fmt.Errorf("decode service schema: %w", err)
	}
	b.exactBounds(schema, object)
	return json.Marshal(object)
}

// exactBounds 递归替换待序列化对象中的整数边界，保留其余 Schema 字段。
func (b *serviceBuilder) exactBounds(schema *jsonschema.Schema, object map[string]any) {
	if bounds, ok := b.bounds[schema]; ok {
		object["minimum"], object["maximum"] = bounds[0], bounds[1]
	}
	if properties, ok := object["properties"].(map[string]any); ok {
		for key, child := range properties {
			if object, ok := child.(map[string]any); ok {
				b.exactBounds(schema.Properties[key], object)
			} // true Schema 表示任意 JSON，无整数边界。
		}
	}
	if child, ok := object["items"].(map[string]any); ok {
		b.exactBounds(schema.Items, child)
	}
	if child, ok := object["additionalProperties"].(map[string]any); ok {
		b.exactBounds(schema.AdditionalProperties, child)
	}
}

// checkConstructor 校验入口 New 的签名，错误追加到扫描诊断。
func (s *scan) checkConstructor(pkg *types.Package) {
	object := pkg.Scope().Lookup("New")
	fn, ok := object.(*types.Func)
	valid := ok
	if ok {
		sig := fn.Type().(*types.Signature)
		valid = sig.Recv() == nil && sig.Params().Len() == 0 && !sig.Variadic() && sig.Results().Len() == 1 && sig.TypeParams().Len() == 0
		if valid {
			pointer, ok := types.Unalias(sig.Results().At(0).Type()).(*types.Pointer)
			valid = ok
			if ok {
				named, ok := types.Unalias(pointer.Elem()).(*types.Named)
				valid = ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == sdkPath && named.Obj().Name() == "Plugin"
			}
		}
	}
	if !valid {
		s.diagnostic(s.constructors[0], "entry constructor must have signature func New() *sdk.Plugin")
	}
}

// migrationCalls 检查工程是否混用全量迁移和版本化迁移登记，冲突时记录诊断。
func (s *scan) migrationCalls(info *types.Info, paths []string) {
	// 1. 按已解析的函数身份收集两种迁移入口的调用位置。
	var self, versioned []token.Pos
	for _, path := range paths {
		for _, file := range s.syntax[path] {
			ast.Inspect(file, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				var ident *ast.Ident
				switch fun := ast.Unparen(call.Fun).(type) {
				case *ast.SelectorExpr:
					ident = fun.Sel
				case *ast.Ident:
					ident = fun
				}
				fn, ok := info.Uses[ident].(*types.Func)
				if !ok || fn.Pkg() == nil || (fn.Pkg().Path() != sdkPath+"/sqlitedb" && fn.Pkg().Path() != sdkPath+"/gormdb") {
					return true
				}
				switch fn.Name() {
				case "Migrate":
					self = append(self, call.Pos())
				case "Migrations":
					versioned = append(versioned, call.Pos())
				}
				return true
			})
		}
	}

	// 2. 两种方式同时出现时报告首组冲突位置。
	if len(self) > 0 && len(versioned) > 0 {
		s.diagnostic(versioned[0], "Migrate and Migrations registrations are mutually exclusive (Migrate at "+s.position(self[0])+")")
	}
}
