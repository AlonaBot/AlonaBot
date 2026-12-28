package generate

import (
	"fmt"
	"go/types"
	"reflect"

	"github.com/AlonaBot/AlonaBot/internal/shared/payloadschema"
)

// serviceCodecs 加载共享接口的源码类型，沿用扫描目标的标准库类型身份。
func serviceCodecs(importer types.Importer) ([]serviceCodec, error) {
	var codecs []serviceCodec
	for _, codec := range payloadschema.CustomCodecs() {
		pkg, err := importer.Import(codec.Package)
		if err != nil {
			return nil, fmt.Errorf("import service codec: %w", err)
		}
		contract := pkg.Scope().Lookup(codec.Type.Name()).Type().Underlying().(*types.Interface)
		codecs = append(codecs, serviceCodec{codec.Package + "." + codec.Type.Name(), contract})
	}
	return codecs, nil
}

// describeType 从 go/types 读取公共推导器需要的类型信息，数值位宽来自目标平台。
func (b *serviceBuilder) describeType(typ types.Type) payloadschema.Type[types.Type] {
	typ = types.Unalias(typ)
	out := payloadschema.Type[types.Type]{Codec: b.codec(typ)}
	if named, ok := typ.(*types.Named); ok && named.Obj().Pkg() != nil {
		out.Package, out.Name = named.Obj().Pkg().Path(), named.Obj().Name()
	}
	switch value := typ.Underlying().(type) {
	case *types.Basic:
		switch {
		case value.Info()&types.IsBoolean != 0:
			out.Kind = reflect.Bool
		case value.Info()&types.IsString != 0:
			out.Kind = reflect.String
		case value.Kind() == types.Uint8:
			out.Kind, out.Bits = reflect.Uint8, 8
		case value.Info()&types.IsUnsigned != 0:
			out.Kind, out.Bits = reflect.Uint, int(b.sizes.Sizeof(typ)*8)
		case value.Info()&types.IsInteger != 0:
			out.Kind, out.Bits = reflect.Int, int(b.sizes.Sizeof(typ)*8)
		case value.Info()&types.IsFloat != 0:
			out.Kind, out.Bits = reflect.Float64, int(b.sizes.Sizeof(typ)*8)
		}
	case *types.Pointer:
		out.Kind, out.Element = reflect.Pointer, types.Unalias(value.Elem())
	case *types.Slice:
		out.Kind, out.Element = reflect.Slice, types.Unalias(value.Elem())
	case *types.Map:
		key, ok := value.Key().Underlying().(*types.Basic)
		out.Kind, out.Element = reflect.Map, types.Unalias(value.Elem())
		out.StringKey = ok && key.Kind() == types.String
		out.MapKeyHasCodec = b.codec(value.Key()) != ""
	case *types.Struct:
		out.Kind = reflect.Struct
		for index := range value.NumFields() {
			field := value.Field(index)
			out.Fields = append(out.Fields, payloadschema.Field[types.Type]{
				Name: field.Name(), Type: types.Unalias(field.Type()), Tag: reflect.StructTag(value.Tag(index)),
				Exported: field.Exported(), Embedded: field.Embedded(), Position: field.Pos(),
			})
		}
	}
	return out
}

// codec 返回源码类型或其指针实现的首个自定义编码契约。
func (b *serviceBuilder) codec(typ types.Type) string {
	for _, codec := range b.codecs {
		if types.Implements(typ, codec.contract) || types.Implements(types.NewPointer(typ), codec.contract) {
			return codec.name
		}
	}
	return ""
}
