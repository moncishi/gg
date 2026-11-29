package cmd

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mzz2017/gg/config"
	"github.com/mzz2017/gg/dialer"
	_ "github.com/mzz2017/gg/dialer/shadowsocks"
	_ "github.com/mzz2017/gg/dialer/trojan"
	_ "github.com/mzz2017/softwind/protocol/shadowsocks"
	_ "github.com/mzz2017/softwind/protocol/trojanc"
	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

func TestMatchRegion(t *testing.T) {
	cases := []struct {
		name    string
		node    string
		sub     config.Subscription
		want    bool
	}{
		{
			name: "filter disabled ignores region",
			node: "美国·直连·1倍消耗",
			sub:  config.Subscription{RegionFilterEnabled: false, Region: "香港"},
			want: true,
		},
		{
			name: "filter enabled with empty region matches all",
			node: "美国·直连·1倍消耗",
			sub:  config.Subscription{RegionFilterEnabled: true, Region: "  "},
			want: true,
		},
		{
			name: "single keyword match",
			node: "香港二区·移动·1倍消耗",
			sub:  config.Subscription{RegionFilterEnabled: true, Region: "香港"},
			want: true,
		},
		{
			name: "single keyword mismatch",
			node: "美国·直连·1倍消耗",
			sub:  config.Subscription{RegionFilterEnabled: true, Region: "香港"},
			want: false,
		},
		{
			name: "comma separated regions",
			node: "日本家宽·AWSJP·3倍消耗",
			sub:  config.Subscription{RegionFilterEnabled: true, Region: "香港, 日本"},
			want: true,
		},
		{
			name: "pipe regex case insensitive",
			node: "SG-Singapore-01",
			sub:  config.Subscription{RegionFilterEnabled: true, Region: "hk|sg"},
			want: true,
		},
		{
			name: "invalid regex falls back to literal substring",
			node: "Node-[VIP]-01",
			sub:  config.Subscription{RegionFilterEnabled: true, Region: "[VIP"},
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := matchRegion(tc.node, tc.sub); got != tc.want {
				t.Fatalf("matchRegion(%q, %+v) = %v, want %v", tc.node, tc.sub, got, tc.want)
			}
		})
	}
}

func TestPullDialersFromSubscriptionUserAgentAndRegionFilter(t *testing.T) {
	const clashYAML = `proxies:
  - name: 香港-01
    type: ss
    server: 1.1.1.1
    port: 443
    cipher: aes-256-gcm
    password: secret
  - name: 美国-01
    type: trojan
    server: 2.2.2.2
    port: 443
    password: secret
  - name: 新加坡-01
    type: ss
    server: 3.3.3.3
    port: 8388
    cipher: aes-128-gcm
    password: secret
`
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		_, _ = w.Write([]byte(clashYAML))
	}))
	defer srv.Close()

	log := logrus.New()
	log.SetLevel(logrus.ErrorLevel)
	opt := &dialer.GlobalOption{}

	sub := config.Subscription{
		Link:                srv.URL,
		UserAgent:           "clash.meta",
		RegionFilterEnabled: true,
		Region:              "香港,新加坡",
	}
	dialers, err := pullDialersFromSubscription(log, opt, sub)
	if err != nil {
		t.Fatalf("pullDialersFromSubscription failed: %v", err)
	}
	if gotUA != "clash.meta" {
		t.Fatalf("User-Agent = %q, want %q", gotUA, "clash.meta")
	}
	if len(dialers) != 2 {
		t.Fatalf("len(dialers) = %d, want 2", len(dialers))
	}
	if dialers[0].Name() != "香港-01" || dialers[1].Name() != "新加坡-01" {
		t.Fatalf("unexpected dialer names: %q, %q", dialers[0].Name(), dialers[1].Name())
	}
}

func TestConfigBinderSupportsNewSubscriptionFields(t *testing.T) {
	v := viper.New()
	if err := config.NewBinder(v).Bind(config.Params{}); err != nil {
		t.Fatalf("Bind failed: %v", err)
	}
	var p config.Params
	if err := v.Unmarshal(&p); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if p.Subscription.RegionFilterEnabled {
		t.Fatalf("default RegionFilterEnabled = true, want false")
	}
	if err := config.SetValueHierarchicalStruct(&p, "subscription.user_agent", "clash.meta"); err != nil {
		t.Fatalf("set user_agent failed: %v", err)
	}
	if err := config.SetValueHierarchicalStruct(&p, "subscription.region_filter_enabled", "true"); err != nil {
		t.Fatalf("set region_filter_enabled failed: %v", err)
	}
	if err := config.SetValueHierarchicalStruct(&p, "subscription.region", "香港"); err != nil {
		t.Fatalf("set region failed: %v", err)
	}
	if p.Subscription.UserAgent != "clash.meta" || !p.Subscription.RegionFilterEnabled || p.Subscription.Region != "香港" {
		t.Fatalf("unexpected params after set: %+v", p.Subscription)
	}
}

func TestPrioritizeDialersByNamesAndFallbackCache(t *testing.T) {
	d1 := dialer.NewDialer(nil, true, "Node-A", "ss", "ss://a#Node-A")
	d2 := dialer.NewDialer(nil, true, "Node-B", "ss", "ss://b#Node-B")
	d3 := dialer.NewDialer(nil, true, "Node-C", "ss", "ss://c#Node-C")
	d4 := dialer.NewDialer(nil, true, "Node-D", "ss", "ss://d#Node-D")

	ordered := prioritizeDialersByNames([]*dialer.Dialer{d1, d2, d3, d4}, []string{"Node-C", "Node-A"})
	if len(ordered) != 4 || ordered[0].Name() != "Node-C" || ordered[1].Name() != "Node-A" {
		t.Fatalf("unexpected priority order: %v, %v", ordered[0].Name(), ordered[1].Name())
	}

	origParams := config.ParamsObj
	defer func() { config.ParamsObj = origParams }()

	config.ParamsObj = config.Params{
		Subscription: config.Subscription{
			RegionFilterEnabled: true,
			Region:              "Node-",
		},
		Cache: config.Cache{
			Subscription: config.CacheSubscription{
				LastNode:  "ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:1#Node-A",
				Fallback1: "ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:2#Node-B",
				Fallback2: "ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:3#Node-C",
			},
		},
	}

	links := cachedSubscriptionLinks()
	if len(links) != 3 {
		t.Fatalf("expected 3 cached links, got %d", len(links))
	}
	names := extractNodeNamesFromLinks(links)
	if len(names) != 3 || names[0] != "Node-A" || names[1] != "Node-B" || names[2] != "Node-C" {
		t.Fatalf("unexpected extracted names: %v", names)
	}

	log := logrus.New()
	log.SetLevel(logrus.ErrorLevel)
	// When testNode=false, primary cached node is returned immediately.
	got, had := GetDialerFromSubscriptionLastNodeCache(log, &dialer.GlobalOption{}, false, "")
	if !had || got == nil || got.Name() != "Node-A" {
		t.Fatalf("expected Node-A from cache, got %v (had=%v)", got, had)
	}
}
