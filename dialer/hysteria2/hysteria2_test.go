package hysteria2

import (
	"net"
	"testing"

	"github.com/mzz2017/gg/dialer"
	"gopkg.in/yaml.v3"
)

type fakeHyUDPConn struct {
	recvData []byte
	recvAddr string
	sentData []byte
	sentAddr string
}

func (f *fakeHyUDPConn) Receive() ([]byte, string, error) {
	return f.recvData, f.recvAddr, nil
}

func (f *fakeHyUDPConn) Send(data []byte, addr string) error {
	f.sentData = append([]byte(nil), data...)
	f.sentAddr = addr
	return nil
}

func (f *fakeHyUDPConn) Close() error { return nil }

func TestHy2UDPConnImplementsPacketConn(t *testing.T) {
	fake := &fakeHyUDPConn{
		recvData: []byte("pong"),
		recvAddr: "1.1.1.1:53",
	}
	var conn net.Conn = &hy2UDPConn{
		HyUDPConn:  fake,
		targetAddr: "8.8.8.8:53",
	}
	pc, ok := conn.(net.PacketConn)
	if !ok {
		t.Fatalf("*hy2UDPConn does not implement net.PacketConn")
	}

	target := &net.UDPAddr{IP: net.IPv4(9, 9, 9, 9), Port: 53}
	n, err := pc.WriteTo([]byte("ping"), target)
	if err != nil || n != 4 {
		t.Fatalf("WriteTo failed: n=%d err=%v", n, err)
	}
	if fake.sentAddr != "9.9.9.9:53" || string(fake.sentData) != "ping" {
		t.Fatalf("unexpected sent packet: addr=%q data=%q", fake.sentAddr, fake.sentData)
	}

	buf := make([]byte, 16)
	n, addr, err := pc.ReadFrom(buf)
	if err != nil {
		t.Fatalf("ReadFrom failed: %v", err)
	}
	if string(buf[:n]) != "pong" || addr.String() != "1.1.1.1:53" {
		t.Fatalf("unexpected ReadFrom result: data=%q addr=%q", buf[:n], addr.String())
	}
}

func TestParseHysteria2URLAndClash(t *testing.T) {
	link := "hy2://pass123@hy.example.com:443?sni=hy.example.com&insecure=1#SG-Hy2"
	d, err := dialer.NewFromLink("hy2", link, &dialer.GlobalOption{})
	if err != nil {
		t.Fatalf("NewFromLink(hy2) failed: %v", err)
	}
	if d.Name() != "SG-Hy2" || d.Protocol() != "hysteria2" || !d.SupportUDP() {
		t.Fatalf("unexpected dialer metadata: name=%q proto=%q udp=%v", d.Name(), d.Protocol(), d.SupportUDP())
	}

	const clashNode = `
name: JP-Hy2
type: hysteria2
server: jp.example.com
port: 8443
password: secret
sni: jp.example.com
skip-cert-verify: true
`
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(clashNode), &node); err != nil {
		t.Fatal(err)
	}
	d2, err := dialer.NewFromClash(node.Content[0], &dialer.GlobalOption{})
	if err != nil {
		t.Fatalf("NewFromClash(hysteria2) failed: %v", err)
	}
	if d2.Name() != "JP-Hy2" || d2.Protocol() != "hysteria2" || !d2.SupportUDP() {
		t.Fatalf("unexpected clash dialer metadata: name=%q proto=%q udp=%v", d2.Name(), d2.Protocol(), d2.SupportUDP())
	}
}
