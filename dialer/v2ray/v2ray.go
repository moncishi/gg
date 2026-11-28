package v2ray

import (
	"encoding/base64"
	"fmt"
	jsoniter "github.com/json-iterator/go"
	"github.com/mzz2017/gg/common"
	"github.com/mzz2017/gg/dialer"
	"github.com/mzz2017/gg/dialer/transport/tls"
	"github.com/mzz2017/gg/dialer/transport/ws"
	"github.com/mzz2017/softwind/protocol"
	"github.com/mzz2017/softwind/transport/grpc"
	"github.com/sagernet/sing-vmess/vless"
	"github.com/sagernet/sing/common/logger"
	M "github.com/sagernet/sing/common/metadata"
	"golang.org/x/net/proxy"
	"gopkg.in/yaml.v3"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

func init() {
	dialer.FromLinkRegister("vmess", NewV2Ray)
	dialer.FromLinkRegister("vless", NewV2Ray)
	dialer.FromClashRegister("vmess", NewVMessFromClashObj)
	dialer.FromClashRegister("vless", NewVlessFromClashObj)
}

type V2Ray struct {
	Ps               string `json:"ps"`
	Add              string `json:"add"`
	Port             string `json:"port"`
	ID               string `json:"id"`
	Aid              string `json:"aid"`
	Net              string `json:"net"`
	Type             string `json:"type"`
	Host             string `json:"host"`
	SNI              string `json:"sni"`
	Path             string `json:"path"`
	TLS              string `json:"tls"`
	Flow             string `json:"flow,omitempty"`
	Alpn             string `json:"alpn,omitempty"`
	Fingerprint      string `json:"fp,omitempty"`
	RealityPublicKey string `json:"pbk,omitempty"`
	RealityShortID   string `json:"sid,omitempty"`
	AllowInsecure    bool   `json:"allowInsecure"`
	UDP              bool   `json:"udp,omitempty"`
	V                string `json:"v"`
	Protocol         string `json:"protocol"`
}

func NewV2Ray(link string, opt *dialer.GlobalOption) (*dialer.Dialer, error) {
	var (
		s   *V2Ray
		err error
	)
	switch {
	case strings.HasPrefix(link, "vmess://"):
		s, err = ParseVmessURL(link)
		if err != nil {
			return nil, err
		}
		if s.Aid != "0" && s.Aid != "" {
			return nil, fmt.Errorf("%w: aid: %v, we only support AEAD encryption", dialer.UnexpectedFieldErr, s.Aid)
		}
	case strings.HasPrefix(link, "vless://"):
		s, err = ParseVlessURL(link)
		if err != nil {
			return nil, err
		}
	default:
		return nil, dialer.InvalidParameterErr
	}
	if opt != nil && opt.AllowInsecure {
		s.AllowInsecure = true
	}
	return s.DialerWithNext(opt.BaseDialer())
}

func NewVMessFromClashObj(o *yaml.Node, opt *dialer.GlobalOption) (*dialer.Dialer, error) {
	s, err := ParseClashVMess(o)
	if err != nil {
		return nil, err
	}
	if opt != nil && opt.AllowInsecure {
		s.AllowInsecure = true
	}
	return s.DialerWithNext(opt.BaseDialer())
}

func NewVlessFromClashObj(o *yaml.Node, opt *dialer.GlobalOption) (*dialer.Dialer, error) {
	s, err := ParseClashVLESS(o)
	if err != nil {
		return nil, err
	}
	if opt != nil && opt.AllowInsecure {
		s.AllowInsecure = true
	}
	return s.DialerWithNext(opt.BaseDialer())
}

func (s *V2Ray) Dialer() (data *dialer.Dialer, err error) {
	return s.DialerWithNext(dialer.SymmetricDirect)
}

func (s *V2Ray) DialerWithNext(next proxy.Dialer) (data *dialer.Dialer, err error) {
	d := next
	if d == nil {
		d = dialer.SymmetricDirect
	}

	switch strings.ToLower(s.Net) {
	case "ws":
		scheme := "ws"
		if s.TLS == "tls" || s.TLS == "xtls" {
			scheme = "wss"
		}
		sni := s.SNI
		if sni == "" {
			sni = s.Host
		}
		u := url.URL{
			Scheme: scheme,
			Host:   net.JoinHostPort(s.Add, s.Port),
			Path:   s.Path,
			RawQuery: url.Values{
				"host": []string{s.Host},
				"sni":  []string{sni},
			}.Encode(),
		}
		d, err = ws.NewWs(u.String(), d)
		if err != nil {
			return nil, err
		}
	case "tcp":
		if s.TLS == "reality" || s.RealityPublicKey != "" {
			sni := s.SNI
			if sni == "" {
				sni = s.Host
			}
			d = &realityTransportDialer{
				next:        d,
				proxyAddr:   net.JoinHostPort(s.Add, s.Port),
				serverName:  sni,
				publicKey:   s.RealityPublicKey,
				shortID:     s.RealityShortID,
				fingerprint: s.Fingerprint,
			}
		} else if s.TLS == "tls" || s.TLS == "xtls" {
			sni := s.SNI
			if sni == "" {
				sni = s.Host
			}
			if s.Fingerprint != "" || s.Alpn != "" {
				var alpn []string
				for _, a := range strings.Split(s.Alpn, ",") {
					a = strings.TrimSpace(a)
					if a != "" {
						alpn = append(alpn, a)
					}
				}
				d = &utlsTransportDialer{
					next:          d,
					serverName:    sni,
					alpn:          alpn,
					allowInsecure: s.AllowInsecure,
					fingerprint:   s.Fingerprint,
				}
			} else {
				u := url.URL{
					Scheme: "tls",
					Host:   net.JoinHostPort(s.Add, s.Port),
					RawQuery: url.Values{
						"sni":           []string{sni},
						"allowInsecure": []string{common.BoolToString(s.AllowInsecure)},
					}.Encode(),
				}
				d, err = tls.NewTls(u.String(), d)
				if err != nil {
					return nil, err
				}
			}
		}
		if s.Type != "none" && s.Type != "" {
			return nil, fmt.Errorf("%w: type: %v", dialer.UnexpectedFieldErr, s.Type)
		}
	case "grpc":
		sni := s.SNI
		if sni == "" {
			sni = s.Host
		}
		serviceName := s.Path
		if serviceName == "" {
			serviceName = "GunService"
		}
		d = &grpc.Dialer{
			NextDialer:    &protocol.DialerConverter{Dialer: d},
			ServiceName:   serviceName,
			ServerName:    sni,
			AllowInsecure: s.AllowInsecure,
		}
	default:
		return nil, fmt.Errorf("%w: network: %v", dialer.UnexpectedFieldErr, s.Net)
	}

	if s.Protocol == "vless" {
		vc, err := vless.NewClient(s.ID, s.Flow, logger.NOP())
		if err != nil {
			return nil, err
		}
		vd := &vlessDialer{
			transport: vc,
			next:      d,
			proxyAddr: net.JoinHostPort(s.Add, s.Port),
		}
		return dialer.NewDialer(vd, true, s.Ps, s.Protocol, s.ExportToURL()), nil
	}

	if d, err = protocol.NewDialer(s.Protocol, d, protocol.Header{
		ProxyAddress: net.JoinHostPort(s.Add, s.Port),
		Cipher:       "aes-128-gcm",
		Password:     s.ID,
		IsClient:     true,
	}); err != nil {
		return nil, err
	}
	return dialer.NewDialer(d, true, s.Ps, s.Protocol, s.ExportToURL()), nil
}

type realityTransportDialer struct {
	next        proxy.Dialer
	proxyAddr   string
	serverName  string
	publicKey   string
	shortID     string
	fingerprint string
}

func (r *realityTransportDialer) Dial(network, addr string) (net.Conn, error) {
	rc, err := r.next.Dial("tcp", addr)
	if err != nil {
		return nil, err
	}
	return tls.DialReality(rc, r.serverName, r.publicKey, r.shortID, r.fingerprint)
}

type utlsTransportDialer struct {
	next          proxy.Dialer
	serverName    string
	alpn          []string
	allowInsecure bool
	fingerprint   string
}

func (u *utlsTransportDialer) Dial(network, addr string) (net.Conn, error) {
	rc, err := u.next.Dial("tcp", addr)
	if err != nil {
		return nil, err
	}
	return tls.DialUTLS(rc, u.serverName, u.alpn, u.allowInsecure, u.fingerprint)
}

type vlessDialer struct {
	transport *vless.Client
	next      proxy.Dialer
	proxyAddr string
}

func (v *vlessDialer) Dial(network, addr string) (net.Conn, error) {
	dest := M.ParseSocksaddr(addr)
	if !dest.IsValid() || dest.Port == 0 {
		return nil, fmt.Errorf("invalid target address: %v", addr)
	}
	conn, err := v.next.Dial("tcp", v.proxyAddr)
	if err != nil {
		return nil, err
	}
	switch network {
	case "tcp":
		c, err := v.transport.DialConn(conn, dest)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		return c, nil
	case "udp":
		pc, err := v.transport.DialPacketConn(conn, dest)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		return &vlessPacketConnAdapter{PacketConn: pc, remoteAddr: conn.RemoteAddr(), writeAddr: dest}, nil
	default:
		_ = conn.Close()
		return nil, net.UnknownNetworkError(network)
	}
}

type vlessPacketConnAdapter struct {
	net.PacketConn
	remoteAddr net.Addr
	writeAddr  net.Addr
}

func (c *vlessPacketConnAdapter) Read(b []byte) (int, error) {
	n, _, err := c.PacketConn.ReadFrom(b)
	return n, err
}

func (c *vlessPacketConnAdapter) Write(b []byte) (int, error) {
	return c.PacketConn.WriteTo(b, c.writeAddr)
}

func (c *vlessPacketConnAdapter) RemoteAddr() net.Addr {
	return c.remoteAddr
}

func ParseClashVMess(o *yaml.Node) (data *V2Ray, err error) {
	type WSOptions struct {
		Path                string            `yaml:"path,omitempty"`
		Headers             map[string]string `yaml:"headers,omitempty"`
		MaxEarlyData        int               `yaml:"max-early-data,omitempty"`
		EarlyDataHeaderName string            `yaml:"early-data-header-name,omitempty"`
	}
	type GrpcOptions struct {
		GrpcServiceName string `proxy:"grpc-service-name,omitempty"`
	}
	type HTTP2Options struct {
		Host []string `proxy:"host,omitempty"`
		Path string   `proxy:"path,omitempty"`
	}
	type VmessOption struct {
		Name           string       `yaml:"name"`
		Server         string       `yaml:"server"`
		Port           int          `yaml:"port"`
		UUID           string       `yaml:"uuid"`
		AlterID        int          `yaml:"alterId"`
		Cipher         string       `yaml:"cipher"`
		UDP            bool         `yaml:"udp,omitempty"`
		Network        string       `yaml:"network,omitempty"`
		TLS            bool         `yaml:"tls,omitempty"`
		SkipCertVerify bool         `yaml:"skip-cert-verify,omitempty"`
		ServerName     string       `yaml:"servername,omitempty"`
		HTTPOpts       interface{}  `yaml:"http-opts,omitempty"`
		HTTP2Opts      HTTP2Options `yaml:"h2-opts,omitempty"`
		GrpcOpts       GrpcOptions  `yaml:"grpc-opts,omitempty"`
		WSOpts         WSOptions    `yaml:"ws-opts,omitempty"`
	}
	var option VmessOption
	if err = o.Decode(&option); err != nil {
		return nil, err
	}

	if option.Network == "" {
		option.Network = "tcp"
	}
	var (
		path string
		host string
		alpn string
	)
	switch option.Network {
	case "ws":
		path = option.WSOpts.Path
		host = option.WSOpts.Headers["Host"]
		alpn = "http/1.1"
	case "grpc":
		path = option.GrpcOpts.GrpcServiceName
	case "h2":
		host = strings.Join(option.HTTP2Opts.Host, ",")
		path = option.HTTP2Opts.Path
		alpn = "h2"
	case "http":
		// TODO
	}
	s := &V2Ray{
		Ps:            option.Name,
		Add:           option.Server,
		Port:          strconv.Itoa(option.Port),
		ID:            option.UUID,
		Aid:           strconv.Itoa(option.AlterID),
		Net:           option.Network,
		Type:          "none", // FIXME
		Host:          host,
		SNI:           option.ServerName,
		Path:          path,
		AllowInsecure: option.SkipCertVerify,
		Alpn:          alpn,
		V:             "2",
		Protocol:      "vmess",
	}
	if option.TLS {
		s.TLS = "tls"
	}
	return s, nil
}
func ParseClashVLESS(o *yaml.Node) (data *V2Ray, err error) {
	type WSOptions struct {
		Path    string            `yaml:"path,omitempty"`
		Headers map[string]string `yaml:"headers,omitempty"`
	}
	type GrpcOptions struct {
		GrpcServiceName string `yaml:"grpc-service-name,omitempty"`
	}
	type HTTP2Options struct {
		Host []string `yaml:"host,omitempty"`
		Path string   `yaml:"path,omitempty"`
	}
	type RealityOptions struct {
		PublicKey string `yaml:"public-key,omitempty"`
		ShortID   string `yaml:"short-id,omitempty"`
	}
	type VlessOption struct {
		Name              string         `yaml:"name"`
		Server            string         `yaml:"server"`
		Port              int            `yaml:"port"`
		UUID              string         `yaml:"uuid"`
		UDP               bool           `yaml:"udp,omitempty"`
		Network           string         `yaml:"network,omitempty"`
		TLS               bool           `yaml:"tls,omitempty"`
		SkipCertVerify    bool           `yaml:"skip-cert-verify,omitempty"`
		ServerName        string         `yaml:"servername,omitempty"`
		SNI               string         `yaml:"sni,omitempty"`
		Flow              string         `yaml:"flow,omitempty"`
		ClientFingerprint string         `yaml:"client-fingerprint,omitempty"`
		Alpn              []string       `yaml:"alpn,omitempty"`
		HTTP2Opts         HTTP2Options   `yaml:"h2-opts,omitempty"`
		GrpcOpts          GrpcOptions    `yaml:"grpc-opts,omitempty"`
		WSOpts            WSOptions      `yaml:"ws-opts,omitempty"`
		RealityOpts       RealityOptions `yaml:"reality-opts,omitempty"`
	}
	var option VlessOption
	if err = o.Decode(&option); err != nil {
		return nil, err
	}
	if option.Network == "" {
		option.Network = "tcp"
	}
	var path, host string
	switch strings.ToLower(option.Network) {
	case "ws":
		path = option.WSOpts.Path
		host = option.WSOpts.Headers["Host"]
	case "grpc":
		path = option.GrpcOpts.GrpcServiceName
	case "h2":
		host = strings.Join(option.HTTP2Opts.Host, ",")
		path = option.HTTP2Opts.Path
	}
	sni := option.ServerName
	if sni == "" {
		sni = option.SNI
	}
	s := &V2Ray{
		Ps:               option.Name,
		Add:              option.Server,
		Port:             strconv.Itoa(option.Port),
		ID:               option.UUID,
		Net:              option.Network,
		Type:             "none",
		Host:             host,
		SNI:              sni,
		Path:             path,
		Flow:             option.Flow,
		Alpn:             strings.Join(option.Alpn, ","),
		Fingerprint:      option.ClientFingerprint,
		RealityPublicKey: option.RealityOpts.PublicKey,
		RealityShortID:   option.RealityOpts.ShortID,
		AllowInsecure:    option.SkipCertVerify,
		UDP:              option.UDP,
		Protocol:         "vless",
	}
	if s.RealityPublicKey != "" {
		s.TLS = "reality"
	} else if option.TLS {
		s.TLS = "tls"
	} else {
		s.TLS = "none"
	}
	return s, nil
}

func ParseVlessURL(vlessURL string) (data *V2Ray, err error) {
	u, err := url.Parse(vlessURL)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	data = &V2Ray{
		Ps:               u.Fragment,
		Add:              u.Hostname(),
		Port:             u.Port(),
		ID:               u.User.String(),
		Net:              q.Get("type"),
		Type:             q.Get("headerType"),
		SNI:              q.Get("sni"),
		Host:             q.Get("host"),
		Path:             q.Get("path"),
		TLS:              q.Get("security"),
		Flow:             q.Get("flow"),
		Alpn:             q.Get("alpn"),
		Fingerprint:      q.Get("fp"),
		RealityPublicKey: q.Get("pbk"),
		RealityShortID:   q.Get("sid"),
		AllowInsecure:    common.StringToBool(q.Get("allowInsecure")),
		Protocol:         "vless",
	}
	if data.Net == "" {
		data.Net = "tcp"
	}
	if data.Net == "grpc" {
		data.Path = q.Get("serviceName")
	}
	if data.Type == "" {
		data.Type = "none"
	}
	if data.TLS == "" {
		data.TLS = "none"
	}
	if data.Type == "mkcp" || data.Type == "kcp" {
		data.Path = q.Get("seed")
	}
	return data, nil
}

func ParseVmessURL(vmess string) (data *V2Ray, err error) {
	var info V2Ray
	// perform base64 decoding and unmarshal to VmessInfo
	raw, err := common.Base64StdDecode(vmess[8:])
	if err != nil {
		raw, err = common.Base64URLDecode(vmess[8:])
	}
	if err != nil {
		// not in json format, try to resolve as vmess://BASE64(Security:ID@Add:Port)?remarks=Ps&obfsParam=Host&Path=Path&obfs=Net&tls=TLS
		var u *url.URL
		u, err = url.Parse(vmess)
		if err != nil {
			return
		}
		re := regexp.MustCompile(`.*:(.+)@(.+):(\d+)`)
		s := strings.Split(vmess[8:], "?")[0]
		s, err = common.Base64StdDecode(s)
		if err != nil {
			s, err = common.Base64URLDecode(s)
		}
		subMatch := re.FindStringSubmatch(s)
		if subMatch == nil {
			err = fmt.Errorf("unrecognized vmess address")
			return
		}
		q := u.Query()
		ps := q.Get("remarks")
		if ps == "" {
			ps = q.Get("remark")
		}
		obfs := q.Get("obfs")
		obfsParam := q.Get("obfsParam")
		path := q.Get("path")
		if obfs == "kcp" || obfs == "mkcp" {
			m := make(map[string]string)
			//cater to v2rayN definition
			_ = jsoniter.Unmarshal([]byte(obfsParam), &m)
			path = m["seed"]
			obfsParam = ""
		}
		aid := q.Get("alterId")
		if aid == "" {
			aid = q.Get("aid")
		}
		info = V2Ray{
			ID:            subMatch[1],
			Add:           subMatch[2],
			Port:          subMatch[3],
			Ps:            ps,
			Host:          obfsParam,
			Path:          path,
			Net:           obfs,
			Aid:           aid,
			TLS:           map[string]string{"1": "tls"}[q.Get("tls")],
			AllowInsecure: common.StringToBool(q.Get("allowInsecure")),
		}
		if info.Net == "websocket" {
			info.Net = "ws"
		}
	} else {
		err = jsoniter.Unmarshal([]byte(raw), &info)
		if err != nil {
			return
		}
	}
	// correct the wrong vmess as much as possible
	if strings.HasPrefix(info.Host, "/") && info.Path == "" {
		info.Path = info.Host
		info.Host = ""
	}
	if info.Aid == "" {
		info.Aid = "0"
	}
	info.Protocol = "vmess"
	return &info, nil
}

func (s *V2Ray) ExportToURL() string {
	switch s.Protocol {
	case "vless":
		// https://github.com/XTLS/Xray-core/issues/91
		var query = make(url.Values)
		common.SetValue(&query, "type", s.Net)
		common.SetValue(&query, "security", s.TLS)
		switch s.Net {
		case "websocket", "ws", "http", "h2":
			common.SetValue(&query, "path", s.Path)
			common.SetValue(&query, "host", s.Host)
		case "mkcp", "kcp":
			common.SetValue(&query, "headerType", s.Type)
			common.SetValue(&query, "seed", s.Path)
		case "tcp":
			common.SetValue(&query, "headerType", s.Type)
			common.SetValue(&query, "host", s.Host)
			common.SetValue(&query, "path", s.Path)
		case "grpc":
			common.SetValue(&query, "serviceName", s.Path)
		}
		//TODO: QUIC
		if s.TLS != "none" {
			sni := s.SNI
			if sni == "" {
				sni = s.Host
			}
			common.SetValue(&query, "sni", sni)
			common.SetValue(&query, "alpn", s.Alpn)
			common.SetValue(&query, "fp", s.Fingerprint)
			common.SetValue(&query, "allowInsecure", common.BoolToString(s.AllowInsecure))
		}
		if s.TLS == "reality" || s.RealityPublicKey != "" {
			common.SetValue(&query, "pbk", s.RealityPublicKey)
			common.SetValue(&query, "sid", s.RealityShortID)
		}
		if s.Flow != "" {
			common.SetValue(&query, "flow", s.Flow)
		}

		U := url.URL{
			Scheme:   "vless",
			User:     url.User(s.ID),
			Host:     net.JoinHostPort(s.Add, s.Port),
			RawQuery: query.Encode(),
			Fragment: s.Ps,
		}
		return U.String()
	case "vmess":
		s.V = "2"
		b, _ := jsoniter.Marshal(s)
		return "vmess://" + strings.TrimSuffix(base64.StdEncoding.EncodeToString(b), "=")
	}
	//log.Warn("unexpected protocol: %v", v.Protocol)
	return ""
}
