package llm_test

import (
	"fmt"

	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/llm"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// ExampleGenerate_media passes a received image to the Agent under a read grant.
func ExampleGenerate_media() {
	p := sdk.NewPlugin()
	p.Command("describe").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		images, err := c.GetSegments[message.ImageSegment]()
		if err != nil {
			return nil, err
		}
		for _, image := range images {
			if src := image.Source.Incoming; src != nil {
				response, err := llm.Generate(c, llm.Request{Messages: []llm.Message{{
					Role: llm.RoleUser, Text: "Describe the image.",
					Media: []llm.MediaPart{{Token: src.Token, MIME: src.MIME, Size: src.Size}},
				}}})
				if err != nil {
					return nil, err
				}
				return message.Text(response.Text), nil
			}
		}
		return message.Text("Attach an image."), nil
	})
}

// ExampleMediaPart shows how an upload's MIME type selects the input modality.
func ExampleMediaPart() {
	part := llm.MediaPart{MIME: "application/pdf", Filename: "report.pdf"}
	fmt.Println(part.Modality())
	// Output: file
}
