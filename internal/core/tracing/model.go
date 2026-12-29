package tracing

// captureRow 是追踪库唯一的采集状态记录。追踪库除 executions 外，时刻均为 Unix 纳秒。
// Epoch 标识本追踪库，查询游标据此判断是否仍属于同一个库；Seq 是最近提交的变更序号，各表的 FirstSeq 与 LastSeq 取自它。
// LocationRevision 在日志文件变短或在线清理重置索引时递增，Clean 表示上次采集正常关闭。
type captureRow struct {
	ID                              int
	Version                         int
	Epoch                           string
	Seq, LocationRevision, Observed int64
	Clean                           bool
}

// traceRow 保存一次根调用的摘要。RootSpanID 为 nil 表示根步骤未知，EndedAt 为 nil 表示尚未观察到结束。
// Incomplete 表示存在采集缺口，Expired 表示部分内容已被保留期清理。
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

// spanRow 保存一个调用步骤。TraceID 为 nil 表示归属未知，ParentSpanID 为 nil 表示根步骤或父级未知。
// Accepted、Rejected、Unknown 和 NotAttempted 是平台回执中各类目标的数量，AckCount 是已确认的增量数。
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

// bindingRow 将一个 Session 内的 RPC 调用编号关联到步骤和追踪。
type bindingRow struct {
	SessionID, CallID, SpanID string
	TraceID                   *string
}

// fileRow 保存一个原始日志文件的索引进度，NextOffset 是下次读取的字节偏移。
type fileRow struct {
	FileID     string `gorm:"primaryKey"`
	LocalDay   string
	Volume     int
	NextOffset int64
}

// locationRow 保存一条日志在原始文件中的字节位置及其追踪归属。
// TraceHint 是日志自带、尚待核对的追踪 ID。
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

// gapRow 保存一段采集缺口，Count 为 nil 表示丢失数量未知。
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
