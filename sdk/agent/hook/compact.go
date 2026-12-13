package hook

// CompactTrigger identifies what initiated compaction.
type CompactTrigger string

const (
	// CompactAuto marks compaction to fit a model window.
	CompactAuto CompactTrigger = "auto"
	// CompactManual marks /compact outside a run. Meta.Session is set and RunID is empty.
	CompactManual CompactTrigger = "manual"
)

// CompactMode identifies how records leave the working context.
type CompactMode string

const (
	// CompactSummary replaces records with a model summary.
	CompactSummary CompactMode = "summary"
	// CompactTrim drops records without using focus or producing a summary.
	CompactTrim CompactMode = "trim"
)

// CompactRecord carries only text, with placeholders for media and concise tool summaries.
type CompactRecord struct {
	Speaker string `json:"speaker,omitempty"`
	Role    Role   `json:"role"`
	Text    string `json:"text"`
}

// CompactFocus associates one earlier contribution with its authenticated plugin.
type CompactFocus struct {
	PluginID string `json:"plugin_id"`
	Text     string `json:"text"`
}

// CompactInput describes one selection, which may recur with different records on model fallback.
type CompactInput struct {
	Meta          Meta            `json:"meta"`
	Trigger       CompactTrigger  `json:"trigger"`
	Mode          CompactMode     `json:"mode"`
	Records       []CompactRecord `json:"records"`
	Focus         string          `json:"focus,omitempty"`         // User's /compact focus.
	Contributions []CompactFocus  `json:"contributions,omitempty"` // Earlier plugins in hook order.
}

// CompactPatch appends one focus paragraph under the caller's identity. Empty adds nothing.
type CompactPatch struct {
	AppendFocus string `json:"append_focus,omitempty"`
}

// CompactOutcome reports only records removed by a published checkpoint.
type CompactOutcome struct {
	Meta    Meta            `json:"meta"`
	Trigger CompactTrigger  `json:"trigger"`
	Mode    CompactMode     `json:"mode"`
	Records []CompactRecord `json:"records"`
	Summary string          `json:"summary"` // Empty for CompactTrim.
}
