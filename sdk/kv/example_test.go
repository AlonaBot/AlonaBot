package kv_test

import (
	"strings"

	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/kv"
)

// Collect every key under a prefix, one page at a time.
func ExampleList() {
	p := sdk.NewPlugin()
	p.Command("subscriptions").Handle(func(c *sdk.CommandContext) error {
		var keys []string
		cursor := ""
		for {
			page, err := kv.List(c, "subscription/", cursor, 100)
			if err != nil {
				return err
			}
			keys = append(keys, page.Keys...)
			if page.Next == "" {
				break
			}
			cursor = page.Next
		}
		return c.Reply(strings.Join(keys, "\n"))
	})
}
