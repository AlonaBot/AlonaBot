package plugintest

import (
	"fmt"
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/pubsub"
)

type publishedNote struct{ Session, Text string }

// TestPubSubDelivery 验证真实 Core 的发布准入、类型化交付与订阅内显式发送。
func TestPubSubDelivery(t *testing.T) {
	publisher, subscriber := sdk.NewPlugin(), sdk.NewPlugin()
	bindings := make(map[*sdk.Plugin]componentresources.Binding)
	for p, id := range map[*sdk.Plugin]string{publisher: "note-publisher", subscriber: "note-subscriber"} {
		bindings[p] = componentresources.Binding{Resources: componentresources.Resources{Manifest: []byte(fmt.Sprintf("id: %s\nname: %s\nversion: 0.1.0\nauthor: AlonaBot\nrole: plugin\nsource: github.com/AlonaBot/AlonaBot\n", id, id))}}
	}
	notes := pubsub.Topic[publishedNote]("note-publisher/note")
	type delivery struct {
		call *sdk.SubscriptionContext
		note publishedNote
		err  error
	}
	done := make(chan delivery, 1)
	subscriber.Subscribe(notes).Handle(func(c *sdk.SubscriptionContext, note publishedNote) error {
		_, err := c.SendTo(note.Session, message.Text(note.Text))
		done <- delivery{call: c, note: note, err: err}
		return err
	})
	publisher.Command("publish").Handle(func(c *sdk.CommandContext) error {
		id, err := notes.Publish(c, publishedNote{Session: c.Session(), Text: "published note"})
		if err != nil {
			return err
		}
		if id == "" {
			return fmt.Errorf("publish returned an empty event ID")
		}
		return nil
	})
	test := New(t).Plugin(publisher).Plugin(subscriber)
	test.bindings = bindings
	h := test.Start()
	result := h.Text(Group("room"), User{ID: "alice"}, "/publish")
	for _, outcome := range result.Outcomes {
		if outcome.Err != nil {
			t.Fatal(outcome.Err)
		}
	}
	var got delivery
	select {
	case got = <-done:
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
	if got.err != nil {
		t.Fatal(got.err)
	}
	select {
	case <-got.call.Done():
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
	sends := h.TakeBackgroundSends()
	if len(sends) != 1 || sends[0].Text() != got.note.Text || sends[0].To != got.note.Session {
		t.Fatalf("subscription send = %+v, delivery = %+v", sends, got.note)
	}
	if _, err := got.call.SendTo(got.note.Session, message.Text("expired")); errcode.Of(err) != errcode.FailedPrecondition {
		t.Fatalf("expired subscription send: %v", err)
	}
}
