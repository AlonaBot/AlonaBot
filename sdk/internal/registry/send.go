package registry

// SendOptions holds the adapter instance and receipt settings for a send.
type SendOptions struct {
	Via                           string
	RequireOriginalSegmentIndexes bool
}

// SendOption configures a message send.
type SendOption interface{ applySend(*SendOptions) }

// TargetOption selects an adapter instance for a send, query, or action.
type TargetOption struct{ instanceID string }

// Via returns an option that selects instanceID.
func Via(instanceID string) TargetOption { return TargetOption{instanceID} }

// applySend selects the same instance when the option is used for a send.
func (v TargetOption) applySend(o *SendOptions) { o.Via = v.instanceID }

// OriginalSegmentIndexes requests receipt attribution to the input segments.
type OriginalSegmentIndexes struct{}

// applySend adds the receipt attribution requirement to the send.
func (OriginalSegmentIndexes) applySend(o *SendOptions) { o.RequireOriginalSegmentIndexes = true }

// SendingOptions applies options in call order.
func SendingOptions(opts []SendOption) SendOptions {
	var options SendOptions
	for _, opt := range opts {
		opt.applySend(&options)
	}
	return options
}

// TargetInstance returns the last selected adapter instance, or an empty string for the default.
func TargetInstance(opts []TargetOption) string {
	if len(opts) == 0 {
		return ""
	}
	return opts[len(opts)-1].instanceID
}
