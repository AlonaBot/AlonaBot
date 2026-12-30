// Package ai shares the Agent target and media references across model services.
package ai

import "strings"

// AgentTarget resolves to the installed Agent for model calls and media grants.
const AgentTarget = "@agent"

// MediaPart accepts an uploaded ref.Token or an incoming segment's Source.Incoming.Token,
// together with its MIME, byte size and optional filename. Ask, Generate, Run and Transcribe grant read access.
type MediaPart struct {
	Token    string `json:"token,omitempty"` // Required for decisions, generation, runs and transcription; omitted from hook views by the Agent.
	MIME     string `json:"mime"`            // Required for modality selection.
	Size     uint64 `json:"size,omitempty"`
	Filename string `json:"filename,omitempty"`
}

// Modality classifies the MIME major type and treats other types as files.
//
//	modality := part.Modality()
//
// See [Generate text].
//
// [Generate text]: https://alonabot.github.io/en/docs/advanced/llm#generate-text
func (p MediaPart) Modality() string {
	major, _, ok := strings.Cut(p.MIME, "/")
	if ok {
		switch name := strings.ToLower(major); name {
		case "image", "video", "audio":
			return name
		}
	}
	return "file"
}
