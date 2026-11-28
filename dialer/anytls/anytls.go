package anytls

import (
	"anytls/proxy/padding"
	"anytls/proxy/session"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mzz2017/gg/common"
	"github.com/mzz2017/gg/dialer"
	"github.com/mzz2017/gg/dialer/transport/tls"
	"github.com/sagernet/sing/common/buf"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/common/uot"
	"golang.org/x/net/proxy"
	"gopkg.in/yaml.v3"
)

func init() {
	dialer.FromLinkRegister("anytls", NewAnyTLSFromLink)
	dialer.FromClashRegister("anytls", NewAnyTLSFromClashObj)
}

type AnyTLS struct {
	Name                     string   `json:"name"`
	Server                   string   `json:"server"`
	Port                     int      `json:"port"`
	Password                 string   `json:"password"`
	SNI                      string   `json:"sni"`
	Alpn                     []string `json:"alpn"`
	Fingerprint              string   `json:"client-fingerprint"`
	SkipCertVerify           bool     `json:"skip-cert-verify"`
	UDP                      bool     `json:"udp"`
	IdleSessionCheckInterval int      `json:"idle-session-check-interval"`
	IdleSessionTimeout       int      `json:"idle-session-timeout"`
	MinIdleSession           int      `json:"min-idle-session"`
}

func NewAnyTLSFromLink(link string, opt *dialer.GlobalOption) (*dialer.Dialer, error) {
	s, err := ParseAnyTLSURL(link)
	if err != nil {
		return nil, err
	}
	if opt != nil && opt.AllowInsecure {
		s.SkipCertVerify = true
	}
	return s.DialerWithNext(opt.BaseDialer())
}

func NewAnyTLSFromClashObj(o *yaml.Node, opt *dialer.GlobalOption) (*dialer.Dialer, error) {
	s, err := ParseClash(o)
	if err != nil {
		return nil, err
	}
	if opt != nil && opt.AllowInsecure {
		s.SkipCertVerify = true
	}
	return s.DialerWithNext(opt.BaseDialer())
}

func ParseAnyTLSURL(link string) (*AnyTLS, error) {
	u, err := url.Parse(link)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "anytls" {
		return nil, fmt.Errorf("%w: unexpected scheme %q", dialer.InvalidParameterErr, u.Scheme)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port <= 0 {
		return nil, fmt.Errorf("%w: invalid port %q", dialer.InvalidParameterErr, u.Port())
	}
	password := u.User.Username()
	if p, ok := u.User.Password(); ok && password == "" {
		password = p
	}
	q := u.Query()
	sni := q.Get("sni")
	if sni == "" {
		sni = u.Hostname()
	}
	var alpn []string
	if a := q.Get("alpn"); a != "" {
		for _, item := range strings.Split(a, ",") {
			if item = strings.TrimSpace(item); item != "" {
				alpn = append(alpn, item)
			}
		}
	}
	udp := true
	if uVal := q.Get("udp"); uVal != "" {
		udp = common.StringToBool(uVal)
	}
	return &AnyTLS{
		Name:           u.Fragment,
		Server:         u.Hostname(),
		Port:           port,
		Password:       password,
		SNI:            sni,
		Alpn:           alpn,
		Fingerprint:    q.Get("fp"),
		SkipCertVerify: common.StringToBool(q.Get("insecure")) || common.StringToBool(q.Get("allowInsecure")) || common.StringToBool(q.Get("skip-cert-verify")),
		UDP:            udp,
	}, nil
}

func ParseClash(o *yaml.Node) (*AnyTLS, error) {
	type anytlsOption struct {
		Name                     string   `yaml:"name"`
		Server                   string   `yaml:"server"`
		Port                     int      `yaml:"port"`
		Password                 string   `yaml:"password"`
		SNI                      string   `yaml:"sni,omitempty"`
		ServerName               string   `yaml:"servername,omitempty"`
		Alpn                     []string `yaml:"alpn,omitempty"`
		ClientFingerprint        string   `yaml:"client-fingerprint,omitempty"`
		SkipCertVerify           bool     `yaml:"skip-cert-verify,omitempty"`
		UDP                      bool     `yaml:"udp,omitempty"`
		IdleSessionCheckInterval int      `yaml:"idle-session-check-interval,omitempty"`
		IdleSessionTimeout       int      `yaml:"idle-session-timeout,omitempty"`
		MinIdleSession           int      `yaml:"min-idle-session,omitempty"`
	}
	var option anytlsOption
	if err := o.Decode(&option); err != nil {
		return nil, err
	}
	sni := option.SNI
	if sni == "" {
		sni = option.ServerName
	}
	if sni == "" {
		sni = option.Server
	}
	return &AnyTLS{
		Name:                     option.Name,
		Server:                   option.Server,
		Port:                     option.Port,
		Password:                 option.Password,
		SNI:                      sni,
		Alpn:                     option.Alpn,
		Fingerprint:              option.ClientFingerprint,
		SkipCertVerify:           option.SkipCertVerify,
		UDP:                      option.UDP,
		IdleSessionCheckInterval: option.IdleSessionCheckInterval,
		IdleSessionTimeout:       option.IdleSessionTimeout,
		MinIdleSession:           option.MinIdleSession,
	}, nil
}

func (s *AnyTLS) ExportToURL() string {
	q := url.Values{}
	if s.SNI != "" {
		q.Set("sni", s.SNI)
	}
	if s.SkipCertVerify {
		q.Set("insecure", "1")
	}
	if s.Fingerprint != "" {
		q.Set("fp", s.Fingerprint)
	}
	if len(s.Alpn) > 0 {
		q.Set("alpn", strings.Join(s.Alpn, ","))
	}
	q.Set("udp", common.BoolToString(s.UDP))
	u := url.URL{
		Scheme:   "anytls",
		User:     url.User(s.Password),
		Host:     net.JoinHostPort(s.Server, strconv.Itoa(s.Port)),
		RawQuery: q.Encode(),
		Fragment: s.Name,
	}
	return u.String()
}

type anytlsDialer struct {
	next           proxy.Dialer
	proxyAddr      string
	sni            string
	alpn           []string
	fingerprint    string
	skipVerify     bool
	passwordSha256 [32]byte
	sessionClient  *session.Client
}

func (s *AnyTLS) Dialer() (*dialer.Dialer, error) {
	return s.DialerWithNext(dialer.SymmetricDirect)
}

func (s *AnyTLS) DialerWithNext(next proxy.Dialer) (*dialer.Dialer, error) {
	if s.Server == "" || s.Port <= 0 {
		return nil, fmt.Errorf("%w: invalid anytls server/port", dialer.InvalidParameterErr)
	}
	if next == nil {
		next = dialer.SymmetricDirect
	}
	d := &anytlsDialer{
		next:           next,
		proxyAddr:      net.JoinHostPort(s.Server, strconv.Itoa(s.Port)),
		sni:            s.SNI,
		alpn:           s.Alpn,
		fingerprint:    s.Fingerprint,
		skipVerify:     s.SkipCertVerify,
		passwordSha256: sha256.Sum256([]byte(s.Password)),
	}
	checkInterval := time.Duration(s.IdleSessionCheckInterval) * time.Second
	idleTimeout := time.Duration(s.IdleSessionTimeout) * time.Second
	d.sessionClient = session.NewClient(
		context.Background(),
		d.createOutboundConnection,
		&padding.DefaultPaddingFactory,
		checkInterval,
		idleTimeout,
		s.MinIdleSession,
		false,
	)
	return dialer.NewDialer(d, s.UDP, s.Name, "anytls", s.ExportToURL()), nil
}

func (d *anytlsDialer) createOutboundConnection(ctx context.Context) (net.Conn, error) {
	var (
		rawConn net.Conn
		err     error
	)
	if d.next != nil && d.next != dialer.SymmetricDirect {
		rawConn, err = (&dialer.ContextDialer{Dialer: d.next}).DialContext(ctx, "tcp", d.proxyAddr)
	} else {
		rawConn, err = (&net.Dialer{}).DialContext(ctx, "tcp", d.proxyAddr)
	}
	if err != nil {
		return nil, err
	}
	conn, err := tls.DialUTLS(rawConn, d.sni, d.alpn, d.skipVerify, d.fingerprint)
	if err != nil {
		return nil, err
	}

	b := buf.NewPacket()
	defer b.Release()
	b.Write(d.passwordSha256[:])
	var paddingLen int
	if pad := padding.DefaultPaddingFactory.Load().GenerateRecordPayloadSizes(0); len(pad) > 0 {
		paddingLen = pad[0]
	}
	binary.BigEndian.PutUint16(b.Extend(2), uint16(paddingLen))
	if paddingLen > 0 {
		b.WriteZeroN(paddingLen)
	}
	if _, err := b.WriteTo(conn); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func (d *anytlsDialer) Dial(network, addr string) (net.Conn, error) {
	dest := M.ParseSocksaddr(addr)
	if !dest.IsValid() || dest.Port == 0 {
		return nil, fmt.Errorf("invalid target address: %v", addr)
	}
	ctx := context.Background()
	switch network {
	case "tcp":
		stream, err := d.sessionClient.CreateStream(ctx)
		if err != nil {
			return nil, err
		}
		if err := M.SocksaddrSerializer.WriteAddrPort(stream, dest); err != nil {
			_ = stream.Close()
			return nil, err
		}
		return stream, nil
	case "udp":
		stream, err := d.sessionClient.CreateStream(ctx)
		if err != nil {
			return nil, err
		}
		if err := M.SocksaddrSerializer.WriteAddrPort(stream, uot.RequestDestination(2)); err != nil {
			_ = stream.Close()
			return nil, err
		}
		uotConn := uot.NewLazyConn(stream, uot.Request{Destination: dest})
		return &uotConnAdapter{PacketConn: uotConn, remoteAddr: stream.RemoteAddr(), writeAddr: dest}, nil
	default:
		return nil, net.UnknownNetworkError(network)
	}
}

type uotConnAdapter struct {
	net.PacketConn
	remoteAddr net.Addr
	writeAddr  net.Addr
}

func (c *uotConnAdapter) Read(b []byte) (int, error) {
	n, _, err := c.PacketConn.ReadFrom(b)
	return n, err
}

func (c *uotConnAdapter) Write(b []byte) (int, error) {
	return c.PacketConn.WriteTo(b, c.writeAddr)
}

func (c *uotConnAdapter) RemoteAddr() net.Addr {
	return c.remoteAddr
}
