# Read inbound references

`message.ReferenceSegment.Snapshot` optionally supplies the original message as a `*message.ForwardItem`: `Chain` contains text and media, while `Source` and `OccurredAt` retain the author and time supplied by the platform. Telegram includes snapshots for replies in the same chat and topic. Platforms without snapshots can query an original message through the current Context's `ReadNodes`, subject to Adapter support.

Core checks snapshot ownership against the current target at inbound-event, node-query, and PreEvent-response boundaries. Snapshot media uses existing incoming-object registration, Session/target-scoped tokens, and `media.Open`. SDK event and PreEvent round trips preserve snapshots; sending a reference encodes its original-message handle and omits the snapshot. Quoted authors remain content sources; the Actor and permissions come from the current call.

`ReadNodes` can return valid nodes together with an error. Process valid contents before reporting specific missing items. The official Agent takes `/ask` questions from arguments and references from the original event, sharing reference expansion with free conversation. Partial reference reads retain the question, valid contents, and missing-content details with paths. Images use the existing vision and image-caption flows.
