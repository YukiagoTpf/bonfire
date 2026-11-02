package daemon

import (
	"bytes"
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// tunnelUp collects what the tunnels send the hub.
type tunnelUp struct {
	mu   sync.Mutex
	data bytes.Buffer
	sent int
	done string
}

func (u *tunnelUp) Notify(_ context.Context, ev *pb.Envelope) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if d := ev.GetTunnelData(); d != nil {
		u.data.Write(d.Data)
		u.sent += len(d.Data)
	}
	if c := ev.GetTunnelClose(); c != nil {
		u.done = c.Reason
	}
	return nil
}

func (u *tunnelUp) got() (int, string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.sent, u.done
}

func TestTunnel(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	big := bytes.Repeat([]byte("x"), 3*tunnelWindow)
	server := make(chan []byte, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		buf := make([]byte, 5)
		io.ReadFull(c, buf) // the request
		server <- buf
		c.Write(big) // more than a window
		c.Close()
	}()
	port := uint32(ln.Addr().(*net.TCPAddr).Port)

	up := &tunnelUp{}
	tn := NewTunnels(false, nil)
	tn.SetUplink(up)
	if err := tn.Open(context.Background(), &pb.TunnelOpen{Port: port, TunnelId: "t1"}); err != nil {
		t.Fatal(err)
	}
	tn.Data(&pb.TunnelData{TunnelId: "t1", Data: []byte("hello")})
	if got := <-server; string(got) != "hello" {
		t.Fatalf("server got %q", got)
	}
	// One window, then it waits for the phone.
	waitFor(t, "a window", func() bool { n, _ := up.got(); return n >= tunnelWindow })
	time.Sleep(100 * time.Millisecond)
	if n, _ := up.got(); n > tunnelWindow+tunnelChunk {
		t.Fatalf("sent %d without acknowledgement", n)
	}
	for acked := 0; ; {
		n, done := up.got()
		if done != "" {
			break
		}
		if n > acked {
			acked = n
			tn.Ack(&pb.TunnelAck{TunnelId: "t1", Received: uint64(acked)})
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n, done := up.got(); n != len(big) || done != "closed" {
		t.Fatalf("got %d bytes, end %q", n, done)
	}

	// Nothing listening; and with the policy off, not even trying.
	if err := tn.Open(context.Background(), &pb.TunnelOpen{Port: 1, TunnelId: "t2"}); err == nil {
		t.Fatal("opened a tunnel to a closed port")
	}
	// A server on ::1 only, as some on "localhost" are.
	if ln6, err := net.Listen("tcp", "[::1]:0"); err == nil {
		defer ln6.Close()
		go func() {
			if c, err := ln6.Accept(); err == nil {
				c.Close()
			}
		}()
		p6 := uint32(ln6.Addr().(*net.TCPAddr).Port)
		if err := tn.Open(context.Background(), &pb.TunnelOpen{Port: p6, TunnelId: "t4"}); err != nil {
			t.Fatalf("::1: %v", err)
		}
	}
	if err := NewTunnels(true, nil).Open(context.Background(), &pb.TunnelOpen{Port: port, TunnelId: "t3"}); err == nil {
		t.Fatal("forwarded with the policy off")
	}
}
