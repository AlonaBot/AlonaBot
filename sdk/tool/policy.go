// Package tool discovers and invokes registered tools and checks operation policy.
//
// Use the plugin Tool builder for registration. [List] and [Invoke] let
// plugins find and call available tools. [Authorize] and [RequireConfirmation]
// check policy before an operation runs. [SyncOperations] publishes the
// component's declarations, and [OperationPolicies] reads effective policy.
//
// # Operation approval
//
// [Authorize] and [RequireConfirmation] require an active parent invocation.
// An absent or expired parent returns FAILED_PRECONDITION. Both require a
// nonempty operation name, a summary of at most 1024 bytes, and one of the
// [Effect] constants, including [Unspecified]. Invalid input returns INVALID_ARGUMENT.
//
// If Core needs to prompt, it uses the parent invocation's trusted actor
// and default chat. They must belong to the same adapter instance.
// Missing trusted identity or chat, a deny policy, or a user's denial
// returns PERMISSION_DENIED.
//
// See [Register an AI tool].
//
// [Register an AI tool]: https://alonabot.github.io/en/docs/advanced/services#register-an-ai-tool
package tool

// Default sets the policy used when Core has no override.
type Default int

const (
	// DefaultAllow permits direct execution.
	DefaultAllow Default = iota
	// DefaultConfirm requires user confirmation before execution.
	DefaultConfirm
)

// Access controls direct tool access. The zero value is AccessPrivate.
type Access int

const (
	// AccessPrivate permits the owning plugin.
	AccessPrivate Access = iota
	// AccessAllowlist also permits explicitly listed plugins.
	AccessAllowlist
	// AccessPublic permits enabled plugins.
	AccessPublic
)
