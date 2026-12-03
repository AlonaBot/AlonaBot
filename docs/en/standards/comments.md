# Package docs and comments

## Package documentation

Write package documentation once, usually doc.go/main package file directly above package. Follow standard Go: begin “Package x” explaining responsibility, then blank // paragraphs for scope/exclusions/relevant behavior. Git owns author/date metadata.

```go
// Package wire 实现 Core 与 SDK 共用的协议运行时：帧编解码、传输与 Session 调用引擎。
//
// 每帧由 4 字节 big-endian 载荷长度和 Protobuf Envelope 组成，长度范围为 1～4,194,304 字节；
// TCP 与 stdio 使用相同的编码。帧格式见 protocol definitions。
package wire
```

- Other file headers omit comments: package-adjacent comments merge into godoc, and isolated file descriptions drift. File names should explain contents; unclear names usually need renaming/reorganization.
- Multi-file/type packages add a composition paragraph linking main types/entries, e.g. [Session]/[Conn], for godoc navigation/gopls rename diagnostics.
- main documentation starts with the command, e.g. “alonabot starts AlonaBot Core.”
- go:build goes first, blank line then package docs/package. Preserve cgo/go:generate directive placement.
- .proto begins with a comment before syntax describing its payloads/relevant behavior.
- Generated headers stay generator-owned; edit .proto/generator for additions.
- Workflows/scripts/configuration allowing comments get a one-line purpose header.

## Comments

### Documentation comments

Document exported types/functions/methods/constants/variables. Begin with the identifier, then behavior/guarantees and needed side effects/errors/cancellation/concurrency/zero semantics.

```go
// Budget 限制所有 Session 合计的在途载荷字节数。
type Budget struct { ... }

// Reserve 占用 n 字节；余量不足时立即返回 false，不等待。
func (b *Budget) Reserve(n int64) bool
```

Function and method comments describe behavior, not a definitional “X is…”. Types, constants and variables may use one definitional sentence that says what they represent, such as “Candidate 是通过预检、仍在暂存目录中的安装包”. No doc comment opens with a generic “this function/method/used to”:

```go
// Reserve 是占用预算的函数。      ← 不这样写
// 用于占用预算。                 ← 不这样写
```

Private names/signatures need no redundant comments; explain preconditions/order/nonobvious tradeoffs when present.

### Types and fields

Type comments state meaning/invariants. Field comments add hidden units/zero/default/optional/lock/ownership/lifetime meaning only; short explanations may be inline.

```go
// StopTiming 规定一次插件停用的时间预算。
type StopTiming struct {
	Drain time.Duration // 冻结新调用后，留给已有调用结束的最长时间
	Total time.Duration // 从开始停用到进程树必须结束的总时间
}

type Budget struct {
	mu   sync.Mutex
	used int64 // 已占用字节，由 mu 保护
	max  int64
}
```

### Step comments

For distinct stages, put // 1., // 2. immediately before the relevant stage to explain purpose/order. Number stages rather than statements; skip simple functions/getters/forwarders. Avoid opening tables of contents; update numbering with logic. Numbers start at 1 and increase by one; a branch or callback that starts its own sequence restarts at 1, and a callback may also continue the outer numbering, such as later steps inside a transaction callback.

```go
func (s *Session) Call(ctx context.Context, req Request) (Response, error) {
	// 1. 计算有效期限：取请求期限与 ctx 期限中较早者。
	...

	// 2. 先占准入预算，不足时立即失败，不排队等待。
	...

	// 3. 等待响应；ctx 结束时先返回，再尽力通知对端取消。
	select { // 两个分支谁先到就用谁
	...
}
```

### Blank lines and blocks

- Separate statement groups that do different things with one blank line, with or without a comment; keep the statements of one task together, such as an assignment and its `if err != nil`.
- Step comments and comments that introduce code sit directly on that code with no blank line between them. Put one blank line before the comment, except when the previous line ends with `{`, `(` or a label colon (`case`, `default` or a goto label).
- A large group of top-level declarations with one purpose may be wrapped in `//region <summary>` and `//endregion` for IDE folding; the summary states what the group covers. Keep a blank line between a marker and any doc comment or declaration so it is not read as documentation. Inside functions, use step comments rather than regions.

### Write for engineers with basic Go

- Briefly explain nonobvious select/channel closure/atomic/lock order/goroutine handover choices beside the code.
- Complex state machines/call engines/recovery get a multiline package/type overview: states, ownership and order. Avoid repeating it locally.
- Omit line-by-line restatements and comments on every assignment/if err/return.
- Promise only implemented concurrency/atomicity/idempotence/retry guarantees.
- A comment that introduces a block (including a step comment) first states what the block achieves, then the caveats: failure behavior, ordering requirements, concurrency or cancellation effects. State the result, such as “delete this candidate's generation and database”, not a statement-by-statement restatement.
- Nouns in comments use the [glossary](../concepts/glossary.md) terms. For a concept not in it, use plain wording a developer new to the project can follow instead of a coinage only the author understands; add a recurring concept to the glossary. Authors forget their own context within months, so write for a new developer.

### Describe behavior rather than progress

Comments/errors explain current behavior/limits/reasons, without PLAN slices/goals/task numbers or implementation milestones. Say “X is not yet supported” directly. Temporary choices use shortcut: <limitation>, <replacement condition>, e.g. replace when a stable route_id generator exists. Link current guides/protocol source where relevant.
