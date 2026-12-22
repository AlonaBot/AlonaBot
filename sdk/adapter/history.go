package adapter

import "github.com/AlonaBot/AlonaBot/sdk/internal/adapterhost"

// HistoryReader reads pages from the platform rather than Core's archive.
// Report unsupported chat types without requesting records. Use the request's
// session, half-open time bounds and limit, and return the platform cursor for
// the next call. Preserve records already read when returning an error.
//
// See [Platform history retrieval].
//
// [Platform history retrieval]: https://alonabot.github.io/en/docs/develop/adapter-messaging#history-reader
type HistoryReader = adapterhost.HistoryReader
