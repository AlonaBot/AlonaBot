package tracing

type captureRow struct {
	ID                              int
	Version                         int
	Epoch                           string
	Seq, LocationRevision, Observed int64
	Clean                           bool
}

type traceRow struct {
	TraceID               string `gorm:"primaryKey"`
	RootSpanID            *string
	EventID, EventType    string
	RootCategory          Category
	Title, Source, Target string
	StartedAt, ObservedAt int64
	EndedAt               *int64
	Status                Status
	Reason                string
	Incomplete, Expired   bool
	FirstSeq, LastSeq     int64
}

type spanRow struct {
	SpanID                                    string `gorm:"primaryKey"`
	TraceID, ParentSpanID                     *string
	Category                                  Category
	Operation, Name, Source, Target           string
	StartedAt, ObservedAt                     int64
	EndedAt                                   *int64
	Status                                    Status
	ErrorCode                                 int32
	Reason                                    string
	Partial                                   bool
	Phase, MatchedEventID                     string
	AckCount                                  uint64
	Receipt                                   int32
	Accepted, Rejected, Unknown, NotAttempted uint32
	TraceLinkReason                           string
	FirstSeq, LastSeq                         int64
}

type bindingRow struct {
	SessionID, CallID, SpanID string
	TraceID                   *string
}

type fileRow struct {
	FileID     string `gorm:"primaryKey"`
	LocalDay   string
	Volume     int
	NextOffset int64
}

type locationRow struct {
	RecordID                     string `gorm:"primaryKey"`
	FileID, LocalDay             string
	Volume                       int
	Offset, Length, LoggedAt     int64
	Source, InstanceID           string
	Level                        int
	TraceID, SpanID              *string
	SessionID, CallID, TraceHint string
	FirstSeq, LastSeq            int64
}

type gapRow struct {
	ID               int64
	Reason           string
	FromTime, ToTime int64
	Count            *uint64
	TraceID, FileID  *string
	FirstSeq         int64
}

// textPointer 表示持久化身份中的空值或已知字符串。
func textPointer(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
