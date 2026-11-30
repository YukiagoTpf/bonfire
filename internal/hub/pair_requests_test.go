package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const pairCreateBody = `{"name":"My Desktop","platform":"desktop","os":"darwin"}`

func pairRequestHTTP(h http.Handler, ip, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/v1/pair"+path, strings.NewReader(body))
	r.RemoteAddr = ip + ":12345"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func createPairTicket(t *testing.T, h http.Handler, ip string) *pb.LocalPairingTicket {
	t.Helper()
	w := pairRequestHTTP(h, ip, "/requests", pairCreateBody)
	ticket := &pb.LocalPairingTicket{}
	if w.Code != 201 || w.Header().Get("Cache-Control") != "no-store" ||
		json.Unmarshal(w.Body.Bytes(), ticket) != nil || ticket.RequestId == "" || ticket.Secret == "" ||
		!regexp.MustCompile(`^[0-9]{4}$`).MatchString(ticket.MatchCode) {
		t.Fatalf("bad create response: status=%d, header=%v, body=%s", w.Code, w.Header(), w.Body)
	}
	return ticket
}

func waitPairTicket(h http.Handler, ip, id, secret string) *httptest.ResponseRecorder {
	return pairRequestHTTP(h, ip, "/requests/"+id+"/wait", fmt.Sprintf(`{"secret":%q}`, secret))
}

func answerPairTicket(id string, approve, limited bool) *pb.Envelope {
	return &pb.Envelope{Body: &pb.Envelope_AnswerPairRequest{
		AnswerPairRequest: &pb.AnswerPairRequest{RequestId: id, Approve: approve, Limited: limited},
	}}
}

func assertPairUpdate(t *testing.T, f *fakeClient, id string) {
	t.Helper()
	update := f.take(t, 1)[0].GetPairRequestsUpdate()
	if update == nil || (id == "" && len(update.Pending) != 0) ||
		(id != "" && (len(update.Pending) != 1 || update.Pending[0].RequestId != id)) {
		t.Fatalf("unexpected pending requests: %v", update)
	}
}

func TestPairRequestLifecycle(t *testing.T) {
	th := newTestHub(t)
	h := th.Handler()
	ip := "192.0.2.1"
	announce := func(m *pb.ClientHello) { m.Capabilities = []string{protocol.CapPairRequests} }
	owner, welcome := th.clientWith(t, pb.DeviceRole_DEVICE_ROLE_OWNER, announce)
	limited, lw := th.clientWith(t, pb.DeviceRole_DEVICE_ROLE_LIMITED, announce)
	old, ow := th.clientWith(t, pb.DeviceRole_DEVICE_ROLE_OWNER, nil)
	if !protocol.HasCap(welcome.Capabilities, protocol.CapPairRequests) ||
		protocol.HasCap(lw.Capabilities, protocol.CapPairRequests) || protocol.HasCap(ow.Capabilities, protocol.CapPairRequests) {
		t.Fatal("pair requests capability negotiated for the wrong roles or clients")
	}
	assertPairUpdate(t, owner, "")
	ticket := createPairTicket(t, h, ip)
	if ticket.ExpiresAtMs != th.now().Add(pairRequestTTL).UnixMilli() {
		t.Fatalf("unexpected expiration: %v", ticket.ExpiresAtMs)
	}
	assertPairUpdate(t, owner, ticket.RequestId)
	second, _ := th.clientWith(t, pb.DeviceRole_DEVICE_ROLE_OWNER, announce)
	assertPairUpdate(t, second, ticket.RequestId)
	get := &pb.Envelope{Body: &pb.Envelope_GetPairRequest{GetPairRequest: &pb.GetPairRequest{RequestId: ticket.RequestId}}}
	r, err := owner.call(t, get)
	p := r.GetPairRequest_()
	if err != nil || p.GetOrigin() != pb.PairRequestOrigin_PAIR_REQUEST_ORIGIN_NETWORK || p.GetRemoteIp() != ip ||
		p.GetName() != "My Desktop" || p.GetOs() != "darwin" || p.GetPlatform() != "desktop" || p.GetMatchCode() != ticket.MatchCode {
		t.Fatalf("network request: %v, %v", p, err)
	}
	for _, req := range []*pb.Envelope{get, answerPairTicket(ticket.RequestId, true, false)} {
		if _, err := limited.call(t, req); protocol.CodeOf(err) != protocol.CodeForbidden {
			t.Fatalf("limited got %v", err)
		}
	}

	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { results <- waitPairTicket(h, ip, ticket.RequestId, ticket.Secret) }()
	}
	select {
	case r := <-results:
		t.Fatalf("pending wait returned before answer: %d", r.Code)
	case <-time.After(40 * time.Millisecond):
	}
	if _, err := owner.call(t, answerPairTicket(ticket.RequestId, true, true)); err != nil {
		t.Fatal(err)
	}
	var approved, gone int
	for range 2 {
		select {
		case w := <-results:
			if w.Code == 404 {
				gone++
				continue
			}
			var result pairWaitResult
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.State != "approved" ||
				result.Response == nil || result.Role != "limited" || result.HubID != th.ID || result.HubName != th.Name ||
				w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("approved wait: %d, %s", w.Code, w.Body)
			}
			dev, err := th.store.DeviceByToken(result.Token)
			if err != nil || dev == nil || dev.ID != result.DeviceID || dev.Name != p.Name || dev.Platform != p.Platform ||
				dev.Role != pb.DeviceRole_DEVICE_ROLE_LIMITED {
				t.Fatalf("approved device: %v, %v", dev, err)
			}
			approved++
		case <-time.After(time.Second):
			t.Fatal("answer did not wake wait")
		}
	}
	if approved != 1 || gone != 1 {
		t.Fatalf("concurrent redemption: approved=%d, gone=%d", approved, gone)
	}
	if _, err := owner.call(t, get); protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("answered request still visible: %v", err)
	}
	assertPairUpdate(t, owner, "")
	assertPairUpdate(t, second, "")

	for _, expire := range []bool{false, true} {
		ticket := createPairTicket(t, h, ip)
		assertPairUpdate(t, owner, ticket.RequestId)
		assertPairUpdate(t, second, ticket.RequestId)
		if expire {
			th.clock.add(pairRequestTTL)
			th.sweep()
		} else if _, err := owner.call(t, answerPairTicket(ticket.RequestId, false, false)); err != nil {
			t.Fatal(err)
		}
		assertPairUpdate(t, owner, "")
		assertPairUpdate(t, second, "")
		w := waitPairTicket(h, ip, ticket.RequestId, ticket.Secret)
		if expire && w.Code != 404 || !expire && (w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"state":"denied"}`) {
			t.Fatalf("expire %v: %d %s", expire, w.Code, w.Body)
		}
	}
	for _, f := range []*fakeClient{limited, old} {
		f.mu.Lock()
		n := len(f.evs)
		f.mu.Unlock()
		if n != 0 {
			t.Fatal("unnegotiated client received updates")
		}
	}
}

func TestPairRequestRateLimitsAndWrongSecret(t *testing.T) {
	th := newTestHub(t)
	h := th.Handler()
	ip := "192.0.2.1"
	for i := 0; i < pairMaxPending; i++ {
		createPairTicket(t, h, fmt.Sprintf("192.0.2.%d", 10+i/pairCreatesPerIP))
	}
	if w := pairRequestHTTP(h, ip, "/requests", pairCreateBody); w.Code != 429 {
		t.Fatalf("global pending limit: %d", w.Code)
	}
	th.clock.add(pairRequestTTL)
	ticket := createPairTicket(t, h, ip)
	if w := pairRequestHTTP(h, "192.0.2.10", "/requests", pairCreateBody); w.Code != 429 {
		t.Fatalf("same address limit after pending requests expired: %d", w.Code)
	}
	th.clock.add(pairCreateWindow - pairRequestTTL)
	createPairTicket(t, h, "192.0.2.10")

	next := createPairTicket(t, h, ip)
	for i := 0; i < failsPerIP; i++ {
		if w := waitPairTicket(h, ip, next.RequestId, "wrong"); w.Code != 401 {
			t.Fatalf("wrong secret, attempt %d: %d", i, w.Code)
		}
	}
	if w := waitPairTicket(h, ip, next.RequestId, "wrong"); w.Code != 429 {
		t.Fatalf("wrong secret not rate limited: %d", w.Code)
	}
	if w := pairRequestHTTP(h, ip, "", `{"code":"wrong"}`); w.Code != 429 {
		t.Fatalf("wait failures did not count toward code limiter: %d", w.Code)
	}
	if err := th.answerPairRequest(answerPairTicket(next.RequestId, true, false).GetAnswerPairRequest()); err != nil {
		t.Fatal(err)
	}
	if w := waitPairTicket(h, ip, next.RequestId, next.Secret); w.Code != 200 || !strings.Contains(w.Body.String(), `"role":"owner"`) {
		t.Fatalf("valid secret blocked: %d, %s", w.Code, w.Body)
	}
	if w := waitPairTicket(h, ip, ticket.RequestId, ticket.Secret); w.Code != 404 {
		t.Fatalf("expired request: %d", w.Code)
	}
}

func TestPairRequestWaitReturnsPendingAfter25Seconds(t *testing.T) {
	th := newTestHub(t)
	h := th.Handler()
	ip := "192.0.2.1"
	synctest.Test(t, func(t *testing.T) {
		ticket := createPairTicket(t, h, ip)
		start := time.Now()
		w := waitPairTicket(h, ip, ticket.RequestId, ticket.Secret)
		if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"state":"pending"}` || time.Since(start) != 25*time.Second {
			t.Fatalf("wait timeout: %d %s after %v", w.Code, w.Body, time.Since(start))
		}
		th.clock.add(pairRequestTTL)
		th.sweep()
	})
}

func TestHubLinkCannotAccessPairRequests(t *testing.T) {
	link := newLinkPair(t, ownScope)
	link.linked(t)
	link.agg.mu.Lock()
	conn := link.agg.uplinks[0].conn
	link.agg.mu.Unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, req := range []*pb.Envelope{
		{Body: &pb.Envelope_GetPairRequest{GetPairRequest: &pb.GetPairRequest{RequestId: "fixture"}}},
		answerPairTicket("fixture", true, false),
		{Body: &pb.Envelope_RequestLocalPairing{RequestLocalPairing: &pb.RequestLocalPairing{}}},
	} {
		if _, err := conn.Call(ctx, req); protocol.CodeOf(err) != protocol.CodeForbidden {
			t.Fatalf("hub link got %v", err)
		}
	}
}

func TestMachinePairRequestPush(t *testing.T) {
	th := newTestHub(t)
	h := th.Handler()
	fcm, apns := &fakeSender{}, &fakeSender{}
	th.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_FCM, fcm)
	th.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_APNS, apns)
	for _, target := range []struct {
		platform pb.PushPlatform
		role     pb.DeviceRole
		token    string
	}{
		{pb.PushPlatform_PUSH_PLATFORM_FCM, pb.DeviceRole_DEVICE_ROLE_OWNER, "fcm-owner"},
		{pb.PushPlatform_PUSH_PLATFORM_FCM, pb.DeviceRole_DEVICE_ROLE_LIMITED, "fcm-limited"},
		{pb.PushPlatform_PUSH_PLATFORM_APNS, pb.DeviceRole_DEVICE_ROLE_OWNER, "apns-owner"},
	} {
		dev, _, err := th.store.pairDevice(target.role, "phone", "fixture")
		if err != nil {
			t.Fatal(err)
		}
		if err := th.registerPush(dev, &pb.RegisterPush{Platform: target.platform, Token: target.token, AppId: "fixture"}); err != nil {
			t.Fatal(err)
		}
	}

	// This request remains pending while the machine request runs; it must not push.
	networkTicket := createPairTicket(t, h, "192.0.2.3")
	daemon := th.connect(t)
	if !protocol.HasCap(daemon.welcome.GetCapabilities(), protocol.CapPairRequests) {
		t.Fatal("machine welcome did not advertise sign-in requests")
	}
	for _, expire := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		r, err := daemon.conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_RequestLocalPairing{
			RequestLocalPairing: &pb.RequestLocalPairing{Name: "Test desktop", Platform: "desktop", Os: "windows"},
		}})
		cancel()
		ticket := r.GetLocalPairingTicket()
		if err != nil || ticket.GetSecret() == "" {
			t.Fatalf("machine ticket: %v, %v", ticket, err)
		}
		info, err := th.getPairRequest(ticket.RequestId)
		if err != nil || info.GetOrigin() != pb.PairRequestOrigin_PAIR_REQUEST_ORIGIN_MACHINE ||
			info.GetMachineId() != th.dev.ID || info.GetMachineName() != th.dev.Name {
			t.Fatalf("machine origin: %v, %v", info, err)
		}
		count := 1
		if expire {
			count = 3
		}
		waitFor(t, "pairing push", func() bool { return len(fcm.kinds()) == count && len(apns.kinds()) == count })
		msg := fcm.last()
		d := msg.Data
		if d["kind"] != "pair_request" || d["request_id"] != ticket.RequestId || d["name"] != info.Name ||
			d["machine"] != th.dev.Name || d["os"] != "windows" || d["match_code"] != ticket.MatchCode ||
			d["hub"] != th.ID || d["hub_name"] != th.Name || d["secret"] != "" ||
			msg.CollapseKey != "p:"+ticket.RequestId || msg.TTL != pairRequestTTL {
			t.Fatalf("FCM pairing push: %+v", msg)
		}
		apple := apns.last().ForAPNs(th.now())
		if apple.Type != "alert" || apple.CollapseID != msg.CollapseKey || !apple.Expiration.Equal(th.now().Add(pairRequestTTL)) ||
			!strings.Contains(string(apple.Payload), "登录请求") || !strings.Contains(string(apple.Payload), "核对 "+ticket.MatchCode) {
			t.Fatalf("APNs pairing push: %+v %s", apple, apple.Payload)
		}
		if expire {
			th.clock.add(pairRequestTTL)
			th.sweep()
		} else {
			if err := th.answerPairRequest(answerPairTicket(ticket.RequestId, true, false).GetAnswerPairRequest()); err != nil {
				t.Fatal(err)
			}
			if w := waitPairTicket(h, "192.0.2.3", ticket.RequestId, ticket.Secret); w.Code != 200 {
				t.Fatalf("machine approval: %d", w.Code)
			}
		}
		waitFor(t, "dismiss push", func() bool { return len(fcm.kinds()) == count+1 && len(apns.kinds()) == count+1 })
		dismiss := fcm.last()
		if dismiss.Data["kind"] != "dismiss" || dismiss.Data["ix"] != msg.CollapseKey ||
			dismiss.CollapseKey != msg.CollapseKey || apns.last().ForAPNs(th.now()).Type != "background" {
			t.Fatalf("pairing dismiss: %+v", dismiss)
		}
		fcm.mu.Lock()
		to := fcm.to[count-1]
		fcm.mu.Unlock()
		if to != "fcm-owner" {
			t.Fatalf("pushed to wrong phone: %s", to)
		}
	}
	if w := waitPairTicket(h, "192.0.2.3", networkTicket.RequestId, networkTicket.Secret); w.Code != 404 {
		t.Fatalf("expired network request: %d", w.Code)
	}
}
