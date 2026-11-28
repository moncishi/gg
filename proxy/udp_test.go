package proxy

import (
	"net"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
)

type nonPacketDialer struct {
	closed bool
}

func (d *nonPacketDialer) Dial(network, addr string) (net.Conn, error) {
	c1, c2 := net.Pipe()
	_ = c2.Close()
	return &closeTrackingConn{Conn: c1, onClose: func() { d.closed = true }}, nil
}

type closeTrackingConn struct {
	net.Conn
	onClose func()
}

func (c *closeTrackingConn) Close() error {
	if c.onClose != nil {
		c.onClose()
	}
	return c.Conn.Close()
}

func TestGetOrBuildUDPConnRejectsNonPacketConn(t *testing.T) {
	d := &nonPacketDialer{}
	p := New(logrus.New(), d)
	lAddr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 12345}

	rc, err := p.GetOrBuildUDPConn(lAddr, "1.1.1.1:53", []byte{0x00, 0x01})
	if err == nil {
		t.Fatalf("expected error for non-PacketConn, got rc=%v", rc)
	}
	if !strings.Contains(err.Error(), "does not implement net.PacketConn") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !d.closed {
		t.Fatalf("expected non-PacketConn to be closed")
	}

	p.nm.Lock()
	_, exists := p.nm.Get(lAddr.String())
	p.nm.Unlock()
	if exists {
		t.Fatalf("expected failed mapping %q to be removed", lAddr.String())
	}
}
