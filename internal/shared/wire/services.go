package wire

import (
	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

const (
	// ServiceDiscover 查询按调用身份过滤的有效服务。
	ServiceDiscover = "core.service.discover"
	// ServiceStreamCall 保持流式服务初始调用在途。
	ServiceStreamCall = "core.service.stream.call"
	// ServiceStreamEmit 从提供方接收当前调用的增量。
	ServiceStreamEmit = "core.service.stream.emit"
	// ServiceStreamDelta 向调用方 SDK 交付增量并等待确认。
	ServiceStreamDelta = "sdk.service.stream.delta"
)

// ServiceSend 指定 Core 的消息发送服务；固定服务名不含 /，与插件路由目标分离。
const ServiceSend = "core.send"

// ServiceRenderSettings 查询当前 Session 可用的渲染服务设置。
const ServiceRenderSettings = "core.render.settings"

const (
	// ServiceAdapterInstanceStart 启动一个账号实例。
	ServiceAdapterInstanceStart = "adapter.instance.start"
	// ServiceAdapterInstanceStop 停止一个账号实例。
	ServiceAdapterInstanceStop = "adapter.instance.stop"
	// ServiceAdapterSend 向账号实例提交消息发送。
	ServiceAdapterSend = adapterops.SendRPC
	// ServiceCoreAdapterDeliver 向 Core 交付实例事件与游标。
	ServiceCoreAdapterDeliver = "core.adapter.deliver"
	// ServiceCoreAdapterCursor 保存实例的接收游标。
	ServiceCoreAdapterCursor = "core.adapter.cursor"
	// ServiceCoreAdapterStatus 上报实例致命错误。
	ServiceCoreAdapterStatus = "core.adapter.status"
)

// ServiceMediaBeginUpload 指定媒体上传的声明与预留服务。
const ServiceMediaBeginUpload = "core.media.begin_upload"

// ServiceMediaWriteChunk 指定媒体顺序分块服务。
const ServiceMediaWriteChunk = "core.media.write_chunk"

// ServiceMediaCommitUpload 指定媒体校验与引用签发服务。
const ServiceMediaCommitUpload = "core.media.commit_upload"

// 会话服务按调用插件身份隔离数据，允许无父调用链的请求。
const (
	// ServiceConversationAppend 指定会话条目追加服务。
	ServiceConversationAppend = "core.conversation.append"
	// ServiceConversationList 指定会话条目分页读取服务。
	ServiceConversationList = "core.conversation.list"
	// ServiceConversationClear 指定会话清除服务。
	ServiceConversationClear = "core.conversation.clear"
)

// ServiceBusPublish 指定 Event Bus 的发布准入服务。
const ServiceBusPublish = "core.bus.publish"

// ServiceAdapterMediaRead 指定 Adapter 平台文件的分块读取服务。
const ServiceAdapterMediaRead = adapterops.MediaReadRPC

// ServiceMediaRead 指定 Core 媒体令牌的分块读取服务。
const ServiceMediaRead = "core.media.read"

// ServiceMediaGrant 指定 Core 媒体读取及指定目标发送的授权服务。
const ServiceMediaGrant = "core.media.grant"

// ServiceToolList 指定调用插件可调用的工具目录服务。
const ServiceToolList = "core.tool.list"

// ServiceEdit 指定 Core 的消息编辑服务。
const ServiceEdit = "core.edit"

// ServiceAdapterEdit 向账号实例提交消息编辑。
const ServiceAdapterEdit = adapterops.EditRPC

// ServiceDelete 指定 Core 的消息撤回服务。
const ServiceDelete = "core.delete"

// ServiceAdapterDelete 向账号实例提交消息撤回。
const ServiceAdapterDelete = adapterops.DeleteRPC

// ServiceAdapterDiscover 查询指定目标的适配器目录与注册代次。
const ServiceAdapterDiscover = "core.adapter.discover"

// ServiceAction 指定 Core 的平台动作服务。
const ServiceAction = "core.action"

// ServiceAdapterAction 向账号实例提交已声明的平台动作。
const ServiceAdapterAction = "adapter.action"

// ServiceMediaURL 为本次发送的只读媒体令牌签发临时 URL。
const ServiceMediaURL = "core.media.url"

// ServiceAdapterCommandsSync 替换账号实例的命令菜单。
const ServiceAdapterCommandsSync = adapterops.SyncRPC

// ServiceContinuationStart 登记父 Handler 成功结束后的延续调用。
const ServiceContinuationStart = "core.continuation.start"

// ServiceWait 等待延续调用所属用户在原会话的下一条消息。
const ServiceWait = "core.wait"

// ServiceToolInvoke 指定沿父调用链执行工具的服务。
const ServiceToolInvoke = "core.tool.invoke"

// ServiceToolTerminate 记录当前工具请求结束本轮的意图。
const ServiceToolTerminate = "core.tool.terminate"

// ServiceToolConfirm 指定操作的用户确认服务。
const ServiceToolConfirm = "core.tool.confirm"

// ServiceToolSyncOperations 指定组件动态同步操作目录的服务。
const ServiceToolSyncOperations = "core.tool.sync_operations"

// ServiceToolOperationPolicies 指定查询调用插件操作生效策略的服务。
const ServiceToolOperationPolicies = "core.tool.operation_policies"

// ServiceTaskSet 创建或替换动态实例。
const ServiceTaskSet = "core.task.set"

// ServiceTaskCancel 取消动态实例与在途调用。
const ServiceTaskCancel = "core.task.cancel"

// ServiceTaskList 分页列出动态实例。
const ServiceTaskList = "core.task.list"

// ServiceJobPause 暂停静态任务。
const ServiceJobPause = "core.job.pause"

// ServiceJobResume 恢复静态任务。
const ServiceJobResume = "core.job.resume"

// ServiceJobStatus 查询静态任务状态。
const ServiceJobStatus = "core.job.status"

// ServiceLogSetLevel 更新当前 SDK Session 的日志级别。
const ServiceLogSetLevel = "sdk.log.set_level"

// ServiceCommandList 查询父调用的 Actor 在默认目标中可用的路径命令。
const ServiceCommandList = "core.command.list"

// ServiceCommandAvailability 向命令提供方批量查询路径命令的动态可用性。
const ServiceCommandAvailability = "sdk.command.availability"

// ServiceToolVisibility 向工具提供方批量查询本次调用的常驻可见性。
const ServiceToolVisibility = "sdk.tool.visibility"

// ServicePackageList 查询已安装包，要求父调用的 Actor 为管理员。
const ServicePackageList = "core.package.list"

// ServicePackageInstall 按 GitHub 来源安装包，要求父调用的 Actor 为管理员。
const ServicePackageInstall = "core.package.install"

// ServicePackageUpdate 将已安装包更新到来源的最新发布，要求父调用的 Actor 为管理员。
const ServicePackageUpdate = "core.package.update"

// ServiceProfileList 列出全部配置文件。
const ServiceProfileList = "core.profile.list"

// ServiceProfileCurrent 查询默认目标的配置文件。
const ServiceProfileCurrent = "core.profile.current"

// ServiceProfileAssign 指定默认目标的配置文件。
const ServiceProfileAssign = "core.profile.assign"

// ServiceProfileSet 写入调用插件的配置文件字段。
const ServiceProfileSet = "core.profile.set"

// ServiceProfileSetAgent 由 Agent 管理命令切换当前配置文件的 Agent 开关。
const ServiceProfileSetAgent = "core.profile.set_agent"

// ServiceProfileCheckAgent 检查 Agent 后台任务指定的目标会话。
const ServiceProfileCheckAgent = "core.profile.check_agent"

// ServiceProfileReplaceField 原子清空或替换调用插件的 profile 字段在全部配置中的匹配引用。
const ServiceProfileReplaceField = "core.profile.replace_field"

// ServiceProfileSetOverrides 整体更新 SDK 的有效覆盖集合。
const ServiceProfileSetOverrides = "sdk.profile.set_overrides"

// ServiceConfigPrepare 准备有效配置并判定应用方式。
const ServiceConfigPrepare = "sdk.config.prepare"

// ServiceConfigApply 执行已准备的配置更新。
const ServiceConfigApply = "sdk.config.apply"

// ServiceConfigDiscard 丢弃尚未应用的候选。
const ServiceConfigDiscard = "sdk.config.discard"

// ServiceConfigStatus 查询原 Session 的配置操作记录。
const ServiceConfigStatus = "sdk.config.status"

// ServiceReadNodes 查询合并转发的完整递归节点。
const ServiceReadNodes = "core.message.read_nodes"

// ServiceAdapterReadNodes 从指定 Adapter 实例查询合并转发。
const ServiceAdapterReadNodes = adapterops.NodesRPC

// ServiceAdapterCommandMenu 对指定菜单位置执行 set、get 或 delete。
const ServiceAdapterCommandMenu = adapterops.MenuRPC

// ServiceCommandMenu 提供受准入控制的手动菜单及同步状态入口。
const ServiceCommandMenu = "core.command.menu"

// ServiceAdapterOperations 查询实例当前实现的标准接口与平台动作。
const ServiceAdapterOperations = "adapter.operations"

// ServiceDescribeMessage 查询目标实例的出站消息描述。
const ServiceDescribeMessage = "core.message.describe"

// ServiceAdapterCheckMessage 调用实例可选的只读组合预检。
const ServiceAdapterCheckMessage = adapterops.CheckMessageRPC

// ServiceConfigPatch 更新调用组件的基础配置或指定配置方案。
const ServiceConfigPatch = "core.config.patch"

// ConfigPatchSchemaVersion 让只认识基础配置的旧 Core 在解码前拒绝指定方案的写入。
func ConfigPatchSchemaVersion(presetID string) uint32 {
	const presetVersion = 2
	if presetID == "" || presetID == "default" {
		return validate.SchemaVersion
	}
	return presetVersion
}

// ServiceComponentSkills 供当前 Agent 查询组件技能与指定版本的资源。
const ServiceComponentSkills = "core.component.skills"
