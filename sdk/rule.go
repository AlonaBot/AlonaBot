package sdk

import (
	"github.com/AlonaBot/AlonaBot/sdk/internal/rules"
)

// Rule 在本次调用中判断是否执行 Handler，错误交由调用边界处理。
type Rule func(*RuleContext) (bool, error)

// checkRules 拒绝 nil Rule，并报告首个无效条件在注册链中的位置。
func checkRules(values []Rule) error { return rules.Check(values) }
