package dialer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var icmpTimeRegex = regexp.MustCompile(`time=([0-9.]+)\s*ms`)

// ExtractServerAddr extracts the remote host and port from a Dialer's share link.
func ExtractServerAddr(d *Dialer) (host, port string, ok bool) {
	if d == nil {
		return "", "", false
	}
	link := strings.TrimSpace(d.Link())
	if link == "" {
		return "", "", false
	}
	if strings.HasPrefix(link, "vmess://") {
		return extractVMessServerAddr(link)
	}
	if strings.HasPrefix(link, "ss://") {
		if h, p, good := extractSSServerAddr(link); good {
			return h, p, true
		}
	}
	u, err := url.Parse(link)
	if err != nil {
		return "", "", false
	}
	host = u.Hostname()
	if host == "" {
		return "", "", false
	}
	port = u.Port()
	if port == "" {
		port = defaultPortForScheme(u.Scheme)
	}
	if port == "" {
		return "", "", false
	}
	return host, port, true
}

func defaultPortForScheme(scheme string) string {
	switch strings.ToLower(scheme) {
	case "http":
		return "80"
	case "https", "vless", "hy2", "hysteria2", "anytls", "trojan":
		return "443"
	case "socks5", "socks", "socks4", "socks4a":
		return "1080"
	default:
		return ""
	}
}

func decodeBase64Flexible(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{
		base64.RawStdEncoding,
		base64.StdEncoding,
		base64.RawURLEncoding,
		base64.URLEncoding,
	} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, fmt.Errorf("invalid base64")
}

func extractVMessServerAddr(link string) (string, string, bool) {
	raw := strings.TrimPrefix(link, "vmess://")
	if idx := strings.IndexByte(raw, '#'); idx >= 0 {
		raw = raw[:idx]
	}
	b, err := decodeBase64Flexible(raw)
	if err != nil {
		return "", "", false
	}
	var payload struct {
		Add  string      `json:"add"`
		Port interface{} `json:"port"`
	}
	if err := json.Unmarshal(b, &payload); err != nil || payload.Add == "" {
		return "", "", false
	}
	var portStr string
	switch v := payload.Port.(type) {
	case string:
		portStr = strings.TrimSpace(v)
	case float64:
		if v > 0 {
			portStr = strconv.Itoa(int(v))
		}
	}
	if portStr == "" {
		return "", "", false
	}
	return payload.Add, portStr, true
}

func extractSSServerAddr(link string) (string, string, bool) {
	if u, err := url.Parse(link); err == nil && u.Hostname() != "" && u.Port() != "" {
		return u.Hostname(), u.Port(), true
	}
	raw := strings.TrimPrefix(link, "ss://")
	if idx := strings.IndexByte(raw, '#'); idx >= 0 {
		raw = raw[:idx]
	}
	if idx := strings.IndexByte(raw, '?'); idx >= 0 {
		raw = raw[:idx]
	}
	b, err := decodeBase64Flexible(raw)
	if err != nil {
		return "", "", false
	}
	at := strings.LastIndexByte(string(b), '@')
	if at < 0 {
		return "", "", false
	}
	host, port, err := net.SplitHostPort(string(b[at+1:]))
	if err != nil || host == "" || port == "" {
		return "", "", false
	}
	return host, port, true
}

// PingNode measures direct 1-RTT latency to the node's server.
// TCP-based protocols use a 1-RTT TCP dial; UDP-only protocols (hy2/hysteria2)
// try ICMP ping first and fall back to TCP dial on host:port if ICMP is unavailable.
func PingNode(ctx context.Context, d *Dialer, timeout time.Duration) (time.Duration, error) {
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	host, port, ok := ExtractServerAddr(d)
	if !ok {
		return 0, fmt.Errorf("cannot extract server address from node %q", d.Name())
	}
	if strings.EqualFold(d.Protocol(), "hysteria2") || strings.EqualFold(d.Protocol(), "hy2") {
		if rtt, err := pingICMP(ctx, host, timeout); err == nil {
			return rtt, nil
		}
	}
	return pingTCP(ctx, net.JoinHostPort(host, port), timeout)
}

func pingTCP(ctx context.Context, addr string, timeout time.Duration) (time.Duration, error) {
	start := time.Now()
	dialer := &net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return 0, err
	}
	_ = conn.Close()
	return time.Since(start), nil
}

func pingICMP(ctx context.Context, host string, timeout time.Duration) (time.Duration, error) {
	waitSec := int(timeout.Seconds())
	if waitSec < 1 {
		waitSec = 1
	}
	pingCtx, cancel := context.WithTimeout(ctx, timeout+500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(pingCtx, "ping", "-c", "1", "-W", strconv.Itoa(waitSec), host).Output()
	if err != nil {
		return 0, err
	}
	m := icmpTimeRegex.FindSubmatch(out)
	if len(m) < 2 {
		return 0, fmt.Errorf("icmp ping output missing rtt")
	}
	ms, err := strconv.ParseFloat(string(m[1]), 64)
	if err != nil {
		return 0, err
	}
	return time.Duration(ms * float64(time.Millisecond)), nil
}
