package generate

import (
	"go/ast"
	"go/types"
)

const webPath = sdkPath + "/web"

// httpCalls 在已检查的工程及依赖源码中识别 web.Register 调用，并设置 s.result.HTTP。
// shortcut: 经函数值或反射间接登记的路由不识别，需要覆盖这些写法时扩展静态分析。
func (s *scan) httpCalls(importer *schemaImporter) {
	for path := range importer.checked {
		for _, file := range s.syntax[path] {
			for node := range ast.Preorder(file) {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					continue
				}
				var ident *ast.Ident
				switch function := ast.Unparen(call.Fun).(type) {
				case *ast.Ident:
					ident = function
				case *ast.SelectorExpr:
					ident = function.Sel
				default:
					continue
				}
				function, ok := importer.info.Uses[ident].(*types.Func)
				if ok && function.Pkg() != nil && function.Pkg().Path() == webPath && function.Name() == "Register" && function.Signature().Recv() == nil {
					s.result.HTTP = true
					return
				}
			}
		}
	}
}
