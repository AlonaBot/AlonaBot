package message_test

import (
	"fmt"

	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// ExampleChain_GetSegments selects inline images without making a platform request.
func ExampleChain_GetSegments() {
	chain := message.Chain{message.Text("A diagram"), message.ImageURL("https://example.com/diagram.png")}
	images := chain.GetSegments[message.ImageSegment]()
	fmt.Println(images[0].Source.HTTPSURL)
	// Output: https://example.com/diagram.png
}
