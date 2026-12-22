package llm

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// SynthesizeServiceName names the Agent speech synthesis service.
const SynthesizeServiceName = "llm.synthesize"

// SynthesizeRequest supplies the text to read aloud and the speech model to use.
type SynthesizeRequest struct {
	Text  string `json:"text"`
	Voice string `json:"voice,omitempty"` // Empty uses the model's configured voice.
	Model string `json:"model"`
}

// SynthesizeResponse holds audio granted to the calling plugin and the model configuration used.
type SynthesizeResponse struct {
	Audio MediaPart `json:"audio"`
	Model string    `json:"model"`
}

// SynthesizeService binds the request and response types for speech synthesis.
var SynthesizeService = rpc.JSON[SynthesizeRequest, SynthesizeResponse](AgentTarget + "/" + SynthesizeServiceName)

// Synthesize asks the Agent to read text aloud.
//
//	response, err := llm.Synthesize(ctx, llm.SynthesizeRequest{Text: "Your train has arrived.", Model: "narrator"})
//	if err != nil {
//		return err
//	}
//	_, err = c.Send(message.Chain{message.Voice(message.MediaSource{MediaRef: response.Audio.Token})})
//	return err
//
// Pass the handler context to send the returned audio directly to the current
// conversation. The Agent validates the text and required model name. A service
// error may accompany a partial response.
func Synthesize(ctx context.Context, req SynthesizeRequest) (SynthesizeResponse, error) {
	return SynthesizeService.Call(ctx, req)
}
