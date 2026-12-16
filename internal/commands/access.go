package commands

import (
	"EverythingSuckz/fsb/config"
	"EverythingSuckz/fsb/internal/utils"
	"github.com/celestix/gotgproto/ext"
	"github.com/gotd/td/tg"
	"go.uber.org/zap"
)

// Incoming private Telegram messages may omit FromID. PeerID then identifies
// the sender. Never infer the sender from forwarded content or entity order.
func authorize(u *ext.Update, action string) (int64, bool) {
	if u == nil || u.EffectiveMessage == nil || u.EffectiveMessage.Message == nil {
		return 0, false
	}
	msg := u.EffectiveMessage
	peer, private := msg.PeerID.(*tg.PeerUser)
	var id int64
	if private {
		id = peer.UserID
	}
	if from, ok := msg.FromID.(*tg.PeerUser); ok {
		id = from.UserID
	} else if msg.FromID != nil {
		private = false
	}
	allowed := private && !msg.Out && id == peer.UserID && config.ValueOf.Allows(id)
	utils.Logger.Info(action, zap.Bool("authorized", allowed), zap.Int64("sender", id), zap.Int("original", msg.ID))
	return id, allowed
}
