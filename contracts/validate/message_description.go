package validate

import (
	"encoding/json"
	"errors"

	contractmessage "github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/google/jsonschema-go/jsonschema"
)

// messageDeclarations 校验标准格式声明，再按全部扩展名称校验组合规则。
func messageDeclarations(d *pb.AdapterDescriptor) error {
	// 1. 校验标准格式的唯一性、支持状态、来源、限额及可选 Schema 和例子。
	standard := standardMessageFormats()
	formats := make(map[string]bool)
	for _, f := range d.GetMessageFormats() {
		if !standard[f.GetName()] || f.GetVersion() != 1 {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid standard message format %q version %d", f.GetName(), f.GetVersion())
		}
		if formats[f.Name] {
			return errf(pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, "duplicate message format %q", f.Name)
		}
		formats[f.Name] = true
		if _, ok := pb.SupportStatus_name[int32(f.Status)]; !ok {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid message format %q status", f.Name)
		}
		if f.AdapterId != "" && f.AdapterId != d.AdapterId {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "message format %q adapter does not match registration", f.Name)
		}
		for _, source := range f.Sources {
			switch contractmessage.MediaSourceName(source) {
			case contractmessage.SourceHTTPSURL, contractmessage.SourceMediaRef, contractmessage.SourceIncoming, contractmessage.SourceInlineBase64, contractmessage.SourcePlatformFile:
			default:
				return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid message format %q source %q", f.Name, source)
			}
		}
		for _, limit := range []*pb.TextLimit{f.TextLimit, f.ButtonLabelLimit} {
			if limit == nil {
				continue
			}
			if limit.Max == 0 || limit.Unit < pb.TextUnit_TEXT_UNIT_UTF16_CODE_UNITS || limit.Unit > pb.TextUnit_TEXT_UNIT_BYTES {
				return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid message format %q text limit", f.Name)
			}
		}
		if f.SchemaJson != "" {
			var schema jsonschema.Schema
			if err := json.Unmarshal([]byte(f.SchemaJson), &schema); err != nil {
				return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "parse message format %q schema: %v", f.Name, err)
			}
			if _, err := schema.Resolve(nil); err != nil {
				return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "resolve message format %q schema: %v", f.Name, err)
			}
		}
		if f.ExampleJson != "" && !IsJSONObject([]byte(f.ExampleJson)) {
			return errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "message format %q example must be a JSON object", f.Name)
		}
	}

	// 2. 标准格式通过后，独立检查组合规则的身份与引用。
	return MessageCombinations(d)
}

// standardMessageFormats 返回协议允许的标准格式名称集合，供格式与组合校验共享。
func standardMessageFormats() map[string]bool {
	return map[string]bool{"text": true, "markdown": true, "image": true, "video": true, "voice": true, "file": true, "mention": true, "quote": true, "forward": true, "buttons": true}
}

// MessageCombinations 汇总组合的必填字段、重复、格式引用和示例错误；只读取扩展身份，不复验 Schema。
func MessageCombinations(d *pb.AdapterDescriptor) error {
	// 1. 以标准格式和全部已声明扩展名称建立引用集合。
	standard := standardMessageFormats()
	for _, extension := range d.Extensions {
		standard[extension.Name] = true
	}

	// 2. 独立检查每条规则，保留各名称引用与示例的失败原因。
	var failures []error
	combinations := make(map[string]bool)
	for _, rule := range d.GetMessageCombinations() {
		if rule.GetName() == "" || len(rule.GetFormats()) == 0 || rule.GetDescription() == "" {
			failures = append(failures, errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "message combination requires name, formats and description"))
		}
		if combinations[rule.Name] {
			failures = append(failures, errf(pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, "duplicate message combination %q", rule.Name))
		}
		combinations[rule.Name] = true

		for _, name := range rule.Formats {
			if !standard[name] {
				failures = append(failures, errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "message combination %q references unknown format %q", rule.Name, name))
			}
		}
		if rule.ExampleJson != "" && !IsJSONObject([]byte(rule.ExampleJson)) {
			failures = append(failures, errf(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "message combination %q example must be a JSON object", rule.Name))
		}
	}
	return errors.Join(failures...)
}
