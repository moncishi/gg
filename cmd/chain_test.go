package cmd

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mzz2017/gg/config"
	"github.com/mzz2017/gg/dialer"
	_ "github.com/mzz2017/gg/dialer/anytls"
	_ "github.com/mzz2017/gg/dialer/http"
	_ "github.com/mzz2017/gg/dialer/hysteria2"
	_ "github.com/mzz2017/gg/dialer/shadowsocks"
	_ "github.com/mzz2017/gg/dialer/socks"
	_ "github.com/mzz2017/gg/dialer/trojan"
	_ "github.com/mzz2017/gg/dialer/v2ray"
	_ "github.com/mzz2017/softwind/protocol/http"
	_ "github.com/mzz2017/softwind/protocol/shadowsocks"
	_ "github.com/mzz2017/softwind/protocol/trojanc"
	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

type recordingDialer struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (r *recordingDialer) Dial(network, addr string) (net.Conn, error) {
	r.mu.Lock()
	r.calls = append(r.calls, network+":"+addr)
	r.mu.Unlock()
	return nil, r.err
}

func (r *recordingDialer) lastCall() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.calls) == 0 {
		return ""
	}
	return r.calls[len(r.calls)-1]
}

func TestConfigBinderSupportsFrontSubscriptionAndTestOptions(t *testing.T) {
	v := viper.New()
	if err := config.NewBinder(v).Bind(config.Params{}); err != nil {
		t.Fatalf("Bind failed: %v", err)
	}
	var p config.Params
	if err := v.Unmarshal(&p); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if p.FrontSubscription.Select != "fastest" {
		t.Fatalf("default FrontSubscription.Select = %q, want %q", p.FrontSubscription.Select, "fastest")
	}
	if p.FrontSubscription.UserAgent != "clash.meta" {
		t.Fatalf("default FrontSubscription.UserAgent = %q, want %q", p.FrontSubscription.UserAgent, "clash.meta")
	}
	if p.TestMode != "fast" {
		t.Fatalf("default TestMode = %q, want %q", p.TestMode, "fast")
	}
	if p.TestTimeout != 5 {
		t.Fatalf("default TestTimeout = %d, want 5", p.TestTimeout)
	}

	updates := map[string]string{
		"front_subscription.link":              "https://example.com/front.yaml",
		"front_subscription.region":            "香港,新加坡",
		"cache.front_subscription.last_node":   "anytls://pwd@1.2.3.4:443#hk",
		"dialer_proxy":                         "socks5://127.0.0.1:1080",
		"test_mode":                            "ping",
		"test_timeout":                         "3",
	}
	for k, val := range updates {
		if err := config.SetValueHierarchicalStruct(&p, k, val); err != nil {
			t.Fatalf("SetValueHierarchicalStruct(%q, %q) failed: %v", k, val, err)
		}
	}
	if p.FrontSubscription.Link != "https://example.com/front.yaml" || p.FrontSubscription.Region != "香港,新加坡" {
		t.Fatalf("unexpected FrontSubscription: %+v", p.FrontSubscription)
	}
	if p.Cache.FrontSubscription.LastNode != "anytls://pwd@1.2.3.4:443#hk" {
		t.Fatalf("unexpected Cache.FrontSubscription: %+v", p.Cache.FrontSubscription)
	}
	if p.DialerProxy != "socks5://127.0.0.1:1080" || p.TestMode != "ping" || p.TestTimeout != 3 {
		t.Fatalf("unexpected params: dialer_proxy=%q test_mode=%q test_timeout=%d", p.DialerProxy, p.TestMode, p.TestTimeout)
	}
}

func TestDialerChainingPropagatesNextDialer(t *testing.T) {
	sentinel := errors.New("mock front intercepted")
	cases := []struct {
		name     string
		link     string
		wantAddr string
	}{
		{
			name:     "vless-reality",
			link:     "vless://11111111-1111-1111-1111-111111111111@10.20.30.40:443?flow=xtls-rprx-vision&fp=chrome&pbk=6tem6tem6tem6tem6tem6tem6tem6tem6tem6tem6te&security=reality&sid=01020304&sni=www.apple.com&type=tcp#vless",
			wantAddr: "tcp:10.20.30.40:443",
		},
		{
			name:     "anytls",
			link:     "anytls://secret@10.20.30.41:8443?sni=example.com#any",
			wantAddr: "tcp:10.20.30.41:8443",
		},
		{
			name:     "shadowsocks",
			link:     "ss://aes-256-gcm:pass@10.20.30.42:8388#ss",
			wantAddr: "tcp:10.20.30.42:8388",
		},
		{
			name:     "trojan",
			link:     "trojan://pass@10.20.30.43:443?sni=example.com#tr",
			wantAddr: "tcp:10.20.30.43:443",
		},
		{
			name:     "http",
			link:     "http://user:pass@10.20.30.44:8080#http",
			wantAddr: "tcp:10.20.30.44:8080",
		},
		{
			name:     "socks5",
			link:     "socks5://user:pass@10.20.30.45:1080#s5",
			wantAddr: "tcp:10.20.30.45:1080",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recordingDialer{err: sentinel}
			d, err := GetDialerFromLink(tc.link, &dialer.GlobalOption{NextDialer: rec}, false, "")
			if err != nil {
				t.Fatalf("GetDialerFromLink failed: %v", err)
			}
			_, err = d.Dial("tcp", "example.com:443")
			if !errors.Is(err, sentinel) {
				t.Fatalf("Dial err = %v, want %v", err, sentinel)
			}
			if got := rec.lastCall(); got != tc.wantAddr {
				t.Fatalf("NextDialer called with %q, want %q", got, tc.wantAddr)
			}
		})
	}

	rec := &recordingDialer{err: sentinel}
	_, err := GetDialerFromLink("hy2://pass@10.20.30.46:443?sni=www.apple.com#hy2", &dialer.GlobalOption{NextDialer: rec}, false, "")
	if !errors.Is(err, dialer.UnexpectedFieldErr) {
		t.Fatalf("hy2 chained err = %v, want UnexpectedFieldErr", err)
	}
}

func TestPingNodeAndConcurrentPingSort(t *testing.T) {
	vmessJSON := `{"v":"2","ps":"vm","add":"198.51.100.10","port":"8443","id":"11111111-1111-1111-1111-111111111111","aid":"0","net":"tcp","type":"none","tls":"tls"}`
	vmessLink := "vmess://" + base64.StdEncoding.EncodeToString([]byte(vmessJSON))
	legacySS := "ss://" + base64.RawStdEncoding.EncodeToString([]byte("aes-256-gcm:pw@198.51.100.11:8388")) + "#legacy-ss"

	addrCases := []struct {
		link string
		host string
		port string
	}{
		{"vless://11111111-1111-1111-1111-111111111111@198.51.100.1:443?type=tcp#v", "198.51.100.1", "443"},
		{"anytls://pw@198.51.100.2:8443#a", "198.51.100.2", "8443"},
		{"hy2://pw@198.51.100.3:443#h", "198.51.100.3", "443"},
		{vmessLink, "198.51.100.10", "8443"},
		{legacySS, "198.51.100.11", "8388"},
	}
	for _, tc := range addrCases {
		d := dialer.NewDialer(dialer.SymmetricDirect, true, "n", "tcp", tc.link)
		h, p, ok := dialer.ExtractServerAddr(d)
		if !ok || h != tc.host || p != tc.port {
			t.Fatalf("ExtractServerAddr(%q) = (%q, %q, %v), want (%q, %q, true)", tc.link, h, p, ok, tc.host, tc.port)
		}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()

	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := closedLn.Addr().String()
	_ = closedLn.Close()

	badDialer := dialer.NewDialer(dialer.SymmetricDirect, false, "closed", "anytls", fmt.Sprintf("anytls://pw@%s#closed", closedAddr))
	goodDialer := dialer.NewDialer(dialer.SymmetricDirect, false, "open", "anytls", fmt.Sprintf("anytls://pw@%s#open", ln.Addr().String()))

	log := logrus.New()
	log.SetLevel(logrus.ErrorLevel)
	res := concurrentPingDialers(log, []*dialer.Dialer{badDialer, goodDialer}, 500*time.Millisecond)
	if len(res) != 2 {
		t.Fatalf("len(res) = %d, want 2", len(res))
	}
	if res[0].Dialer.Name() != "open" || res[0].Latency <= 0 {
		t.Fatalf("expected reachable node first, got %+v", res[0])
	}
	if res[1].Dialer.Name() != "closed" || res[1].Latency != -1 {
		t.Fatalf("expected unreachable node second with -1, got %+v", res[1])
	}
}

func startLocalConnectProxy(t *testing.T, rejectTarget string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				if rejectTarget != "" && req.Host == rejectTarget {
					_, _ = conn.Write([]byte("HTTP/1.1 502 Bad Gateway\r\n\r\n"))
					return
				}
				target := req.Host
				if target == "" {
					target = req.URL.Host
				}
				up, err := net.DialTimeout("tcp", target, 2*time.Second)
				if err != nil {
					_, _ = conn.Write([]byte("HTTP/1.1 502 Bad Gateway\r\n\r\n"))
					return
				}
				defer up.Close()
				if req.Method == http.MethodConnect {
					_, _ = conn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
				} else {
					_ = req.Write(up)
				}
				go io.Copy(up, br)
				_, _ = io.Copy(conn, up)
			}(c)
		}
	}()
	return "http://" + ln.Addr().String()
}

type selectiveFailDialer struct {
	*dialer.Dialer
	rejectAddr string
}

func (s *selectiveFailDialer) Dial(network, addr string) (net.Conn, error) {
	if addr == s.rejectAddr {
		return nil, errors.New("front intentionally rejects " + addr)
	}
	return s.Dialer.Dial(network, addr)
}

func TestChainedSelectionSkipsHy2AndPreservesExitPriority(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	testURL := srv.URL + "/generate_204"

	exit1Addr := strings.TrimPrefix(startLocalConnectProxy(t, ""), "http://")
	exit2Addr := strings.TrimPrefix(startLocalConnectProxy(t, ""), "http://")
	exit1Link := "http://" + exit1Addr + "#exit1"
	exit2Link := "http://" + exit2Addr + "#exit2"
	hy2Link := "hy2://pw@127.0.0.1:443?sni=www.apple.com#hy2"

	front1Link := startLocalConnectProxy(t, "") + "#front1"
	front2Link := startLocalConnectProxy(t, "") + "#front2"

	front1Base, err := GetDialerFromLink(front1Link, &dialer.GlobalOption{}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	// front1 rejects exit1Addr (while allowing exit2Addr) so front2 -> exit1 must win over front1 -> exit2.
	front1 := dialer.NewDialer(&selectiveFailDialer{Dialer: front1Base, rejectAddr: exit1Addr}, false, front1Base.Name(), front1Base.Protocol(), front1Base.Link())
	front2, err := GetDialerFromLink(front2Link, &dialer.GlobalOption{}, false, "")
	if err != nil {
		t.Fatal(err)
	}

	log := logrus.New()
	log.SetLevel(logrus.ErrorLevel)

	// Sub-check 1: self-loop front1 -> front1 must be skipped, selecting front1 -> exit2.
	chainedSelf, usedFrontSelf, usedExitSelf := tryChainedPairs(
		log,
		[]*dialer.Dialer{front1},
		[]string{front1Link, exit2Link},
		false,
		true,
		testURL,
	)
	if chainedSelf == nil || usedFrontSelf.Link() != front1Link || usedExitSelf != exit2Link {
		t.Fatalf("self-loop skip failed: got (%v -> %q), want (%q -> %q)", usedFrontSelf, usedExitSelf, front1Link, exit2Link)
	}

	// Sub-check 2: hy2Link is skipped; front1 rejects exit1 so front2 -> exit1 wins before front1 -> exit2.
	chained, usedFront, usedExit := tryChainedPairs(
		log,
		[]*dialer.Dialer{front1, front2},
		[]string{hy2Link, exit1Link, exit2Link},
		false,
		true,
		testURL,
	)
	if chained == nil {
		t.Fatalf("expected a working chained dialer")
	}
	if usedFront.Link() != front2Link || usedExit != exit1Link {
		t.Fatalf("got (%q -> %q), want (%q -> %q)", usedFront.Link(), usedExit, front2Link, exit1Link)
	}
}

func TestSkipLevel1WhenFrontSubscriptionEmpty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	proxyLink := startLocalConnectProxy(t, "") + "#direct-exit"
	prev := config.ParamsObj
	defer func() { config.ParamsObj = prev }()

	config.ParamsObj = config.Params{
		Node:        proxyLink,
		TestNode:    true,
		TestMode:    "fast",
		TestTimeout: 3,
		TestURL:     srv.URL + "/generate_204",
	}

	log := logrus.New()
	log.SetLevel(logrus.ErrorLevel)
	d, err := GetDialer(log)
	if err != nil {
		t.Fatalf("GetDialer failed: %v", err)
	}
	if d.Name() != "direct-exit" {
		t.Fatalf("expected direct-exit without level 1, got %q", d.Name())
	}
}
