package main

import (
	"embed"
	"html/template"

	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/media"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/render"
)

//go:embed assets/card.css assets/sample.png
var cardAssets embed.FS

//go:embed assets/card.html
var cardHTML string

var card = template.Must(template.New("card").Parse(cardHTML))

// renderCard 将转义后的用户文本与内置样式渲染成图片并自动回复。
func renderCard(c *sdk.CommandContext, args Caption) (message.Content, error) {
	image, err := render.Image(c, render.Request{Template: card, Data: args.Text, Assets: cardAssets})
	if err != nil {
		if errcode.Of(err) == errcode.FailedPrecondition {
			return message.Text(c.T("media.render_settings")), nil
		}
		return nil, err
	}

	return media.Image(c, image.ImageBytes)
}
