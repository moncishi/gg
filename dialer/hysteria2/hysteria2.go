package hysteria2

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apernet/hysteria/core/v2/client"
	"github.com/mzz2017/gg/common"
	"github.com/mzz2017/gg/dialer"
	"gopkg.in/yaml.v3"
)

func init() {
	dialer.FromLinkRegister("hy2", NewHysteria2FromLink)
	dialer.FromLinkRegister("hysteria2", NewHysteria2FromLink)
	dialer.FromClashRegister("hysteria2", NewHysteria2FromClashObj)
}

type Hysteria2 struct {
	Name           string   `json:"name"`
	Server         string   `json:"server"`
	Port           int      `json:"port"`
	Password       string   `json:"password"`
	SNI            string   `json:"sni"`
	Alpn           []string `json:"alpn"`
	SkipCertVerify bool     `json:"skip-cert-verify"`
	Obfs           string   `json:"obfs"`
	ObfsPassword   string   `json:"obfs-password"`
}

func NewHysteria2FromLink(link string, opt *dialer.GlobalOption) (*dialer.Dialer, error) {
	if opt.HasCustomNextDialer() {
		return nil, fmt.Errorf("%w: hysteria2 does not support chained exit mode", dialer.UnexpectedFieldErr)
	}
	s, err := ParseHysteria2URL(link)
	if err != nil {
		return nil, err
	}
	if opt != nil && opt.AllowInsecure {
		s.SkipCertVerify = true
	}
	return s.Dialer()
}

func NewHysteria2FromClashObj(o *yaml.Node, opt *dialer.GlobalOption) (*dialer.Dialer, error) {
	if opt.HasCustomNextDialer() {
		return nil, fmt.Errorf("%w: hysteria2 does not support chained exit mode", dialer.UnexpectedFieldErr)
	}
	s, err := ParseClash(o)
	if err != nil {
		return nil, err
	}
	if opt != nil && opt.AllowInsecure {
		s.SkipCertVerify = true
	}
	return s.Dialer()
}

func ParseHysteria2URL(link string) (*Hysteria2, error) {
	u, err := url.Parse(link)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "hy2" && u.Scheme != "hysteria2" {
		return nil, fmt.Errorf("%w: unexpected scheme %q", dialer.InvalidParameterErr, u.Scheme)
	}
	port := 443
	if p := u.Port(); p != "" {
		port, err = strconv.Atoi(p)
		if err != nil || port <= 0 {
			return nil, fmt.Errorf("%w: invalid port %q", dialer.InvalidParameterErr, p)
		}
	}
	password := u.User.String()
	q := u.Query()
	sni := q.Get("sni")
	if sni == "" {
		sni = u.Hostname()
	}
	return &Hysteria2{
		Name:           u.Fragment,
		Server:         u.Hostname(),
		Port:           port,
		Password:       password,
		SNI:            sni,
		SkipCertVerify: common.StringToBool(q.Get("insecure")) || common.StringToBool(q.Get("allowInsecure")),
		Obfs:           q.Get("obfs"),
		ObfsPassword:   q.Get("obfs-password"),
	}, nil
}

func ParseClash(o *yaml.Node) (*Hysteria2, error) {
	type hy2Option struct {
		Name           string   `yaml:"name"`
		Server         string   `yaml:"server"`
		Port           int      `yaml:"port"`
		Password       string   `yaml:"password"`
		SNI            string   `yaml:"sni,omitempty"`
		Alpn           []string `yaml:"alpn,omitempty"`
		SkipCertVerify bool     `yaml:"skip-cert-verify,omitempty"`
		Obfs           string   `yaml:"obfs,omitempty"`
		ObfsPassword   string   `yaml:"obfs-password,omitempty"`
	}
	var option hy2Option
	if err := o.Decode(&option); err != nil {
		return nil, err
	}
	if option.Port <= 0 {
		option.Port = 443
	}
	sni := option.SNI
	if sni == "" {
		sni = option.Server
	}
	return &Hysteria2{
		Name:           option.Name,
		Server:         option.Server,
		Port:           option.Port,
		Password:       option.Password,
		SNI:            sni,
		Alpn:           option.Alpn,
		SkipCertVerify: option.SkipCertVerify,
		Obfs:           option.Obfs,
		ObfsPassword:   option.ObfsPassword,
	}, nil
}

func (s *Hysteria2) ExportToURL() string {
	q := url.Values{}
	if s.SNI != "" {
		q.Set("sni", s.SNI)
	}
	if s.SkipCertVerify {
		q.Set("insecure", "1")
	}
	if s.Obfs != "" {
		q.Set("obfs", s.Obfs)
		if s.ObfsPassword != "" {
			q.Set("obfs-password", s.ObfsPassword)
		}
	}
	u := url.URL{
		Scheme:   "hy2",
		User:     url.User(s.Password),
		Host:     net.JoinHostPort(s.Server, strconv.Itoa(s.Port)),
		RawQuery: q.Encode(),
		Fragment: s.Name,
	}
	return u.String()
}

type hy2Dialer struct {
	serverAddr string
	password   string
	sni        string
	skipVerify bool

	mu     sync.Mutex
	client client.Client
}

func (s *Hysteria2) Dialer() (*dialer.Dialer, error) {
	if s.Server == "" || s.Port <= 0 {
		return nil, fmt.Errorf("%w: invalid hysteria2 server/port", dialer.InvalidParameterErr)
	}
	if s.Obfs != "" && !strings.EqualFold(s.Obfs, "none") {
		return nil, fmt.Errorf("%w: unsupported hysteria2 obfs %q", dialer.UnexpectedFieldErr, s.Obfs)
	}
	d := &hy2Dialer{
		serverAddr: net.JoinHostPort(s.Server, strconv.Itoa(s.Port)),
		password:   s.Password,
		sni:        s.SNI,
		skipVerify: s.SkipCertVerify,
	}
	return dialer.NewDialer(d, true, s.Name, "hysteria2", s.ExportToURL()), nil
}

func (d *hy2Dialer) getClient() (client.Client, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.client != nil {
		return d.client, nil
	}
	c, err := client.NewReconnectableClient(func() (*client.Config, error) {
		addr, err := net.ResolveUDPAddr("udp", d.serverAddr)
		if err != nil {
			return nil, err
		}
		return &client.Config{
			ServerAddr: addr,
			Auth:       d.password,
			TLSConfig: client.TLSConfig{
				ServerName:         d.sni,
				InsecureSkipVerify: d.skipVerify,
			},
		}, nil
	}, nil, false)
	if err != nil {
		return nil, err
	}
	d.client = c
	return c, nil
}

func (d *hy2Dialer) Dial(network, addr string) (net.Conn, error) {
	c, err := d.getClient()
	if err != nil {
		return nil, err
	}
	switch network {
	case "tcp":
		return c.TCP(addr)
	case "udp":
		uc, err := c.UDP()
		if err != nil {
			return nil, err
		}
		return &hy2UDPConn{HyUDPConn: uc, targetAddr: addr}, nil
	default:
		return nil, net.UnknownNetworkError(network)
	}
}

var _ net.PacketConn = (*hy2UDPConn)(nil)

type udpStringAddr string

func (a udpStringAddr) Network() string { return "udp" }
func (a udpStringAddr) String() string  { return string(a) }

type hy2UDPConn struct {
	client.HyUDPConn
	targetAddr string
}

func (c *hy2UDPConn) ReadFrom(b []byte) (int, net.Addr, error) {
	data, addrStr, err := c.HyUDPConn.Receive()
	if err != nil {
		return 0, nil, err
	}
	n := copy(b, data)
	var addr net.Addr
	if ap, parseErr := netip.ParseAddrPort(addrStr); parseErr == nil {
		addr = net.UDPAddrFromAddrPort(ap)
	} else if addrStr != "" {
		addr = udpStringAddr(addrStr)
	} else {
		addr = &net.UDPAddr{}
	}
	return n, addr, nil
}

func (c *hy2UDPConn) WriteTo(b []byte, addr net.Addr) (int, error) {
	target := c.targetAddr
	if addr != nil {
		target = addr.String()
	}
	if err := c.HyUDPConn.Send(b, target); err != nil {
		return 0, err
	}
	return len(b), nil
}

func (c *hy2UDPConn) Read(b []byte) (int, error) {
	n, _, err := c.ReadFrom(b)
	return n, err
}

func (c *hy2UDPConn) Write(b []byte) (int, error) {
	return c.WriteTo(b, nil)
}

func (c *hy2UDPConn) LocalAddr() net.Addr                { return &net.UDPAddr{} }
func (c *hy2UDPConn) RemoteAddr() net.Addr               { return &net.UDPAddr{} }
func (c *hy2UDPConn) SetDeadline(t time.Time) error      { return nil }
func (c *hy2UDPConn) SetReadDeadline(t time.Time) error  { return nil }
func (c *hy2UDPConn) SetWriteDeadline(t time.Time) error { return nil }
