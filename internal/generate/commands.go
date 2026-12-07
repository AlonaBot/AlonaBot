package generate

import (
	"fmt"
	"go/ast"
	"go/types"
)

// checkCommandContexts 报告路径命令的静态回调类型和可确定的上下文不符的位置。
func (s *scan) checkCommandContexts(info *types.Info, paths []string) {
	for _, path := range paths {
		if path == sdkPath {
			continue
		}
		for _, file := range s.syntax[path] {
			ast.Inspect(file, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
				if !ok || selector.Sel.Name != "Handle" {
					return true
				}
				if typ := info.TypeOf(selector.X); typ != nil && isInterfaceType(typ) {
					return true
				}
				selection := info.Selections[selector]
				expected, continuation := commandHandlerContexts(selection)
				if expected == nil {
					return true
				}

				index, receiver := 0, selector.X
				if selection.Kind() == types.MethodExpr {
					index = 1
					receiver = nil
					if len(call.Args) > 1 {
						receiver = call.Args[0]
					}
				}
				signature, ok := commandArgumentType(info, call, index).Underlying().(*types.Signature)
				if !ok {
					return true
				}

				var alternate types.Type
				if !types.Identical(expected, continuation) && !freshCommand(info, receiver) {
					// 变量等接收者可能已在别处调用 Continue，写反时由注册期检查报错。
					alternate = continuation
				}

				actual := "no parameters"
				if signature.Params().Len() != 0 {
					first := signature.Params().At(0).Type()
					if types.Identical(first, expected) || alternate != nil && types.Identical(first, alternate) {
						return true
					}
					actual = types.TypeString(first, (*types.Package).Name)
				}
				want := types.TypeString(expected, (*types.Package).Name)
				if alternate != nil {
					want += " or " + types.TypeString(alternate, (*types.Package).Name)
				}
				s.diagnostic(selector.Sel.Pos(), fmt.Sprintf("command Handle expects first parameter %s, got %s", want, actual))
				return true
			})
		}
	}
}

// commandHandlerContexts 提取 Handle 接收者的静态上下文及 SDK 延续上下文。
func commandHandlerContexts(selection *types.Selection) (types.Type, types.Type) {
	named := sdkMethodReceiver(selection)
	if named == nil || named.Origin().Obj().Name() != "commandRoute" {
		return nil, nil
	}
	continuation := named.Obj().Pkg().Scope().Lookup("ContinuationContext").Type()
	return named.TypeArgs().At(0), types.NewPointer(continuation)
}

// sdkMethodReceiver 读取 SDK 方法声明的接收者类型，保留泛型实参。
func sdkMethodReceiver(selection *types.Selection) *types.Named {
	if selection == nil || selection.Kind() == types.FieldVal {
		return nil
	}
	pkg := selection.Obj().Pkg()
	if pkg == nil || pkg.Path() != sdkPath {
		return nil
	}
	signature := selection.Obj().Type().(*types.Signature)
	receiver := types.Unalias(signature.Recv().Type())
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = types.Unalias(pointer.Elem())
	}
	named, _ := receiver.(*types.Named)
	return named
}

// isInterfaceType 判断接收者是否为接口或指向接口的指针。
func isInterfaceType(typ types.Type) bool {
	if pointer, ok := types.Unalias(typ).(*types.Pointer); ok {
		typ = pointer.Elem()
	}
	_, ok := types.Unalias(typ).Underlying().(*types.Interface)
	return ok
}

// commandArgumentType 从实参列表或一个多返回值实参读取逻辑参数类型。
func commandArgumentType(info *types.Info, call *ast.CallExpr, index int) types.Type {
	if len(call.Args) == 1 {
		if tuple, ok := info.TypeOf(call.Args[0]).(*types.Tuple); ok {
			return tuple.At(index).Type()
		}
	}
	return info.TypeOf(call.Args[index])
}

// freshCommand 判断接收者是否由同一条表达式内的 SDK Command 新建。
func freshCommand(info *types.Info, expr ast.Expr) bool {
	for {
		call, ok := ast.Unparen(expr).(*ast.CallExpr)
		if !ok {
			return false
		}
		method, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if !ok {
			return false
		}
		selection := info.Selections[method]
		if selection == nil || (selection.Kind() != types.MethodVal && selection.Kind() != types.MethodExpr) || selection.Obj().Pkg() == nil || selection.Obj().Pkg().Path() != sdkPath {
			return false
		}
		if method.Sel.Name == "Command" {
			receiver := sdkMethodReceiver(selection)
			return receiver != nil && !isInterfaceType(receiver)
		}
		if selection.Kind() == types.MethodExpr && len(call.Args) > 0 {
			expr = call.Args[0]
			continue
		}
		expr = method.X
	}
}
