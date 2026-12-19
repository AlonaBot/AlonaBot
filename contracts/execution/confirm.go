package execution

// VoidConfirmations 是使确认失效的固定目标，请求体为空对象。从调用生效到结束，
// 同一父调用下等待中和新发起的工具确认均以 CANCELLED 结束；用户已作决定的确认和执行中的工具不受影响。
const VoidConfirmations = "core.tool.confirm.void"
