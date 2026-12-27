package registry

// SendOptions holds the caller's explicit decorations and receipt settings.
type SendOptions struct {
	Mention            bool
	Quote              bool
	Prefix             string
	ForwardThreshold   int
	ReplyConfig        bool
	ForwardConfig      bool
	KeepSegmentIndexes bool
}
