package main

import (
	"context"
	"errors"

	"github.com/YukiagoTpf/bonfire/internal/hub"
	"github.com/YukiagoTpf/bonfire/internal/push/fcm"
)

// fcmSender adapts the FCM client to the hub.
type fcmSender struct{ s *fcm.Sender }

func (f fcmSender) Send(ctx context.Context, t hub.PushTarget, m hub.PushMessage) error {
	err := f.s.Send(ctx, fcm.Message{Token: t.Token, Data: m.Data, CollapseKey: m.CollapseKey, TTL: m.TTL})
	if errors.Is(err, fcm.ErrBadToken) {
		return errors.Join(hub.ErrPushTokenGone, err)
	}
	return err
}
