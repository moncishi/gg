package config

type Subscription struct {
	Link                string `mapstructure:"link"`
	Select              string `mapstructure:"select" default:"first"`
	CacheLastNode       bool   `mapstructure:"cache_last_node" default:"true"`
	UserAgent           string `mapstructure:"user_agent"`
	RegionFilterEnabled bool   `mapstructure:"region_filter_enabled" default:"false"`
	Region              string `mapstructure:"region"`
}
type FrontSubscription struct {
	Link                string `mapstructure:"link"`
	Select              string `mapstructure:"select" default:"fastest"`
	CacheLastNode       bool   `mapstructure:"cache_last_node" default:"true"`
	UserAgent           string `mapstructure:"user_agent" default:"clash.meta"`
	RegionFilterEnabled bool   `mapstructure:"region_filter_enabled" default:"false"`
	Region              string `mapstructure:"region"`
}
type Cache struct {
	Subscription      CacheSubscription `mapstructure:"subscription"`
	FrontSubscription CacheSubscription `mapstructure:"front_subscription"`
}
type CacheSubscription struct {
	LastNode  string `mapstructure:"last_node"`
	Fallback1 string `mapstructure:"fallback_1"`
	Fallback2 string `mapstructure:"fallback_2"`
}
type Params struct {
	Node              string            `mapstructure:"node"`
	DialerProxy       string            `mapstructure:"dialer_proxy"`
	Subscription      Subscription      `mapstructure:"subscription"`
	FrontSubscription FrontSubscription `mapstructure:"front_subscription"`

	Cache Cache `mapstructure:"cache"`

	NoUDP         bool `mapstructure:"no_udp"`
	ProxyPrivate  bool `mapstructure:"proxy_private"`
	AllowInsecure bool `mapstructure:"allow_insecure"`

	TestNode    bool   `mapstructure:"test_node_before_use" default:"true"`
	TestMode    string `mapstructure:"test_mode" default:"fast"`
	TestTimeout int    `mapstructure:"test_timeout" default:"5"`
	TestURL     string `mapstructure:"test_url" default:"https://connectivitycheck.gstatic.com/generate_204"`
}

var ParamsObj Params
