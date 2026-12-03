# Matcher builders and sleep

Plugin, SubPlugin and CommandGroup return `*CommandBuilder` from Command, `*TextBuilder` from Keyword/StartsWith/EndsWith/FullMatch, `*RegexBuilder` from Regex, and `*RawBuilder` from Raw. Every builder supports Permission, Priority, Rule, Continue and Handle. Each fluent method returns its own builder type.

Command alone supports Menu, Alias, Args, Optional, RawTail, Description, UsageKey and Silent. Text/Regex/Raw support ID. Text alone supports IgnoreCase; regular expressions use `(?i)`. Private registration state is shared. Handle ends registration and retains the existing signature checks.

For `message.created`, dispatch runs path commands, the five text matchers above, Agent message events, Raw handlers, and remaining message events in that order. Priority sorts within each stage. Recognized path commands continue to suppress later text matching and Raw handlers. Text matchers that pass their Rules set command consumption, which `NotCommand()` checks. An Agent event Handler can call `StopPropagation()` after successfully registering its conversation continuation to end further dispatch of the original message.

Event `MessageFilter` retains OR semantics for `ToMe`, `ChatTypes`, and wake words; `TriggersConfig` selects `mention/private/wake_word` checks. Multiple Rules use AND, while `Any` uses OR, retaining short-circuiting and errors. `Regex(".*")` remains a text command; a regex executed inside `On(MessageCreated).Rule(...)` follows its event route's order.

Menu opts a command into publication. Publication still depends on the effective primary name being one token and existing permission, Profile, prefix and platform rules. Administrator renaming continues to affect eligibility.

`p.OnSleep(func(context.Context) error)` may be registered once. STOPPING with reason IDLE invokes OnSleep followed by OnStop, using the same original stopping deadline. Errors and panics are logged with their full cause and remaining cleanup proceeds. A callback that ignores cancellation is abandoned when the shared deadline expires. Other stop reasons invoke OnStop. Waking initializes through OnStart and OnReady.
