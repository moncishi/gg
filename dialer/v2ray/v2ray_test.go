package v2ray

import (
	"testing"

	"github.com/mzz2017/gg/dialer"
	"gopkg.in/yaml.v3"
)

func TestParseClashVLESSWSAndReality(t *testing.T) {
	const clashWS = `
name: 美国·电信·1倍消耗
type: vless
server: wjkccf.example.com
port: 443
uuid: 11111111-1111-1111-1111-111111111111
network: ws
udp: true
tls: true
servername: sni.example.com
skip-cert-verify: false
client-fingerprint: firefox
ws-opts:
  path: /ws
  headers:
    Host: host.example.com
`
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(clashWS), &node); err != nil {
		t.Fatal(err)
	}
	d, err := dialer.NewFromClash(node.Content[0], &dialer.GlobalOption{})
	if err != nil {
		t.Fatalf("NewFromClash(vless ws) failed: %v", err)
	}
	if d.Name() != "美国·电信·1倍消耗" || d.Protocol() != "vless" {
		t.Fatalf("unexpected vless ws dialer: name=%q proto=%q", d.Name(), d.Protocol())
	}

	const clashReality = `
name: US-Reality-Vision
type: vless
server: 1.2.3.4
port: 443
uuid: 11111111-1111-1111-1111-111111111111
network: tcp
tls: true
udp: true
flow: xtls-rprx-vision
servername: www.microsoft.com
client-fingerprint: chrome
reality-opts:
  public-key: 6tem6tem6tem6tem6tem6tem6tem6tem6tem6tem6te
  short-id: 01020304
`
	var node2 yaml.Node
	if err := yaml.Unmarshal([]byte(clashReality), &node2); err != nil {
		t.Fatal(err)
	}
	d2, err := dialer.NewFromClash(node2.Content[0], &dialer.GlobalOption{})
	if err != nil {
		t.Fatalf("NewFromClash(vless reality) failed: %v", err)
	}
	if d2.Name() != "US-Reality-Vision" || d2.Protocol() != "vless" {
		t.Fatalf("unexpected vless reality dialer: name=%q proto=%q", d2.Name(), d2.Protocol())
	}
}
