package commands

import (
	"EverythingSuckz/fsb/config"
	"github.com/celestix/gotgproto/ext"
	"github.com/celestix/gotgproto/types"
	"github.com/gotd/td/tg"
	"testing"
)

func TestPrivateIncomingOnly(t *testing.T) {
	c := config.ValueOf
	c.AllowedUsers = []int64{123}
	msg := &tg.Message{ID: 1, PeerID: &tg.PeerUser{UserID: 123}, Media: &tg.MessageMediaDocument{}}
	u := &ext.Update{EffectiveMessage: types.ConstructMessage(msg)}
	if id, ok := authorize(u, "submission"); !ok || id != 123 {
		t.Fatal("valid sender")
	}
	// A denied handler must return before touching even a Telegram context.
	reject := func() {
		if _, ok := authorize(u, "submission"); ok {
			t.Fatal("accepted submission")
		}
		sendLink(nil, u)
		start(nil, u)
	}
	msg.FromID = &tg.PeerUser{UserID: 456}
	reject()
	msg.FromID = nil
	msg.PeerID = &tg.PeerChat{ChatID: 123}
	reject()
	msg.PeerID = &tg.PeerUser{UserID: 456}
	reject()
	msg.PeerID = &tg.PeerUser{UserID: 123}
	msg.Out = true
	reject()
	msg.Out = false
	c.Lockdown = true
	reject()
	c.Lockdown = false
	c.AllowedUsers = nil
	reject()
}
