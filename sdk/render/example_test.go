package render_test

import (
	"html/template"
	"testing/fstest"

	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/media"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/render"
)

// ExampleImage registers a command that renders a template and replies with the image.
func ExampleImage() {
	p := sdk.NewPlugin()
	card := template.Must(template.New("card").Parse(`<link rel="stylesheet" href="card.css"><h1>{{.}}</h1>`))
	assets := fstest.MapFS{"card.css": {Data: []byte("h1 { color: navy; }")}}

	p.Command("card").Handle(func(c *sdk.CommandContext, name string) (message.Content, error) {
		img, err := render.Image(c, render.Request{Template: card, Data: name, Assets: assets})
		if err != nil {
			return nil, err
		}
		return media.Image(c, img.ImageBytes)
	})
}
