# Names and constants

## Names

Domain concept names follow the [glossary](../concepts/glossary.md) so readers can map code to the same concepts; code, comments and documents use its terms.

- Name new concepts and add them to the glossary before implementing them. Use one name per concept throughout the project.
- Avoid vague generic names/suffixes: Kind, Type (universal discriminators), Info, Data, Item, Object, Manager, Helper, Util, Common, Misc, Impl. Prefer actual roles, e.g. Phase, Mode, Source, Status, Registry, Store.
- Spell out Deps/Cfg/Mgr/Svc/Msg/Req/Resp/Tmp/Val. Conventional Go short locals (ctx, err, ok, i, n, msg, req, env) used within a few lines and one/two-letter receivers are allowed. Fields/exported names/wider scopes use full words. Keep ID/URL/HTTP initialisms uppercase.
- Package names are short lowercase nouns; avoid util/common/base/types.
- Generated protocol names (pb.FrameKind/pb.RouteKind) follow .proto without Go aliases. New Go types avoid generic Kind suffixes.

## Name meaningful values

- Name meaningful numbers/strings: lengths/caps/timeouts/exit codes/filenames/addresses/service names. Contract values belong in enforcing packages with comments pointing to their documented behavior.
- Define once; reference/derive elsewhere, e.g. fmt.Sprintf for regex bounds, strconv.Itoa for string forms.
- Bare 0/1 without business meaning, standard-library parameters (net.Dial("tcp",...)) and expected contractual test values need no names.
