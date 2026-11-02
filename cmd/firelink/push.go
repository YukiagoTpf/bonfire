package main

import (
	"context"
	"errors"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/hub"
	"github.com/YukiagoTpf/bonfire/internal/push/apns"
	"github.com/YukiagoTpf/bonfire/internal/push/fcm"
)

// fcmSender adapts the FCM client to the hub.
type fcmSender struct{ s *fcm.Sender }

func (f fcmSender) Send(ctx context.Context, t hub.PushTarget, m hub.PushMessage) error {
	err := f.s.Send(ctx, fcm.Message{Token: t.Token, Data: m.Data, CollapseKey: m.CollapseKey, TTL: m.TTL, Normal: m.Normal})
	if errors.Is(err, fcm.ErrBadToken) {
		return errors.Join(hub.ErrPushTokenGone, err)
	}
	return err
}

// apnsSender adapts the APNs client to the hub.
type apnsSender struct{ s *apns.Sender }

func (a apnsSender) Send(ctx context.Context, t hub.PushTarget, m hub.PushMessage) error {
	p := m.ForAPNs(time.Now())
	err := a.s.Send(ctx, apns.Notification{
		Token: t.Token, Topic: t.AppID, Sandbox: t.Sandbox, PushType: p.Type, Priority: p.Priority,
		CollapseID: p.CollapseID, Expiration: p.Expiration, Payload: p.Payload,
	})
	if errors.Is(err, apns.ErrBadToken) {
		return errors.Join(hub.ErrPushTokenGone, err)
	}
	return err
}

// SendLiveActivity pushes to an iPhone's Live Activity (docs/protocol.md
// §13.5): its own push type, on the app's ".push-type.liveactivity" topic.
func (a apnsSender) SendLiveActivity(ctx context.Context, t hub.LiveActivityTarget, p hub.LiveActivityPush) error {
	err := a.s.Send(ctx, apns.Notification{
		Token: p.Token, Topic: t.AppID + ".push-type.liveactivity", Sandbox: t.Sandbox, PushType: "liveactivity",
		Priority: p.Priority, Expiration: p.Expiration, Payload: p.Payload,
	})
	if errors.Is(err, apns.ErrBadToken) {
		return errors.Join(hub.ErrPushTokenGone, err)
	}
	return err
}
