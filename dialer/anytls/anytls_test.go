package anytls

import (
	"testing"

	"github.com/mzz2017/gg/dialer"
	"gopkg.in/yaml.v3"
)

func TestParseAnyTLSURLAndClash(t *testing.T) {
	link := "anytls://secret123@example.com:8443?sni=cdn.example.com&fp=chrome&insecure=1&udp=true#HK-Node"
	d, err := dialer.NewFromLink("anytls", link, &dialer.GlobalOption{})
	if err != nil {
		t.Fatalf("NewFromLink(anytls) failed: %v", err)
	}
	if d.Name() != "HK-Node" || d.Protocol() != "anytls" || !d.SupportUDP() {
		t.Fatalf("unexpected dialer metadata: name=%q proto=%q udp=%v", d.Name(), d.Protocol(), d.SupportUDP())
	}

	const clashNode = `
name: 美国住宅·直连·5倍消耗
type: anytls
server: us.example.com
port: 8443
password: pass
sni: us.example.com
skip-cert-verify: false
client-fingerprint: chrome
udp: true
idle-session-check-interval: 30
idle-session-timeout: 30
min-idle-session: 1
`
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(clashNode), &node); err != nil {
		t.Fatal(err)
	}
	d2, err := dialer.NewFromClash(node.Content[0], &dialer.GlobalOption{})
	if err != nil {
		t.Fatalf("NewFromClash(anytls) failed: %v", err)
	}
	if d2.Name() != "美国住宅·直连·5倍消耗" || d2.Protocol() != "anytls" || !d2.SupportUDP() {
		t.Fatalf("unexpected clash dialer metadata: name=%q proto=%q udp=%v", d2.Name(), d2.Protocol(), d2.SupportUDP())
	}
}
