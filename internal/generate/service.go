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
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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

	// 1. 在相同 GOOS/GOARCH、tags 与 overlay 下取得依赖构建视图和目标位宽。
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
	decoder := json.NewDecoder(bytes.NewReader(output))
	for {
		var pkg listedPackage
		if err := decoder.Decode(&pkg); err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("decode schema imports: %w", err)
		}
		exports[pkg.ImportPath] = pkg.Export
		if _, source := s.syntax[pkg.ImportPath]; source {
			continue
		}
		// go list -deps 按依赖优先输出；回引源码包的整条链共用同一份类型身份。
		if !slices.Contains(pkg.Imports, sdkPath) && !slices.Contains(pkg.Imports, toolPath) && !slices.ContainsFunc(pkg.Imports, func(path string) bool { _, source := s.syntax[path]; return source }) {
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
	stderr.Reset()
	command = toolchain.Command(ctx, list.Dir, &stderr, "env", "GOARCH")
	command.Env = list.Env
	if len(toolchain.Env) == 0 {
		command.Stderr = nil
		output, err = command.CombinedOutput()
	} else {
		output, err = toolchain.Output(ctx, command, &stderr)
	}
	if err != nil {
		return nil, fmt.Errorf("go env GOARCH: %w\n%s%s", err, output, stderr.String())
	}
	i := &schemaImporter{
		info: &types.Info{
			Defs:      make(map[*ast.Ident]types.Object),
			Instances: make(map[*ast.Ident]types.Instance), Uses: make(map[*ast.Ident]types.Object),
			Types: make(map[ast.Expr]types.TypeAndValue), Selections: make(map[*ast.SelectorExpr]*types.Selection),
		}, scan: s, sizes: types.SizesFor("gc", strings.TrimSpace(string(output))), checked: make(map[string]*types.Package),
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

const serviceSchemaDraft = "https://json-schema.org/draft/2020-12/schema"

// schemas 共用构建视图检查函数体，为本模块及其依赖中的 JSON 声明生成服务与工具 Schema。
func (s *scan) schemas(ctx context.Context, toolchain Toolchain, list *exec.Cmd) error {
	paths := make([]string, 0, len(s.syntax))
	for path := range s.syntax {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	importer, err := s.schemaImporter(ctx, toolchain, list)
	if err != nil {
		return err
	}
	// 外部包装包由导入器加载；检查入口时检查它们的函数体。
	for _, path := range paths {
		if _, err := importer.Import(path); err != nil {
			return nil
		}
	}
	if s.adapterProject {
		if err := s.checkAdapterType(importer); err != nil {
			return err
		}
	} else {
		s.checkConstructor(importer.checked[s.entry.ImportPath])
	}
	s.httpCalls(importer.info, paths)
	s.handlerParamNames(importer.info, paths)
	s.migrationCalls(importer.info, paths)
	s.translationCalls(importer.info, paths)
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

	// 2. 保留既有 SDK 声明及其外部引用的扫描范围。
	localFiles := make(map[string]bool)
	for _, path := range paths {
		for _, file := range s.syntax[path] {
			localFiles[s.files.Position(file.Pos()).Filename] = true
		}
	}
	// 公开 Agent 封装隐藏了具体 Spec；导入封装时一并生成其固定公共契约。
	for path, files := range s.syntax {
		if path == sdkPath+"/llm" || path == sdkPath+"/agent" || path == sdkPath+"/agent/hook" || path == sdkPath+"/agent/goal" {
			for _, file := range files {
				localFiles[s.files.Position(file.Pos()).Filename] = true
			}
		}
	}
	// 声明值保留类型参数，用它们匹配依赖模块中的 JSON 与 Task 实例。
	var referenced []types.Type
	for expr, value := range importer.info.Types {
		if !value.IsValue() {
			continue
		}
		if !localFiles[s.files.Position(expr.Pos()).Filename] {
			// 包装函数中的变量引用也需要 Schema，未使用声明的初始化表达式不参与。
			switch expr.(type) {
			case *ast.Ident, *ast.SelectorExpr:
			default:
				continue
			}
		}
		named, ok := types.Unalias(value.Type).(*types.Named)
		if ok && named.Obj().Pkg() != nil && (named.Obj().Pkg().Path() == sdkPath+"/service" && (named.Obj().Name() == "Spec" || named.Obj().Name() == "StreamSpec") || named.Obj().Pkg().Path() == sdkPath+"/task" && named.Obj().Name() == "Type") {
			referenced = append(referenced, named)
		}
	}
	var instances []*ast.Ident
	for ident := range importer.info.Instances {
		instances = append(instances, ident)
	}
	slices.SortFunc(instances, func(a, b *ast.Ident) int { return int(a.Pos() - b.Pos()) })
	for _, ident := range instances {
		object := importer.info.Uses[ident]
		fn, ok := object.(*types.Func)
		if !ok || fn.Pkg() == nil || !(fn.Pkg().Path() == sdkPath+"/service" && slices.Contains([]string{"JSON", "Proto", "StreamJSON"}, fn.Name()) || fn.Pkg().Path() == sdkPath+"/pubsub" && fn.Name() == "Define" || fn.Pkg().Path() == sdkPath+"/task" && fn.Name() == "Define") {
			continue
		}
		if !localFiles[s.files.Position(ident.Pos()).Filename] {
			if fn.Name() != "JSON" && fn.Name() != "StreamJSON" && fn.Pkg().Path() != sdkPath+"/task" {
				continue
			}
			result := importer.info.Instances[ident].Type.(*types.Signature).Results().At(0).Type()
			if !slices.ContainsFunc(referenced, func(typ types.Type) bool { return types.Identical(typ, result) }) {
				continue
			}
		}
		args := importer.info.Instances[ident].TypeArgs
		generic := false
		for index := range args.Len() {
			if _, ok := types.Unalias(args.At(index)).(*types.TypeParam); ok {
				generic = true
			}
		}
		if generic {
			continue
		} // 泛型转发由消费端具体的 Spec 或 StreamSpec 生成 Schema。
		for index := range args.Len() {
			typ := types.Unalias(args.At(index))
			// Protobuf 的指针参数绑定包级消息类型，service.JSON 与 pubsub.Define 仍要求值类型。
			if pointer, ok := typ.(*types.Pointer); ok && fn.Name() == "Proto" {
				typ = types.Unalias(pointer.Elem())
			}
			named, ok := typ.(*types.Named)
			if !ok || named.Obj().Pkg() == nil || named.Obj().Parent() != named.Obj().Pkg().Scope() || named.TypeParams().Len() != 0 || named.TypeArgs().Len() != 0 {
				s.diagnostic(ident.Pos(), "service type must be a package-level named non-generic type: "+typ.String())
				continue
			}
			// Task 复用完整 JSON 类型检查，但不增加生成结果或运行期 Schema 依赖。
			if fn.Pkg().Path() == sdkPath+"/task" {
				schema := b.schema(typ, ident.Pos())
				if schema != nil && schema.Type != "object" && !slices.Contains(schema.Types, "object") {
					s.diagnostic(ident.Pos(), "task parameters must encode a JSON object: "+typ.String())
				}
				continue
			}
			// 声明处共用类型检查，只有 JSON 声明需要生成 Schema。
			if fn.Name() != "JSON" && fn.Name() != "StreamJSON" {
				continue
			}
			if err := b.publishSchema(named, ident.Pos(), false); err != nil {
				return err
			}
		}
	}

	// 3. 独立工具登记可能藏在只接受处理函数的泛型包装中。
	return b.toolSchemasFrom(importer.info)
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

	// 2. 将每次调用的实参传入包装模板，展开到 Register 或 Tool 的具体类型。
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

// toolSchemaInstance 按原始包与声明身份区分工具类型、注册函数和可展开的泛型函数。
func toolSchemaInstance(object types.Object, instance types.Instance, pos token.Pos) (toolInstantiation, bool) {
	switch object := object.(type) {
	case *types.TypeName:
		named, ok := types.Unalias(instance.Type).(*types.Named)
		if !ok {
			break
		}
		origin := named.Origin().Obj()
		if origin.Pkg() != nil && origin.Pkg().Path() == toolPath && origin.Name() == "Tool" {
			return toolInstantiation{args: slices.Collect(named.TypeArgs().Types()), pos: pos}, true
		}
	case *types.Func:
		origin := object.Origin()
		args := slices.Collect(instance.TypeArgs.Types())
		if origin.Pkg() != nil && origin.Pkg().Path() == toolPath && origin.Name() == "Register" {
			return toolInstantiation{args: args, pos: pos}, true
		}
		return toolInstantiation{function: origin, args: args, pos: pos}, true
	}
	return toolInstantiation{}, false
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

func (b *serviceBuilder) structure(typ *types.Struct) *jsonschema.Schema {
	schema := &jsonschema.Schema{Type: "object", Properties: make(map[string]*jsonschema.Schema)}
	for index := range typ.NumFields() {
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

func (s *scan) migrationCalls(info *types.Info, paths []string) {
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
	if len(self) > 0 && len(versioned) > 0 {
		s.diagnostic(versioned[0], "Migrate and Migrations registrations are mutually exclusive (Migrate at "+s.position(self[0])+")")
	}
}
