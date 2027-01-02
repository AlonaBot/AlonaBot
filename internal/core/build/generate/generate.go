// Package generate 按组件入口包扫描所属 module 的源码，收集构建资源。
//
// 命令、文本匹配与事件登记在插件对象上。
// 入口包按调用方 module 的构建列表解析，支持模块缓存中的第三方组件。
// 扫描遵守 GOOS/GOARCH 和 build tags，仅收集入口所属 module，排除 vendor 与测试文件。
// 配置从 plugin_config_schema.json 检查并嵌入，翻译覆盖按声明核对。
// 工程 plugin.yaml 声明 Adapter 时按入口包登记身份与实例 Schema；旧实例声明目录仍只检查。
// JSON Service 类型经 go/types 检查生成 Schema。
// 构建入口的 i18n/*.json 按声明检查并将原文嵌入生成代码。
// commands 仅检查结构，覆盖路径与实际注册命令的对应由 SDK 在 Run 收集注册时检查。
//
// 包的组成：[Scan] 接收 [Options]，返回描述、资源绑定与 [Diagnostic] 汇总的 [Result]。
package generate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
)

// sdkPath 是入口分析识别的 SDK 导入路径。
const sdkPath = "github.com/AlonaBot/AlonaBot/sdk"

// Options 指定构建入口和目标环境。
type Options struct {
	Dir                       string // module 构建上下文目录
	Package                   string // 入口包导入路径；为空时扫描 Dir。
	GOOS, GOARCH              string // 空值沿用 go 命令的当前环境
	Tags                      []string
	Resources                 map[string][]byte // 可选的工程资源快照，键为相对路径；nil 时读取工程文件。
	CGOEnabled                string            // 空值沿用 Go 环境；正式构建传 "0"，与编译视图一致。
	RequireAdapterConstructor bool              // 正式工程要求 New 返回 adapter.Adapter[I] 实现；开发构建保留原入口约定。
	ModFile                   string            // 临时 go.mod；工作区模式留空。
	ModMode                   string            // 空值保留工具链的模块解析模式。
	WorkFile                  string            // 临时 go.work；空值沿用工具链环境。
	BuildFlags                []string          // 与扫描共用的 Go 构建选项。
	SourceOverlay             Overlay           // Go 构建选项选择的源码替换表，键为绝对路径。
	Toolchain                 Toolchain         // 零值使用 PATH 中的 go 与当前进程环境。
}

// Toolchain 指定运行 go 命令的可执行文件、构建环境与日志输出。
type Toolchain struct {
	Go            string        // go 可执行文件路径；空串从 PATH 查找。
	Env           []string      // 非空时仅继承 PATH 和代理变量，并启用受管监控与进程树回收。
	Stderr        io.Writer     // 非空时同时接收 go 命令的标准错误与受管构建提示。
	StallInterval time.Duration // 受管 Go 命令的无输出提示间隔。
}

// Command 构造在 dir 中运行的 go 命令，标准错误写入 stderr 并按需复制到 Stderr。
// 开发命令沿用进程环境，并将 PWD 与 dir 对齐。
func (t Toolchain) Command(ctx context.Context, dir string, stderr *bytes.Buffer, args ...string) *exec.Cmd {
	name := t.Go
	if name == "" {
		name = "go"
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if len(t.Env) == 0 {
		cmd.Env = cmd.Environ()
	} else {
		for _, name := range []string{"PATH", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"} {
			if value, exists := os.LookupEnv(name); exists {
				cmd.Env = append(cmd.Env, name+"="+value)
			}
		}
		cmd.Env = append(cmd.Env, t.Env...)
	}
	cmd.Stderr = stderr
	if t.Stderr != nil {
		cmd.Stderr = io.MultiWriter(stderr, t.Stderr)
	}
	return cmd
}

// Command 按相同目标、构建选项和模块视图构造 go list 或 go build。
func (o Options) Command(ctx context.Context, dir string, stderr *bytes.Buffer, action string, args ...string) *exec.Cmd {
	flags := []string{action}
	if len(o.Tags) != 0 {
		flags = append(flags, "-tags", strings.Join(o.Tags, ","))
	}
	if o.ModMode != "" {
		flags = append(flags, "-mod", o.ModMode)
	}
	flags = append(flags, o.BuildFlags...)
	if o.ModFile != "" {
		flags = append(flags, "-modfile", o.ModFile)
	}
	cmd := o.Toolchain.Command(ctx, dir, stderr, append(flags, args...)...)
	for _, pair := range [][2]string{{"GOOS", o.GOOS}, {"GOARCH", o.GOARCH}, {"CGO_ENABLED", o.CGOEnabled}, {"GOWORK", o.WorkFile}} {
		if pair[1] != "" {
			cmd.Env = append(cmd.Env, pair[0]+"="+pair[1])
		}
	}
	return cmd
}

// Diagnostic 携带一条源码或组件资源问题的位置和说明。
type Diagnostic struct {
	Pos     string // 相对 Dir 的文件:行:列；JSON 资源使用文件:JSON 路径。
	Message string
}

// Result 保存扫描描述、资源绑定和全部构建诊断。
type Result struct {
	Skills            string                      // 工程声明的技能目录。
	Pages             *manifest.Pages             // 库应用构建按清单收录页面目录。
	PluginConstructor string                      // 插件的导入路径.New；Adapter 或只有实例声明时为空。
	HTTP              bool                        // 入口工程在所选目标下登记 HTTP 路由；构建据此向包内 required_capabilities 写入 http_listener。
	ConfigSchema      []byte                      // plugin_config_schema.json 的规范 JSON；没有该文件时为 nil
	Binding           *componentresources.Binding // 有诊断或只有实例声明时为 nil。
	Diagnostics       []Diagnostic
}

type listedPackage struct {
	Dir, ImportPath, Name string
	Root                  string // 标准库所在的 GOROOT。
	GoFiles               []string
	CgoFiles              []string // 仅在 GoFiles 为空时定位缺根诊断
	CompiledGoFiles       []string // -compiled 选出的源码，包含 cgo 生成文件。
	Imports               []string
	Export                string
	Module                *struct {
		Main bool
		Dir  string
		Path string
	}
}

type scan struct {
	resources                 map[string][]byte
	overlay                   Overlay
	result                    Result
	files                     *token.FileSet
	dir                       string
	entry                     listedPackage
	constructors              []token.Pos
	adapterProject            bool
	requireAdapterConstructor bool
	projectManifest           []byte
	instanceJSON              []byte
	paramNames                map[string][]string
	serviceSchemas            map[string][]byte
	i18nFiles                 map[string][]byte // 已读文案原文；全量诊断通过后才嵌入，没有资源时为 nil。
	syntax                    map[string][]*ast.File
}

// Scan 按目标环境扫描源码与文案资源并组装入口绑定。输入问题记入 Diagnostics；
// 工具链或 IO 失败返回 error，go list 失败时保留 stderr。
// 有实例声明且没有插件 New 时仅检查实例声明，返回的 PluginConstructor 为空、Binding 为 nil。
func Scan(ctx context.Context, opt Options) (*Result, error) {
	// 1. 用实际 Go 构建环境找入口和资源。只读 Schema 的工程可以提前返回；Adapter 没有入口或实例 Schema 时报告诊断。
	dir, err := filepath.Abs(opt.Dir)
	if err != nil {
		return nil, fmt.Errorf("resolve plugin directory: %w", err)
	}
	// macOS 的临时目录可经 /var 链接到 /private/var，统一后与 go list 的 Dir 比较。
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve plugin directory links: %w", err)
	}
	s := &scan{files: token.NewFileSet(), dir: dir, resources: opt.Resources, overlay: opt.SourceOverlay, requireAdapterConstructor: opt.RequireAdapterConstructor, syntax: make(map[string][]*ast.File)}
	if opt.Package == "" {
		hasSource, err := s.hasBuildSource()
		if err != nil {
			return nil, err
		}
		if !hasSource {
			if err := s.readProject(); err != nil {
				return nil, err
			}
			hasSchema, err := s.instanceSchema()
			if err != nil {
				return nil, err
			}
			if hasSchema || len(s.result.Diagnostics) != 0 {
				if s.adapterProject {
					s.result.Diagnostics = append(s.result.Diagnostics, Diagnostic{projectFileName + ":1:1", "adapter project requires an entrypoint"})
				}
				return &s.result, nil
			}
		}
	}
	target := opt.Package
	if target == "" {
		target = "."
	}
	var stderr bytes.Buffer
	cmd := opt.Command(ctx, dir, &stderr, "list", "-deps", "-json", target)
	output, err := opt.Toolchain.Output(ctx, cmd, &stderr)
	if err != nil {
		return nil, fmt.Errorf("go list: %w\n%s", err, stderr.String())
	}
	var packages []listedPackage
	decoder := json.NewDecoder(bytes.NewReader(output))
	for {
		var pkg listedPackage
		err := decoder.Decode(&pkg)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode go list: %w", err)
		}
		packages = append(packages, pkg)
	}
	for _, pkg := range packages {
		if (opt.Package != "" && pkg.ImportPath == opt.Package) || (opt.Package == "" && filepath.Clean(pkg.Dir) == dir) {
			s.entry = pkg
		}
	}
	if s.entry.ImportPath == "" {
		return nil, fmt.Errorf("go list did not return an entry package in %s", dir)
	}
	s.dir = s.entry.Dir
	if err := s.readProject(); err != nil {
		return nil, err
	}
	if len(s.result.Diagnostics) != 0 {
		return &s.result, nil
	}
	instanceSchema, err := s.instanceSchema()
	if err != nil {
		return nil, err
	}
	if s.adapterProject && !instanceSchema {
		s.result.Diagnostics = append(s.result.Diagnostics, Diagnostic{instanceSchemaFileName + ":1:1", "adapter project requires an instance schema"})
		return &s.result, nil
	}
	if instanceSchema {
		hasSource, err := s.hasBuildSource()
		if err != nil {
			return nil, err
		}
		if !hasSource {
			if s.adapterProject {
				s.result.Diagnostics = append(s.result.Diagnostics, Diagnostic{projectFileName + ":1:1", "adapter project requires an entrypoint"})
			}
			return &s.result, nil
		}
	}
	entryModule := s.entry.Module.Path
	packages = slices.DeleteFunc(packages, func(pkg listedPackage) bool {
		return pkg.Module == nil || pkg.Module.Path != entryModule || strings.Contains("/"+pkg.ImportPath+"/", "/vendor/")
	})
	slices.SortFunc(packages, func(a, b listedPackage) int { return strings.Compare(a.ImportPath, b.ImportPath) })

	// 2. 读取本模块的源码和资源，检查注册入口，再按实际 SDK 推导 Schema。已有诊断时不生成绑定。
	for _, pkg := range packages {
		slices.Sort(pkg.GoFiles)
		for _, name := range pkg.GoFiles {
			if err := s.readFile(pkg, filepath.Join(pkg.Dir, name)); err != nil {
				return nil, err
			}
		}
	}
	if instanceSchema && len(s.constructors) == 0 && !s.adapterProject {
		return &s.result, nil
	}
	if !s.adapterProject {
		s.checkTypes()
	}

	if err := s.readI18n(); err != nil {
		return nil, err
	}
	if err := s.configSchema(); err != nil {
		return nil, err
	}
	if len(s.result.Diagnostics) == 0 {
		if err := s.schemas(ctx, opt.Toolchain, cmd); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(s.result.Diagnostics, func(a, b Diagnostic) int {
		if n := strings.Compare(a.Pos, b.Pos); n != 0 {
			return n
		}
		return strings.Compare(a.Message, b.Message)
	})

	// 3. 只有扫描无诊断才把入口和资源一起交给构建器。main 使用运行时识别的入口名。
	if len(s.result.Diagnostics) == 0 {
		entry := s.entry.ImportPath
		if s.entry.Name == "main" {
			entry = "main"
		}
		resources := componentresources.Resources{
			Manifest: s.projectManifest, ConfigSchema: s.result.ConfigSchema, AdapterConfigSchema: s.instanceJSON,
			ServiceSchemas: s.serviceSchemas, I18n: s.i18nFiles, ParamNames: s.paramNames,
		}
		resources.PageRoot = os.DirFS(s.dir)
		if s.resources == nil && s.projectManifest != nil {
			resources.Assets, err = componentresources.Subdirectory(os.DirFS(s.dir), componentresources.AssetsDirectory)
			if err != nil {
				return nil, err
			}
		}
		s.result.Binding = &componentresources.Binding{Entry: entry, Resources: resources}
	}
	return &s.result, nil
}

// position 将 AST 位置转换为生成诊断使用的源码位置。
func (s *scan) position(pos token.Pos) string {
	p := s.files.PositionFor(pos, false)
	return fmt.Sprintf("%s:%d:%d", p.Filename, p.Line, p.Column)
}

// diagnostic 生成带源码位置与说明的扫描诊断。
func (s *scan) diagnostic(pos token.Pos, message string) {
	s.result.Diagnostics = append(s.result.Diagnostics, Diagnostic{s.position(pos), message})
}

// parseFile 读取构建视图中的源码，诊断沿用作者工程中的文件名。
func (s *scan) parseFile(path string) (*ast.File, error) {
	source, err := s.overlay.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	relative, err := filepath.Rel(s.dir, path)
	if err != nil {
		return nil, fmt.Errorf("resolve source path: %w", err)
	}
	file, err := parser.ParseFile(s.files, filepath.ToSlash(relative), source, parser.ParseComments|parser.AllErrors)
	if err != nil {
		if list, ok := err.(scanner.ErrorList); ok {
			for _, problem := range list {
				s.result.Diagnostics = append(s.result.Diagnostics, Diagnostic{fmt.Sprintf("%s:%d:%d", problem.Pos.Filename, problem.Pos.Line, problem.Pos.Column), problem.Msg})
			}
		} else {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
	}
	return file, nil
}

// readFile 把已解析的源码加入包的 AST 列表，并登记入口包的 New 声明。
func (s *scan) readFile(pkg listedPackage, path string) error {
	file, err := s.parseFile(path)
	if err != nil {
		return err
	}
	if file == nil {
		return nil
	}
	s.syntax[pkg.ImportPath] = append(s.syntax[pkg.ImportPath], file)
	// 只识别入口包自己声明的 New；完整签名由 go/types 核对。
	if pkg.ImportPath == s.entry.ImportPath {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "New" {
				s.constructors = append(s.constructors, fn.Name.Pos())
			}
		}
	}
	return nil
}

// checkTypes 确认入口包只声明一个 New，写入 PluginConstructor 或追加诊断。
func (s *scan) checkTypes() {
	if len(s.constructors) != 1 {
		files := s.entry.GoFiles
		if len(files) == 0 {
			files = s.entry.CgoFiles
		}
		s.result.Diagnostics = append(s.result.Diagnostics, Diagnostic{filepath.ToSlash(files[0]) + ":1:1", "entry package must declare func New() *sdk.Plugin"})
		return
	}
	s.result.PluginConstructor = s.entry.ImportPath + ".New"

}

// resourceFile 优先读取调用方提供的资源快照，缺失项按文件不存在处理。
func (s *scan) resourceFile(name string) ([]byte, error) {
	if s.resources == nil {
		return os.ReadFile(filepath.Join(s.dir, name))
	}
	if raw, ok := s.resources[name]; ok {
		return raw, nil
	}
	return nil, &os.PathError{Op: "open", Path: name, Err: os.ErrNotExist}
}
