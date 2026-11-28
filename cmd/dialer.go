package cmd

import (
	"context"
	"errors"
	"fmt"
	"github.com/1lann/promptui"
	"github.com/AlecAivazis/survey/v2"
	"github.com/mzz2017/gg/common"
	"github.com/mzz2017/gg/config"
	"github.com/mzz2017/gg/dialer"
	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
	"golang.org/x/tools/container/intsets"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

var UnableToConnectErr = fmt.Errorf("unable to connect to the proxy node")

type DialerWithLatency struct {
	Dialer  *dialer.Dialer
	Latency int
}

func GetDialer(log *logrus.Logger) (d *dialer.Dialer, err error) {
	if strings.TrimSpace(config.ParamsObj.DialerProxy) != "" || strings.TrimSpace(config.ParamsObj.FrontSubscription.Link) != "" {
		return getChainedDialer(log, config.ParamsObj.AllowInsecure, config.ParamsObj.TestNode, config.ParamsObj.TestURL)
	}
	nodeLink := config.ParamsObj.Node
	opt := &dialer.GlobalOption{
		AllowInsecure: config.ParamsObj.AllowInsecure,
	}
	if len(nodeLink) > 0 {
		d, err = GetDialerFromLink(nodeLink, opt, config.ParamsObj.TestNode, config.ParamsObj.TestURL)
		if err != nil {
			return nil, err
		}
		return d, nil
	}
	if config.ParamsObj.Subscription.Link != "" {
		if d, err = GetDialerFromSubscription(log, opt, config.ParamsObj.TestNode, config.ParamsObj.TestURL); err != nil {
			return nil, err
		}
		return d, nil
	}
	if d, err = GetDialerFromInput(opt, config.ParamsObj.TestNode, config.ParamsObj.TestURL); err != nil {
		return nil, err
	}
	return d, nil
}

func testTimeoutDuration() time.Duration {
	if config.ParamsObj.TestTimeout > 0 {
		return time.Duration(config.ParamsObj.TestTimeout) * time.Second
	}
	return 5 * time.Second
}

func testDialer(ctx context.Context, d *dialer.Dialer, testURL string) (bool, error) {
	mode := strings.ToLower(strings.TrimSpace(config.ParamsObj.TestMode))
	if mode == "ping" {
		_, err := dialer.PingNode(ctx, d, 2*time.Second)
		return err == nil, err
	}
	return d.TestWithTimeout(ctx, testURL, testTimeoutDuration())
}

func GetDialerFromLink(nodeLink string, opt *dialer.GlobalOption, testNode bool, testURL string) (d *dialer.Dialer, err error) {
	u, err := url.Parse(nodeLink)
	if err != nil {
		return nil, err
	}
	d, err = dialer.NewFromLink(u.Scheme, u.String(), opt)
	if err != nil {
		return nil, err
	}
	if testNode {
		if ok, err := testDialer(context.Background(), d, testURL); !ok {
			return nil, fmt.Errorf("%w: %v", UnableToConnectErr, err)
		}
	}
	return d, nil
}

func GetDialerFromInput(opt *dialer.GlobalOption, testNode bool, testURL string) (d *dialer.Dialer, err error) {
	var link string
	// FIXME: Is it really necessary to introduce another one library?
	err = survey.AskOne(&survey.Input{
		Message: "Enter the share-link of your proxy:",
	}, &link, common.SetRequire)
	if err != nil {
		return nil, err
	}
	return GetDialerFromLink(strings.TrimSpace(link), opt, testNode, testURL)
}

func GetDialerFromSubscription(log *logrus.Logger, opt *dialer.GlobalOption, testNode bool, testURL string) (d *dialer.Dialer, err error) {
	if config.ParamsObj.Subscription.Link == "" {
		return nil, fmt.Errorf("subscription link is not set")
	}
	switch config.ParamsObj.Subscription.Select {
	case "manual", "select", "__select__":
		if config.ParamsObj.Subscription.CacheLastNode {
			if config.ParamsObj.Subscription.Select != "__select__" {
				d, _ = GetDialerFromSubscriptionLastNodeCache(log, opt, testNode, testURL)
				if d != nil {
					log.Infof("Use the cached node: %v\n", d.Name())
					return d, nil
				}
			}
			var pulled []*dialer.Dialer
			defer func() {
				if d != nil {
					_ = cacheSubscriptionNodes(log, d, pulled)
				}
			}()
			log.Infoln("Pulling the subscription...")
			dialers, err := pullDialersFromSubscription(log, opt, config.ParamsObj.Subscription)
			if err != nil {
				return nil, err
			}
			dialers = prioritizeDialersByNames(dialers, extractNodeNamesFromLinks(cachedSubscriptionLinks()))
			pulled = dialers
			var result []*DialerWithLatency
			if testNode {
				log.Warnln("Test nodes...")
				result = testLatencies(log, dialers, testURL)
			} else {
				result = make([]*DialerWithLatency, 0, len(dialers))
				for i := range dialers {
					result = append(result, &DialerWithLatency{
						Dialer:  dialers[i],
						Latency: 0,
					})
				}
			}
			if len(result) == 0 {
				break
			}
			sel, err := selectNodeFromInput(result)
			if err != nil {
				return nil, err
			}
			d = sel.Dialer
			return d, nil
		}
		log.Infoln("Pulling the subscription...")
		dialers, err := pullDialersFromSubscription(log, opt, config.ParamsObj.Subscription)
		if err != nil {
			return nil, err
		}
		var result []*DialerWithLatency
		if testNode {
			log.Warnln("Test nodes...")
			result = testLatencies(log, dialers, testURL)
		} else {
			result = make([]*DialerWithLatency, 0, len(dialers))
			for i := range dialers {
				result = append(result, &DialerWithLatency{
					Dialer:  dialers[i],
					Latency: 0,
				})
			}
		}
		if len(result) == 0 {
			break
		}
		sel, err := selectNodeFromInput(result)
		if err != nil {
			return nil, err
		}
		return sel.Dialer, nil
	default:
		log.Warnf("Unexpected select option: %v. Fallback to \"first\".", config.ParamsObj.Subscription.Select)
		fallthrough
	case "first":
		var pulled []*dialer.Dialer
		if config.ParamsObj.Subscription.CacheLastNode {
			d, _ = GetDialerFromSubscriptionLastNodeCache(log, opt, testNode, testURL)
			if d != nil {
				log.Infof("Use the cached node: %v\n", d.Name())
				return d, nil
			}
			defer func() {
				if d != nil {
					_ = cacheSubscriptionNodes(log, d, pulled)
				}
			}()
		}
		log.Infoln("Pulling the subscription...")
		dialers, err := pullDialersFromSubscription(log, opt, config.ParamsObj.Subscription)
		if err != nil {
			return nil, err
		}
		dialers = prioritizeDialersByNames(dialers, extractNodeNamesFromLinks(cachedSubscriptionLinks()))
		pulled = dialers
		if testNode {
			log.Infoln("Finding the first available node...")
			if d = firstAvailableDialer(log, dialers, testURL); d != nil {
				log.Infof("Use the node: %v\n", d.Name())
				return d, nil
			}
		} else {
			if len(dialers) > 0 {
				d = dialers[0]
				log.Infof("Use the node: %v\n", d.Name())
				return d, nil
			}
		}
	}
	return nil, fmt.Errorf("cannot find any available node in your subscription, and you can try again with argument '-vv' to get more information")
}

func deduplicateLinks(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, l := range raw {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if _, ok := seen[l]; ok {
			continue
		}
		seen[l] = struct{}{}
		out = append(out, l)
	}
	return out
}

func cachedSubscriptionLinks() []string {
	sub := config.ParamsObj.Cache.Subscription
	return deduplicateLinks([]string{sub.LastNode, sub.Fallback1, sub.Fallback2})
}

func cachedFrontSubscriptionLinks() []string {
	sub := config.ParamsObj.Cache.FrontSubscription
	return deduplicateLinks([]string{sub.LastNode, sub.Fallback1, sub.Fallback2})
}

func extractNodeNamesFromLinks(links []string) []string {
	names := make([]string, 0, len(links))
	for _, l := range links {
		if u, err := url.Parse(l); err == nil && u.Fragment != "" {
			names = append(names, u.Fragment)
		}
	}
	return names
}

func prioritizeDialersByNames(dialers []*dialer.Dialer, preferredNames []string) []*dialer.Dialer {
	if len(preferredNames) == 0 || len(dialers) <= 1 {
		return dialers
	}
	byName := make(map[string]*dialer.Dialer, len(dialers))
	for _, d := range dialers {
		if _, exists := byName[d.Name()]; !exists {
			byName[d.Name()] = d
		}
	}
	used := make(map[*dialer.Dialer]struct{}, len(preferredNames))
	out := make([]*dialer.Dialer, 0, len(dialers))
	for _, name := range preferredNames {
		if d, ok := byName[name]; ok {
			if _, already := used[d]; !already {
				used[d] = struct{}{}
				out = append(out, d)
			}
		}
	}
	for _, d := range dialers {
		if _, already := used[d]; !already {
			out = append(out, d)
		}
	}
	return out
}

func cacheSubscriptionNodes(log *logrus.Logger, selected *dialer.Dialer, pool []*dialer.Dialer) error {
	return cacheSubscriptionSlots(log, "subscription.link", "cache.subscription", cachedSubscriptionLinks(), selected, pool)
}

func cacheFrontSubscriptionNodes(log *logrus.Logger, selected *dialer.Dialer, pool []*dialer.Dialer) error {
	return cacheSubscriptionSlots(log, "front_subscription.link", "cache.front_subscription", cachedFrontSubscriptionLinks(), selected, pool)
}

func cacheSubscriptionSlots(log *logrus.Logger, linkKey, cachePrefix string, existingLinks []string, selected *dialer.Dialer, pool []*dialer.Dialer) error {
	v, configPath := getConfig(log, false, viper.New, nil)
	m := v.AllSettings()
	if v.GetString(linkKey) == "" {
		log.Infof("did not cache the node because config: %q was empty", linkKey)
		return nil
	}

	preferredNames := extractNodeNamesFromLinks(existingLinks)
	orderedPool := prioritizeDialersByNames(pool, preferredNames)

	slots := make([]string, 0, 3)
	seen := make(map[string]struct{}, 3)
	if selected != nil && selected.Link() != "" {
		slots = append(slots, selected.Link())
		seen[selected.Link()] = struct{}{}
	}
	for _, d := range orderedPool {
		if len(slots) >= 3 {
			break
		}
		link := d.Link()
		if link == "" {
			continue
		}
		if _, ok := seen[link]; ok {
			continue
		}
		seen[link] = struct{}{}
		slots = append(slots, link)
	}
	for len(slots) < 3 {
		slots = append(slots, "")
	}

	if selected != nil {
		log.Infof("cache the node: %v: %v\n", selected.Name(), selected.Link())
	}
	if err := config.SetValueHierarchicalMap(m, completeKey(cachePrefix+".last_node"), slots[0]); err != nil {
		return err
	}
	if err := config.SetValueHierarchicalMap(m, completeKey(cachePrefix+".fallback_1"), slots[1]); err != nil {
		return err
	}
	if err := config.SetValueHierarchicalMap(m, completeKey(cachePrefix+".fallback_2"), slots[2]); err != nil {
		return err
	}
	return WriteConfig(m, configPath)
}

func concurrentPingDialers(log *logrus.Logger, dialers []*dialer.Dialer, timeout time.Duration) []*DialerWithLatency {
	if len(dialers) == 0 {
		return nil
	}
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	type pingItem struct {
		index int
		res   *DialerWithLatency
	}
	items := make([]pingItem, len(dialers))
	concurrency := make(chan struct{}, 32)
	var wg sync.WaitGroup
	for i, d := range dialers {
		wg.Add(1)
		go func(i int, d *dialer.Dialer) {
			defer wg.Done()
			concurrency <- struct{}{}
			defer func() { <-concurrency }()
			rtt, err := dialer.PingNode(context.Background(), d, timeout)
			lat := -1
			if err == nil {
				lat = int(rtt.Milliseconds())
				if lat < 1 {
					lat = 1
				}
			} else if log != nil {
				log.Tracef("ping fail: %v: %v", d.Name(), err)
			}
			items[i] = pingItem{
				index: i,
				res: &DialerWithLatency{
					Dialer:  d,
					Latency: lat,
				},
			}
		}(i, d)
	}
	wg.Wait()

	sort.SliceStable(items, func(i, j int) bool {
		li := items[i].res.Latency
		lj := items[j].res.Latency
		if li < 0 {
			li = intsets.MaxInt
		}
		if lj < 0 {
			lj = intsets.MaxInt
		}
		if li != lj {
			return li < lj
		}
		return items[i].index < items[j].index
	})

	out := make([]*DialerWithLatency, 0, len(items))
	reachable := 0
	for _, it := range items {
		out = append(out, it.res)
		if it.res.Latency >= 0 {
			reachable++
		}
	}
	if log != nil {
		if reachable > 0 {
			log.Infof("Ping tested %d/%d reachable (best: %s %dms)", reachable, len(out), out[0].Dialer.Name(), out[0].Latency)
		} else {
			log.Infof("Ping tested 0/%d reachable", len(out))
		}
	}
	return out
}

func firstAvailableDialer(log *logrus.Logger, dialers []*dialer.Dialer, testURL string) *dialer.Dialer {
	if len(dialers) == 0 {
		return nil
	}
	mode := strings.ToLower(strings.TrimSpace(config.ParamsObj.TestMode))
	if mode == "ping" {
		pinged := concurrentPingDialers(log, dialers, 2*time.Second)
		for _, item := range pinged {
			if item.Latency >= 0 {
				return item.Dialer
			}
		}
		return nil
	}

	candidates := dialers
	if mode != "http" {
		pinged := concurrentPingDialers(log, dialers, 2*time.Second)
		reachable := make([]*dialer.Dialer, 0, len(pinged))
		for _, item := range pinged {
			if item.Latency >= 0 {
				reachable = append(reachable, item.Dialer)
			}
		}
		if len(reachable) > 0 {
			candidates = reachable
		}
	}

	timeout := testTimeoutDuration()
	if mode != "http" {
		// Verify in small RTT-ordered batches so lowest-latency real node wins quickly.
		const batchSize = 4
		for start := 0; start < len(candidates); start += batchSize {
			end := start + batchSize
			if end > len(candidates) {
				end = len(candidates)
			}
			batch := candidates[start:end]
			results := make([]bool, len(batch))
			var wg sync.WaitGroup
			ctx, cancel := context.WithCancel(context.Background())
			for i, d := range batch {
				wg.Add(1)
				go func(i int, d *dialer.Dialer) {
					defer wg.Done()
					if ok, err := d.TestWithTimeout(ctx, testURL, timeout); ok {
						log.Tracef("test pass: %v", d.Name())
						results[i] = true
						cancel()
					} else if !errors.Is(err, context.Canceled) {
						log.Tracef("test fail: %v: %v", d.Name(), err)
					}
				}(i, d)
			}
			wg.Wait()
			cancel()
			for i, ok := range results {
				if ok {
					return batch[i]
				}
			}
		}
		return nil
	}

	concurrency := make(chan struct{}, 8)
	result := make(chan *dialer.Dialer, cap(concurrency))
	var wg sync.WaitGroup
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for _, d := range candidates {
		wg.Add(1)
		go func(d *dialer.Dialer) {
			defer func() { wg.Done() }()
			select {
			case <-ctx.Done():
				return
			case concurrency <- struct{}{}:
				defer func() {
					<-concurrency
				}()
				if ok, err := d.TestWithTimeout(ctx, testURL, timeout); ok {
					log.Tracef("test pass: %v", d.Name())
					cancel()
					result <- d
				} else if !errors.Is(err, context.Canceled) {
					log.Tracef("test fail: %v: %v", d.Name(), err)
				}
			}
		}(d)
	}
	wg.Wait()
	if len(result) > 0 {
		return <-result
	}
	return nil
}

func testLatencies(log *logrus.Logger, dialers []*dialer.Dialer, testURL string) (result []*DialerWithLatency) {
	mode := strings.ToLower(strings.TrimSpace(config.ParamsObj.TestMode))
	if mode == "ping" {
		return concurrentPingDialers(log, dialers, 2*time.Second)
	}

	pingMap := make(map[*dialer.Dialer]int)
	if mode != "http" {
		pinged := concurrentPingDialers(log, dialers, 2*time.Second)
		for _, item := range pinged {
			pingMap[item.Dialer] = item.Latency
		}
	}

	timeout := testTimeoutDuration()
	concurrency := make(chan struct{}, 8)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i := range dialers {
		d := dialers[i]
		if mode != "http" {
			if pingLat, ok := pingMap[d]; ok && pingLat < 0 {
				mu.Lock()
				result = append(result, &DialerWithLatency{Dialer: d, Latency: -1})
				mu.Unlock()
				continue
			}
		}
		wg.Add(1)
		go func(d *dialer.Dialer) {
			concurrency <- struct{}{}
			defer func() {
				wg.Done()
				<-concurrency
			}()
			t := time.Now()
			b, _ := d.TestWithTimeout(context.Background(), testURL, timeout)
			latency := int(time.Since(t).Milliseconds())
			if !b {
				latency = -1
			}
			mu.Lock()
			result = append(result, &DialerWithLatency{
				Dialer:  d,
				Latency: latency,
			})
			if len(result)%10 == 0 && len(result) != len(dialers) {
				log.Infof("Test nodes: %v/%v", len(result), len(dialers))
			}
			mu.Unlock()
		}(d)
	}
	wg.Wait()
	log.Infof("Test nodes: %v/%v", len(result), len(dialers))
	return result
}

func GetDialerFromSubscriptionLastNodeCache(log *logrus.Logger, opt *dialer.GlobalOption, testNode bool, testURL string) (d *dialer.Dialer, hadCandidates bool) {
	links := cachedSubscriptionLinks()
	for i, link := range links {
		candidate, _ := GetDialerFromLink(link, opt, false, "")
		if candidate == nil {
			continue
		}
		if !matchRegion(candidate.Name(), config.ParamsObj.Subscription) {
			continue
		}
		hadCandidates = true
		if testNode {
			if ok, _ := testDialer(context.Background(), candidate, testURL); !ok {
				log.Infof("Cached node #%d (%v) failed, trying next fallback...", i+1, candidate.Name())
				continue
			}
		}
		return candidate, true
	}
	if hadCandidates {
		log.Warnln("All cached nodes (primary + fallbacks) failed, re-pulling subscription...")
	}
	return nil, hadCandidates
}

func frontSubConfig() config.Subscription {
	fs := config.ParamsObj.FrontSubscription
	ua := strings.TrimSpace(fs.UserAgent)
	if ua == "" {
		ua = strings.TrimSpace(config.ParamsObj.Subscription.UserAgent)
	}
	if ua == "" {
		ua = "clash.meta"
	}
	return config.Subscription{
		Link:                fs.Link,
		Select:              fs.Select,
		CacheLastNode:       fs.CacheLastNode,
		UserAgent:           ua,
		RegionFilterEnabled: fs.RegionFilterEnabled,
		Region:              fs.Region,
	}
}

func buildChainedDialer(front *dialer.Dialer, exitLink string, allowInsecure bool) (*dialer.Dialer, error) {
	if front == nil {
		return nil, fmt.Errorf("missing front dialer")
	}
	exit, err := GetDialerFromLink(exitLink, &dialer.GlobalOption{
		AllowInsecure: allowInsecure,
		NextDialer:    front,
	}, false, "")
	if err != nil {
		return nil, err
	}
	return dialer.NewDialer(
		exit,
		exit.SupportUDP(),
		fmt.Sprintf("%s -> %s", front.Name(), exit.Name()),
		fmt.Sprintf("%s->%s", front.Protocol(), exit.Protocol()),
		exit.Link(),
	), nil
}

func tryChainedPairs(
	log *logrus.Logger,
	frontDialers []*dialer.Dialer,
	exitLinks []string,
	allowInsecure bool,
	testNode bool,
	testURL string,
) (chained *dialer.Dialer, usedFront *dialer.Dialer, usedExitLink string) {
	timeout := testTimeoutDuration()
	for _, exitLink := range exitLinks {
		for _, front := range frontDialers {
			if front == nil || strings.TrimSpace(front.Link()) == strings.TrimSpace(exitLink) {
				continue
			}
			c, err := buildChainedDialer(front, exitLink, allowInsecure)
			if err != nil {
				if log != nil {
					log.Tracef("skip chained exit %s: %v", exitLink, err)
				}
				break
			}
			if testNode {
				if ok, err := c.TestWithTimeout(context.Background(), testURL, timeout); !ok {
					if log != nil {
						log.Infof("Chained node (%s) failed (%v), trying next...", c.Name(), err)
					}
					continue
				}
			}
			return c, front, exitLink
		}
	}
	return nil, nil, ""
}

func resolveFrontDialersFromCache(log *logrus.Logger, opt *dialer.GlobalOption, sub config.Subscription) []*dialer.Dialer {
	if !sub.CacheLastNode {
		return nil
	}
	links := cachedFrontSubscriptionLinks()
	if len(links) == 0 {
		return nil
	}
	candidates := make([]*dialer.Dialer, 0, len(links))
	for _, link := range links {
		d, err := GetDialerFromLink(link, opt, false, "")
		if err != nil || d == nil {
			continue
		}
		if !matchRegion(d.Name(), sub) {
			continue
		}
		candidates = append(candidates, d)
	}
	if len(candidates) == 0 {
		return nil
	}
	pinged := concurrentPingDialers(log, candidates, 2*time.Second)
	out := make([]*dialer.Dialer, 0, len(pinged))
	for _, item := range pinged {
		if item.Latency >= 0 {
			out = append(out, item.Dialer)
		}
	}
	return out
}

func pullFrontDialersSorted(log *logrus.Logger, opt *dialer.GlobalOption, sub config.Subscription) ([]*dialer.Dialer, error) {
	log.Infoln("Pulling level-1 front subscription...")
	dialers, err := pullDialersFromSubscription(log, opt, sub)
	if err != nil {
		return nil, err
	}
	if len(dialers) == 0 {
		return nil, fmt.Errorf("no nodes found in level-1 front subscription")
	}
	pinged := concurrentPingDialers(log, dialers, 2*time.Second)
	out := make([]*dialer.Dialer, 0, len(pinged))
	for _, item := range pinged {
		if item.Latency >= 0 {
			out = append(out, item.Dialer)
		}
	}
	if len(out) == 0 {
		out = dialers
	}
	return out, nil
}

func collectExitLinksFromSub(log *logrus.Logger, opt *dialer.GlobalOption, sub config.Subscription, preferredNames []string) ([]string, []*dialer.Dialer, error) {
	log.Infoln("Pulling level-2 subscription...")
	pulled, err := pullDialersFromSubscription(log, opt, sub)
	if err != nil {
		return nil, nil, err
	}
	pulled = prioritizeDialersByNames(pulled, preferredNames)
	links := make([]string, 0, len(pulled))
	supported := make([]*dialer.Dialer, 0, len(pulled))
	for _, d := range pulled {
		if !dialer.SupportsChainedExit(d.Protocol()) {
			log.Tracef("skip level-2 node %q (%s): unsupported as chained exit", d.Name(), d.Protocol())
			continue
		}
		links = append(links, d.Link())
		supported = append(supported, d)
	}
	return links, supported, nil
}

func getChainedDialer(log *logrus.Logger, allowInsecure bool, testNode bool, testURL string) (*dialer.Dialer, error) {
	baseOpt := &dialer.GlobalOption{AllowInsecure: allowInsecure}

	var (
		frontDialers    []*dialer.Dialer
		frontFromPull   bool
		frontSub        = frontSubConfig()
		hasExplicitNode = strings.TrimSpace(config.ParamsObj.DialerProxy) != ""
	)
	if hasExplicitNode {
		d, err := GetDialerFromLink(strings.TrimSpace(config.ParamsObj.DialerProxy), baseOpt, false, "")
		if err != nil {
			return nil, fmt.Errorf("invalid dialer_proxy: %w", err)
		}
		frontDialers = []*dialer.Dialer{d}
	} else {
		frontDialers = resolveFrontDialersFromCache(log, baseOpt, frontSub)
		if len(frontDialers) == 0 {
			var err error
			frontDialers, err = pullFrontDialersSorted(log, baseOpt, frontSub)
			if err != nil {
				return nil, err
			}
			frontFromPull = true
		}
	}

	var exitLinks []string
	var pulledExits []*dialer.Dialer
	hasExplicitExit := strings.TrimSpace(config.ParamsObj.Node) != ""
	if hasExplicitExit {
		exitLinks = []string{strings.TrimSpace(config.ParamsObj.Node)}
	} else {
		for _, link := range cachedSubscriptionLinks() {
			cand, _ := GetDialerFromLink(link, baseOpt, false, "")
			if cand == nil || !matchRegion(cand.Name(), config.ParamsObj.Subscription) {
				continue
			}
			if !dialer.SupportsChainedExit(cand.Protocol()) {
				log.Tracef("skip cached level-2 node %q (%s): unsupported as chained exit", cand.Name(), cand.Protocol())
				continue
			}
			exitLinks = append(exitLinks, link)
		}
	}

	chained, usedFront, usedExitLink := tryChainedPairs(log, frontDialers, exitLinks, allowInsecure, testNode, testURL)

	if chained == nil && !hasExplicitExit && config.ParamsObj.Subscription.Link != "" {
		log.Warnln("Cached level-2 chained nodes failed or empty, re-pulling level-2 subscription...")
		var err error
		exitLinks, pulledExits, err = collectExitLinksFromSub(log, baseOpt, config.ParamsObj.Subscription, extractNodeNamesFromLinks(cachedSubscriptionLinks()))
		if err != nil {
			return nil, err
		}
		chained, usedFront, usedExitLink = tryChainedPairs(log, frontDialers, exitLinks, allowInsecure, testNode, testURL)
	}

	if chained == nil && !hasExplicitNode && !frontFromPull && frontSub.Link != "" {
		log.Warnln("Cached level-1 front nodes failed in chain, re-pulling level-1 subscription...")
		var err error
		frontDialers, err = pullFrontDialersSorted(log, baseOpt, frontSub)
		if err != nil {
			return nil, err
		}
		frontFromPull = true
		chained, usedFront, usedExitLink = tryChainedPairs(log, frontDialers, exitLinks, allowInsecure, testNode, testURL)
	}

	if chained == nil {
		return nil, fmt.Errorf("cannot find any available chained node (front -> exit)")
	}

	log.Infof("Use chained node: %s\n", chained.Name())
	if !hasExplicitNode && frontFromPull && frontSub.CacheLastNode && usedFront != nil {
		_ = cacheFrontSubscriptionNodes(log, usedFront, frontDialers)
	}
	if !hasExplicitExit && len(pulledExits) > 0 && config.ParamsObj.Subscription.CacheLastNode && usedExitLink != "" {
		for _, d := range pulledExits {
			if d.Link() == usedExitLink {
				_ = cacheSubscriptionNodes(log, d, pulledExits)
				break
			}
		}
	}
	return chained, nil
}

func selectNodeFromInput(nodes []*DialerWithLatency) (*DialerWithLatency, error) {
	sort.Slice(nodes, func(i, j int) bool {
		vi := nodes[i].Latency
		vj := nodes[j].Latency
		if vi == -1 {
			vi = intsets.MaxInt
		}
		if vj == -1 {
			vj = intsets.MaxInt
		}
		return vi < vj
	})
	templates := &promptui.SelectTemplates{
		Label:    "{{ . }}",
		Active:   "🛪 {{ .Dialer.Name | cyan }} ({{ .Latency | red }} ms)",
		Inactive: "  {{ .Dialer.Name | cyan }} ({{ .Latency | red }} ms)",
		Selected: "🛪 {{ .Dialer.Name | red | cyan }}",
		Details: `
--------- Detail ----------
{{ "Name:" | faint }}	{{ .Dialer.Name }}
{{ "Protocol:" | faint }}	{{ .Dialer.Protocol }}
{{ "Support UDP:" | faint }}	{{ .Dialer.SupportUDP }}
{{ "Latency:" | faint }}	{{ .Latency }} ms`,
	}
	searcher := func(input string, index int) bool {
		node := nodes[index]
		name := strings.Replace(strings.ToLower(node.Dialer.Name()), " ", "", -1)
		input = strings.Replace(strings.ToLower(input), " ", "", -1)

		return strings.Contains(name, input)
	}
	prompt := promptui.Select{
		Label:     "Select Node",
		Items:     nodes,
		Templates: templates,
		Size:      8,
		Searcher:  searcher,
	}
	i, _, err := prompt.Run()
	if err != nil {
		return nil, err
	}
	return nodes[i], nil
}
