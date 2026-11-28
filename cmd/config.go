package cmd

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/1lann/promptui"
	"github.com/AlecAivazis/survey/v2"
	"github.com/mzz2017/gg/common"
	"github.com/mzz2017/gg/config"
	"github.com/mzz2017/gg/dialer"
	"github.com/pelletier/go-toml"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"
)

var (
	configCmd = &cobra.Command{
		Use:   "config",
		Short: "Get and set persistent global options",
		Run: func(cmd *cobra.Command, args []string) {
			v, configPath := getConfig(logrus.New(), true, viper.New, nil)
			write, _ := cmd.PersistentFlags().GetString("write")
			unset, _ := cmd.PersistentFlags().GetString("unset")
			wizard, _ := cmd.PersistentFlags().GetBool("wizard")
			if len(write) != 0 && len(unset) != 0 {
				logrus.Fatalln(`Conflicting flags --unset and --write detected; you can only specify one of them.`)
			}

			if wizard && len(write) == 0 && len(unset) == 0 {
				if !term.IsTerminal(int(os.Stdin.Fd())) {
					logrus.Fatalln("--wizard requires an interactive terminal")
				}
				runInteractiveWizardMenu(v, configPath)
				return
			}

			// read
			if len(write) == 0 && len(unset) == 0 {
				kv := common.ObjectToKV(config.ParamsObj, "mapstructure")
				if len(args) != 0 {
					keySetToFind := common.StringsMapToSet(args, completeKey)
					for _, arg := range args {
						if strings.Contains(arg, "=") {
							logrus.Warnf("Did you forget to add '-w'?")
							break
						}
					}
					// show config variable
					for i := range kv {
						fields := strings.SplitN(kv[i], "=", 2)
						if _, ok := keySetToFind[fields[0]]; ok {
							fmt.Println(fields[1])
						}
					}
					return
				}
				// show all config variables
				sort.Strings(kv)
				fmt.Println(strings.Join(kv, "\n"))
				return
			}

			// set value
			m := v.AllSettings()
			var (
				key string
				val string
			)
			if len(write) != 0 {
				fields := strings.SplitN(write, "=", 2)
				if len(fields) == 1 {
					logrus.Fatalln(`Unexpected format.
For example:
gg config -w no_udp=true`)
				}
				key = completeKey(fields[0])
				val = fields[1]
			} else if len(unset) != 0 {
				key = completeKey(unset)
				// Use empty viper and empty params to get the default value of target key.
				var (
					emptyViper  = viper.New()
					emptyParams config.Params
				)
				config.NewBinder(emptyViper).Bind(config.Params{})
				if err := emptyViper.Unmarshal(&emptyParams); err != nil {
					log.Fatalf("Fatal error loading empty config: %s", err)
				}
				defaultValue, err := config.GetValueHierarchicalStruct(emptyParams, key)
				if err != nil {
					logrus.Fatalln(err)
				}
				val = fmt.Sprint(defaultValue.Interface())
				fmt.Printf("%v=%v", key, val)
			} else {
				panic("unexpected flag")
			}
			if err := config.SetValueHierarchicalStruct(&config.Params{}, key, val); err != nil {
				logrus.Fatalln(err)
			}
			if err := config.SetValueHierarchicalMap(m, key, val); err != nil {
				logrus.Fatalln(err)
			}
			if err := WriteConfig(m, configPath); err != nil {
				logrus.Fatalln(err)
			}
			//logrus.Info("Make sure you are using config on a trusted computer")
			fmt.Println(write)
			if strings.TrimSpace(val) != "" && term.IsTerminal(int(os.Stdin.Fd())) {
				switch key {
				case "subscription.link":
					runSubscriptionSetupWizard(v, m, configPath, val)
				case "front_subscription.link":
					runFrontSubscriptionSetupWizard(v, m, configPath, val)
				}
			}
		},
	}
)

func init() {
	configCmd.PersistentFlags().StringP("write", "w", "", "write config variable")
	configCmd.PersistentFlags().StringP("unset", "u", "", "unset config variable")
	configCmd.PersistentFlags().BoolP("wizard", "W", false, "run interactive subscription setup wizard")
}

func runInteractiveWizardMenu(v *viper.Viper, configPath string) {
	m := v.AllSettings()
	items := []string{
		"配置第一级前置订阅 (front_subscription - 快选中转，留空跳过)",
		"配置第二级落地订阅 (subscription - 3 优先级主备)",
	}
	prompt := promptui.Select{
		Label: "选择要配置的订阅层级",
		Items: items,
	}
	idx, _, err := prompt.Run()
	if err != nil {
		return
	}
	if idx == 0 {
		var link string
		if err := survey.AskOne(&survey.Input{
			Message: "第一级前置订阅链接 (留空则清除并跳过第一级):",
			Default: v.GetString("front_subscription.link"),
		}, &link); err != nil {
			return
		}
		link = strings.TrimSpace(link)
		_ = config.SetValueHierarchicalMap(m, "front_subscription.link", link)
		if link == "" {
			_ = config.SetValueHierarchicalMap(m, "cache.front_subscription.last_node", "")
			_ = config.SetValueHierarchicalMap(m, "cache.front_subscription.fallback_1", "")
			_ = config.SetValueHierarchicalMap(m, "cache.front_subscription.fallback_2", "")
			if err := WriteConfig(m, configPath); err != nil {
				logrus.Warnf("保存配置失败: %v", err)
				return
			}
			fmt.Println("已清除第一级订阅，运行时将跳过第一级。")
			return
		}
		runFrontSubscriptionSetupWizard(v, m, configPath, link)
		return
	}
	var link string
	if err := survey.AskOne(&survey.Input{
		Message: "第二级落地订阅链接:",
		Default: v.GetString("subscription.link"),
	}, &link); err != nil {
		return
	}
	link = strings.TrimSpace(link)
	if link == "" {
		logrus.Warnln("第二级订阅链接不能为空。")
		return
	}
	_ = config.SetValueHierarchicalMap(m, "subscription.link", link)
	runSubscriptionSetupWizard(v, m, configPath, link)
}

func runFrontSubscriptionSetupWizard(v *viper.Viper, m map[string]interface{}, configPath, link string) {
	defaultUA := v.GetString("front_subscription.user_agent")
	if defaultUA == "" {
		defaultUA = "clash.meta"
	}
	var ua string
	if err := survey.AskOne(&survey.Input{
		Message: "第一级请求订阅的 User-Agent (直接回车使用默认值):",
		Default: defaultUA,
	}, &ua); err != nil {
		return
	}

	var region string
	if err := survey.AskOne(&survey.Input{
		Message: "第一级地区过滤关键词 (留空则不过滤，支持如: 香港,新加坡,日本):",
		Default: v.GetString("front_subscription.region"),
	}, &region); err != nil {
		return
	}

	ua = strings.TrimSpace(ua)
	if ua == "" {
		ua = "clash.meta"
	}
	region = strings.TrimSpace(region)
	regionEnabled := region != ""
	_ = config.SetValueHierarchicalMap(m, "front_subscription.link", link)
	_ = config.SetValueHierarchicalMap(m, "front_subscription.user_agent", ua)
	_ = config.SetValueHierarchicalMap(m, "front_subscription.region_filter_enabled", common.BoolToString(regionEnabled))
	_ = config.SetValueHierarchicalMap(m, "front_subscription.region", region)
	_ = config.SetValueHierarchicalMap(m, "front_subscription.select", "fastest")
	if err := WriteConfig(m, configPath); err != nil {
		logrus.Warnf("保存配置失败: %v", err)
		return
	}

	fmt.Println("正在拉取第一级前置订阅并并发 Ping 测速...")
	wizardLog := NewLogger(1)
	sub := config.Subscription{
		Link:                link,
		UserAgent:           ua,
		RegionFilterEnabled: regionEnabled,
		Region:              region,
	}
	opt := &dialer.GlobalOption{AllowInsecure: v.GetBool("allow_insecure")}
	dialers, err := pullDialersFromSubscription(wizardLog, opt, sub)
	if err != nil {
		logrus.Warnf("拉取第一级订阅失败: %v", err)
		return
	}
	if len(dialers) == 0 {
		logrus.Warnln("第一级未匹配到可用节点，请检查地区过滤规则或订阅内容。")
		return
	}

	pingResults := concurrentPingDialers(wizardLog, dialers, 2*time.Second)
	var sorted []*dialer.Dialer
	for _, r := range pingResults {
		sorted = append(sorted, r.Dialer)
	}

	var useAuto bool
	if err := survey.AskOne(&survey.Confirm{
		Message: "是否自动缓存 Ping 最快的前 3 个节点作为第一级优先队列？(选 N 可手动挑选)",
		Default: true,
	}, &useAuto); err != nil {
		return
	}

	var chosen []*dialer.Dialer
	if useAuto {
		for _, r := range pingResults {
			if r.Latency >= 0 && len(chosen) < 3 {
				chosen = append(chosen, r.Dialer)
			}
		}
		if len(chosen) == 0 {
			for i := 0; i < len(sorted) && i < 3; i++ {
				chosen = append(chosen, sorted[i])
			}
		}
	} else {
		chosen = selectPriorityNodesWizardWithLatency(pingResults)
	}

	slots := []string{"", "", ""}
	for i := 0; i < len(chosen) && i < 3; i++ {
		slots[i] = chosen[i].Link()
	}
	_ = config.SetValueHierarchicalMap(m, "cache.front_subscription.last_node", slots[0])
	_ = config.SetValueHierarchicalMap(m, "cache.front_subscription.fallback_1", slots[1])
	_ = config.SetValueHierarchicalMap(m, "cache.front_subscription.fallback_2", slots[2])
	if err := WriteConfig(m, configPath); err != nil {
		logrus.Warnf("保存第一级缓存节点失败: %v", err)
		return
	}
	fmt.Println("第一级前置订阅向导配置完成！")
}

func runSubscriptionSetupWizard(v *viper.Viper, m map[string]interface{}, configPath, link string) {
	defaultUA := v.GetString("subscription.user_agent")
	if defaultUA == "" {
		defaultUA = "clash.meta"
	}
	var ua string
	if err := survey.AskOne(&survey.Input{
		Message: "请求订阅的 User-Agent (直接回车使用默认值):",
		Default: defaultUA,
	}, &ua); err != nil {
		return
	}

	var region string
	if err := survey.AskOne(&survey.Input{
		Message: "地区过滤关键词 (留空则不过滤，支持如: 美国 或 香港,新加坡):",
		Default: v.GetString("subscription.region"),
	}, &region); err != nil {
		return
	}

	region = strings.TrimSpace(region)
	regionEnabled := region != ""
	_ = config.SetValueHierarchicalMap(m, "subscription.user_agent", strings.TrimSpace(ua))
	_ = config.SetValueHierarchicalMap(m, "subscription.region_filter_enabled", common.BoolToString(regionEnabled))
	_ = config.SetValueHierarchicalMap(m, "subscription.region", region)
	if err := WriteConfig(m, configPath); err != nil {
		logrus.Warnf("保存配置失败: %v", err)
		return
	}

	fmt.Println("正在拉取并并发 Ping 测速订阅节点...")
	wizardLog := NewLogger(1)
	sub := config.Subscription{
		Link:                link,
		UserAgent:           strings.TrimSpace(ua),
		RegionFilterEnabled: regionEnabled,
		Region:              region,
	}
	opt := &dialer.GlobalOption{AllowInsecure: v.GetBool("allow_insecure")}
	dialers, err := pullDialersFromSubscription(wizardLog, opt, sub)
	if err != nil {
		logrus.Warnf("拉取订阅失败: %v", err)
		return
	}
	if len(dialers) == 0 {
		logrus.Warnln("未匹配到可用节点，请检查地区过滤规则或订阅内容。")
		return
	}

	pingResults := concurrentPingDialers(wizardLog, dialers, 2*time.Second)
	selected := selectPriorityNodesWizardWithLatency(pingResults)
	slots := []string{"", "", ""}
	for i := 0; i < len(selected) && i < 3; i++ {
		slots[i] = selected[i].Link()
	}
	_ = config.SetValueHierarchicalMap(m, "cache.subscription.last_node", slots[0])
	_ = config.SetValueHierarchicalMap(m, "cache.subscription.fallback_1", slots[1])
	_ = config.SetValueHierarchicalMap(m, "cache.subscription.fallback_2", slots[2])
	if err := WriteConfig(m, configPath); err != nil {
		logrus.Warnf("保存优先节点失败: %v", err)
		return
	}
	fmt.Println("订阅向导配置完成！")
}

func selectPriorityNodesWizard(dialers []*dialer.Dialer) []*dialer.Dialer {
	wrapped := make([]*DialerWithLatency, 0, len(dialers))
	for _, d := range dialers {
		wrapped = append(wrapped, &DialerWithLatency{Dialer: d, Latency: -1})
	}
	return selectPriorityNodesWizardWithLatency(wrapped)
}

func selectPriorityNodesWizardWithLatency(nodes []*DialerWithLatency) []*dialer.Dialer {
	labels := []string{
		"选择第 1 优先节点 (主节点)",
		"选择第 2 优先节点 (Fallback 1)",
		"选择第 3 优先节点 (Fallback 2)",
	}
	remaining := append([]*DialerWithLatency(nil), nodes...)
	chosen := make([]*dialer.Dialer, 0, 3)

	for step, label := range labels {
		if len(remaining) == 0 {
			break
		}
		items := make([]string, 0, len(remaining)+1)
		if step > 0 {
			items = append(items, "[跳过 / 完成]")
		}
		for _, item := range remaining {
			d := item.Dialer
			if item.Latency >= 0 {
				items = append(items, fmt.Sprintf("%s (%s) [%d ms]", d.Name(), d.Protocol(), item.Latency))
			} else {
				items = append(items, fmt.Sprintf("%s (%s)", d.Name(), d.Protocol()))
			}
		}

		prompt := promptui.Select{
			Label: label,
			Items: items,
			Size:  10,
			Searcher: func(input string, index int) bool {
				item := strings.ToLower(strings.ReplaceAll(items[index], " ", ""))
				q := strings.ToLower(strings.ReplaceAll(input, " ", ""))
				return strings.Contains(item, q)
			},
		}
		idx, _, err := prompt.Run()
		if err != nil {
			break
		}
		if step > 0 && idx == 0 {
			break
		}
		pickIdx := idx
		if step > 0 {
			pickIdx--
		}
		chosen = append(chosen, remaining[pickIdx].Dialer)
		remaining = append(remaining[:pickIdx], remaining[pickIdx+1:]...)
	}
	return chosen
}

func WriteConfig(settings map[string]interface{}, configPath string) error {
	_ = os.MkdirAll(filepath.Dir(configPath), 0755)
	buf := new(bytes.Buffer)
	if err := toml.NewEncoder(buf).SetTagName("mapstructure").Encode(settings); err != nil {
		return err
	}
	if err := os.WriteFile(configPath, buf.Bytes(), 0600); err != nil {
		return err
	}
	return nil
}

func completeKey(key string) string {
	switch key {
	case "subscription":
		return "subscription.link"
	case "front_subscription":
		return "front_subscription.link"
	}
	return key
}

func ConfigHome() string {
	if xdgConfigHome := os.Getenv("XDG_CONFIG_HOME"); xdgConfigHome != "" {
		return xdgConfigHome
	}

	if home, e := os.UserHomeDir(); e == nil {
		return filepath.Join(home, ".config")
	}

	return ""
}

func getConfig(log *logrus.Logger, bindToConfig bool, newViper func() *viper.Viper, flagCmd *cobra.Command) (v *viper.Viper, path string) {
	v = newViper()
	configHome := ConfigHome()
	var errReading error
	if configHome != "" {
		// {XDG_CONFIG_HOME:-$HOME/.config}/gg/config.toml
		v.AddConfigPath(filepath.Join(configHome, "gg"))
		v.SetConfigName("config")
		v.SetConfigType("toml")
		errReading = v.ReadInConfig()
		if errReading != nil {
			// $HOME/.ggconfig.toml
			if home, e := os.UserHomeDir(); e == nil {
				v = newViper()
				v.AddConfigPath(home)
				v.SetConfigName(".ggconfig")
				v.SetConfigType("toml")
				errReading = v.ReadInConfig()
			}
		}
	}
	if errReading != nil {
		// /etc/ggconfig.toml
		v = viper.New()
		v.AddConfigPath("/etc/")
		v.SetConfigName("ggconfig")
		v.SetConfigType("toml")
		errReading = v.ReadInConfig()
	}
	if errReading == nil {
		log.Tracef("Using config file: %v", v.ConfigFileUsed())
	} else if errReading != nil {
		switch errReading.(type) {
		default:
			log.Fatalf("Fatal error loading config file: %s: %s", v.ConfigFileUsed(), errReading)
		case viper.ConfigFileNotFoundError:
			log.Tracef("No config file found. Using default values.")
		}
	}

	if flagCmd != nil {
		v.BindPFlag("no_udp", flagCmd.PersistentFlags().Lookup("noudp"))
		v.BindPFlag("proxy_private", flagCmd.PersistentFlags().Lookup("proxyprivate"))
		v.BindPFlag("test_node_before_use", flagCmd.PersistentFlags().Lookup("testnode"))
		if node, _ := flagCmd.PersistentFlags().GetString("node"); node != "" {
			//log.Warn("Please use --node only on trusted computers, because it may leave a record in command history.")
			v.BindPFlag("node", flagCmd.PersistentFlags().Lookup("node"))
		}
		if subscription, _ := flagCmd.PersistentFlags().GetString("subscription"); subscription != "" && subscription != v.Get("subscription.link") {
			v.Set("subscription.cache_last_node", "false")
			log.Infoln("subscription.cache_last_node will be disabled because the given subscription link is different from the configured one.")
		}
		v.BindPFlag("subscription.link", flagCmd.PersistentFlags().Lookup("subscription"))
		if frontSub, _ := flagCmd.PersistentFlags().GetString("front-subscription"); frontSub != "" {
			if frontSub != v.Get("front_subscription.link") {
				v.Set("front_subscription.cache_last_node", "false")
				log.Infoln("front_subscription.cache_last_node will be disabled because the given front-subscription link is different from the configured one.")
			}
			v.BindPFlag("front_subscription.link", flagCmd.PersistentFlags().Lookup("front-subscription"))
		}
		if dialerProxy, _ := flagCmd.PersistentFlags().GetString("dialer-proxy"); dialerProxy != "" {
			v.BindPFlag("dialer_proxy", flagCmd.PersistentFlags().Lookup("dialer-proxy"))
		}
		if ok, _ := flagCmd.PersistentFlags().GetBool("select"); ok {
			v.Set("subscription.select", "__select__")
		}
	}
	if bindToConfig {
		if err := config.NewBinder(v).Bind(config.ParamsObj); err != nil {
			log.Fatalf("Fatal error loading config: %s", err)
		}
		if err := v.Unmarshal(&config.ParamsObj); err != nil {
			log.Fatalf("Fatal error loading config: %s", err)
		}
	}

	log.Tracef("Config:\n%v\n", strings.Join(common.MapToKV(v.AllSettings()), "\n"))

	if v.ConfigFileUsed() == "" {
		// no config file found
		if configHome == "" {
			return v, filepath.Join("/etc/ggconfig.toml")
		}
		return v, filepath.Join(configHome, "gg", "config.toml")
	}
	return v, v.ConfigFileUsed()
}
