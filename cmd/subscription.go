package cmd

import (
	"encoding/json"
	"fmt"
	"github.com/mzz2017/gg/common"
	"github.com/mzz2017/gg/config"
	"github.com/mzz2017/gg/dialer"
	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

type ClashConfig struct {
	Proxy []yaml.Node `yaml:"proxies"`
}

type SIP008 struct {
	Version        int            `json:"version"`
	Servers        []SIP008Server `json:"servers"`
	BytesUsed      int64          `json:"bytes_used"`
	BytesRemaining int64          `json:"bytes_remaining"`
}

type SIP008Server struct {
	Id         string `json:"id"`
	Remarks    string `json:"remarks"`
	Server     string `json:"server"`
	ServerPort int    `json:"server_port"`
	Password   string `json:"password"`
	Method     string `json:"method"`
	Plugin     string `json:"plugin"`
	PluginOpts string `json:"plugin_opts"`
}

func resolveSubscriptionAsClash(log *logrus.Logger, opt *dialer.GlobalOption, b []byte) (dialers []*dialer.Dialer, err error) {
	log.Traceln("try to resolve as Clash")

	// base64 decode
	raw, e := common.Base64StdDecode(string(b))
	if e != nil {
		raw, _ = common.Base64URLDecode(string(b))
	}

	var conf ClashConfig
	if err = yaml.NewDecoder(strings.NewReader(raw)).Decode(&conf); err != nil {
		return nil, err
	}
	for i, node := range conf.Proxy {
		d, e := dialer.NewFromClash(&node, opt)
		if e != nil {
			log.Tracef("proxies[%v]: %v\n", i, e)
			continue
		}
		dialers = append(dialers, d)
	}
	return dialers, nil
}

func resolveSubscriptionAsBase64(log *logrus.Logger, opt *dialer.GlobalOption, b []byte) (dialers []*dialer.Dialer) {
	log.Traceln("try to resolve as base64")

	// base64 decode
	raw, e := common.Base64StdDecode(string(b))
	if e != nil {
		raw, _ = common.Base64URLDecode(string(b))
	}
	lines := strings.Split(raw, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		d, e := GetDialerFromLink(line, opt, false, "")
		if e != nil {
			log.Tracef("%v: %v\n", e, line)
			continue
		}
		dialers = append(dialers, d)
	}
	return dialers
}

func resolveSubscriptionAsSIP008(log *logrus.Logger, opt *dialer.GlobalOption, b []byte) (dialers []*dialer.Dialer, err error) {
	log.Traceln("try to resolve as SIP008")

	var sip SIP008
	err = json.Unmarshal(b, &sip)
	if err != nil {
		return
	}
	if sip.Version != 1 || sip.Servers == nil {
		return nil, fmt.Errorf("does not seems like a SIP008 subscription")
	}
	for i, server := range sip.Servers {
		u := url.URL{
			Scheme:   "ss",
			User:     url.UserPassword(server.Method, server.Password),
			Host:     net.JoinHostPort(server.Server, strconv.Itoa(server.ServerPort)),
			RawQuery: url.Values{"plugin": []string{server.PluginOpts}}.Encode(),
			Fragment: server.Remarks,
		}
		d, e := dialer.NewFromLink("shadowsocks", u.String(), opt)
		if e != nil {
			log.Tracef("servers[%v]: %v\n", i, e)
			continue
		}
		dialers = append(dialers, d)
	}
	return
}

func fetchSubscription(subscription string, userAgent string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, subscription, nil)
	if err != nil {
		return nil, err
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("unexpected HTTP status: %s", resp.Status)
	}
	return io.ReadAll(resp.Body)
}

func matchRegion(name string, sub config.Subscription) bool {
	if !sub.RegionFilterEnabled {
		return true
	}
	pattern := strings.TrimSpace(sub.Region)
	if pattern == "" {
		return true
	}
	// Support comma-separated keywords/patterns (including Chinese comma) as well as regex like "香港|HK".
	normalized := strings.ReplaceAll(pattern, "，", ",")
	tokens := strings.Split(normalized, ",")
	hasToken := false
	for _, token := range tokens {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		hasToken = true
		if re, err := regexp.Compile("(?i)" + token); err == nil {
			if re.MatchString(name) {
				return true
			}
		} else if strings.Contains(strings.ToLower(name), strings.ToLower(token)) {
			return true
		}
	}
	return !hasToken
}

func filterDialersByRegion(log *logrus.Logger, dialers []*dialer.Dialer, sub config.Subscription) []*dialer.Dialer {
	if !sub.RegionFilterEnabled || strings.TrimSpace(sub.Region) == "" {
		return dialers
	}
	filtered := make([]*dialer.Dialer, 0, len(dialers))
	for _, d := range dialers {
		if matchRegion(d.Name(), sub) {
			filtered = append(filtered, d)
		} else {
			log.Tracef("skip node %q by region filter %q", d.Name(), sub.Region)
		}
	}
	if len(filtered) == 0 {
		log.Warnf("Region filter %q matched 0/%d nodes", sub.Region, len(dialers))
	} else {
		log.Infof("Region filter %q matched %d/%d nodes", sub.Region, len(filtered), len(dialers))
	}
	return filtered
}

func pullDialersFromSubscription(log *logrus.Logger, opt *dialer.GlobalOption, sub config.Subscription) (dialers []*dialer.Dialer, err error) {
	b, err := fetchSubscription(sub.Link, sub.UserAgent)
	if err != nil {
		return nil, err
	}
	if dialers, err = resolveSubscriptionAsSIP008(log, opt, b); err == nil {
		return filterDialersByRegion(log, dialers, sub), nil
	} else {
		log.Traceln(err)
	}
	if dialers, err = resolveSubscriptionAsClash(log, opt, b); err == nil {
		return filterDialersByRegion(log, dialers, sub), nil
	} else {
		log.Traceln(err)
	}
	return filterDialersByRegion(log, resolveSubscriptionAsBase64(log, opt, b), sub), nil
}
