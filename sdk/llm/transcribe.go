package llm

import (
	"context"
	"fmt"

	"github.com/AlonaBot/AlonaBot/sdk/media"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// TranscribeServiceName names the Agent speech recognition service.
const TranscribeServiceName = "llm.transcribe"

// TranscribeRequest identifies the audio and speech recognition model.
type TranscribeRequest struct {
	Audio MediaPart `json:"audio"`
	Model string    `json:"model"`
}

// TranscribeResponse holds the transcript and the model configuration used.
type TranscribeResponse struct {
	Text  string `json:"text"`
	Model string `json:"model"`
}

// TranscribeService binds the transcription types. Use [Transcribe] to grant audio access.
var TranscribeService = rpc.JSON[TranscribeRequest, TranscribeResponse](AgentTarget + "/" + TranscribeServiceName)

// Transcribe asks the Agent to turn a voice message into text.
//
//	response, err := llm.Transcribe(ctx, llm.TranscribeRequest{
//		Audio: llm.MediaPart{Token: ref.Token, MIME: ref.MIME}, Model: "dictation",
//	})
//	if err != nil {
//		return err
//	}
//	return c.Reply(response.Text)
//
// Transcribe grants the Agent read access without changing the caller's Audio.
// A grant error stops the call. The Agent validates the audio and the required
// model name. A service error may accompany a partial transcript.
func Transcribe(ctx context.Context, req TranscribeRequest) (TranscribeResponse, error) {
	// 1. Grant access on the request copy.
	token, err := media.Grant(ctx, req.Audio.Token, AgentTarget)
	if err != nil {
		return TranscribeResponse{}, fmt.Errorf("grant transcription audio: %w", err)
	}
	req.Audio.Token = token

	// 2. Send the Agent its own token.
	return TranscribeService.Call(ctx, req)
}
