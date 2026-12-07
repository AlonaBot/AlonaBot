package generate

import (
	"go/ast"
	"go/types"
)

const webPath = sdkPath + "/web"

// httpCalls 识别插件、子插件和 Adapter 登记器上的 HTTP 方法，并设置 s.result.HTTP。
// shortcut: 经函数值或反射间接登记的路由不识别，需要覆盖这些写法时扩展静态分析。
func (s *scan) httpCalls(importer *schemaImporter) {
	for path := range importer.checked {
		for _, file := range s.syntax[path] {
			for node := range ast.Preorder(file) {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					continue
				}
				selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
				if !ok {
					continue
				}
				method, ok := importer.info.Uses[selector.Sel].(*types.Func)
				if !ok || method.Name() != "HTTP" || method.Signature().Recv() == nil {
					continue
				}
				receiver := method.Signature().Recv().Type()
				if declarationReceiver(receiver, sdkPath, "Plugin") || declarationReceiver(receiver, sdkPath, "SubPlugin") || declarationReceiver(receiver, webPath, "Registrar") {
					s.result.HTTP = true
					return
				}
			}
		}
	}
}

// declarationReceiver 按声明包和名称匹配指针或值接收者。
func declarationReceiver(receiver types.Type, path, name string) bool {
	if pointer, ok := types.Unalias(receiver).(*types.Pointer); ok {
		receiver = pointer.Elem()
	}
	return namedType(receiver, path, name) != nil
}
