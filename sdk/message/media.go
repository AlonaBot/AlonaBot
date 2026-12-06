package message

import native "github.com/AlonaBot/AlonaBot/contracts/message"

// Readability 标记入站媒体是否可以读取。
type Readability = native.Readability

// IncomingMedia 携带入站读取令牌、元数据与期限。
type IncomingMedia = native.IncomingMedia

// MediaSource 指定恰好一种媒体来源，MIME 由 Core 补入。
type MediaSource = native.MediaSource

// MediaRef 保存上传媒体的引用、授权范围与期限。
type MediaRef = native.MediaRef

const (
	// Readable 表示可读取。
	Readable = native.Readable
	// Unreadable 表示平台不支持读取。
	Unreadable = native.Unreadable
)
