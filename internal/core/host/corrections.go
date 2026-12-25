package host

import (
	"encoding/json"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

// ConfigCorrections 校验组件返回的校正记录，清除秘密字段及相关容器的原值。
// 就地更新已校验记录的 OriginalJson，其余字段保留。失败时先前记录可能已脱敏，返回 nil 与错误。
func ConfigCorrections(records []*pb.ConfigCorrection, secretPaths [][]string) ([]configschema.Correction, error) {
	corrections := make([]configschema.Correction, 0, len(records))
	for _, record := range records {
		// 1. 校验 SDK 提交的校正路径、原因及原值格式。
		reason := configschema.CorrectionReason(record.GetReason())
		if !strings.HasPrefix(record.GetPath(), "$") ||
			(reason != configschema.CorrectionConverted && reason != configschema.CorrectionReset && reason != configschema.CorrectionRemoved) ||
			(record.GetOriginalJson() != "" && !json.Valid([]byte(record.GetOriginalJson()))) {
			return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: "invalid config correction"}
		}

		// 2. 先遮盖与秘密路径相交的原值，再回填协议记录并收集校正结果。
		correction := configschema.Correction{Path: record.Path, Reason: reason, Old: json.RawMessage(record.OriginalJson)}

		RedactConfigCorrection(&correction, secretPaths)
		record.OriginalJson = string(correction.Old)
		corrections = append(corrections, correction)
	}
	return corrections, nil
}

// RedactConfigCorrection 就地移除秘密字段、其上级容器和下级路径的校正原值。
func RedactConfigCorrection(correction *configschema.Correction, secretPaths [][]string) {
	// Schema 字段与模板键不含点号；数组下标独占一段，与 * 对应。
	parts := strings.FieldsFunc(strings.TrimPrefix(correction.Path, "$"), func(c rune) bool { return c == '.' || c == '[' || c == ']' })
	for _, secret := range secretPaths {
		shared := true
		for i := 0; i < min(len(parts), len(secret)); i++ {
			if secret[i] != "*" && secret[i] != parts[i] {
				shared = false
				break
			}
		}
		if shared {
			correction.Old = nil
			break
		}
	}
}
