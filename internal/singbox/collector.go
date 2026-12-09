package singbox

import (
	"context"
	"slices"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	v2 "github.com/sagernet/sing-box/experimental/v2rayapi"

	"proxy-ui/internal/db"
)

// Delta 一段时间内的已测得增量；节点经 agent 回传，主控并入 Recorder。
type Delta struct {
	Users   map[string]CounterSet `json:"users,omitempty"`   // 用户名 -> 增量
	Buckets []BucketDelta         `json:"buckets,omitempty"` // 5 分钟分时桶（scope/series/start）
	Events  []EventDelta          `json:"events,omitempty"`  // 入站连接事件桶
}

// BucketDelta 一个分时流量桶的增量。
type BucketDelta struct {
	Scope  string `json:"scope"`          // total / inbound
	Series string `json:"series"`         // 入站名，total 为空
	Start  int64  `json:"start"`          // 桶起点（Unix 秒）
	Up     int64  `json:"up,omitempty"`   // 上行字节
	Down   int64  `json:"down,omitempty"` // 下行字节
}

// EventDelta 一个入站连接事件桶的增量。
type EventDelta struct {
	Inbound     string     `json:"inbound"`               // 入站名
	Start       int64      `json:"start"`                 // 桶起点（Unix 秒）
	Connections int64      `json:"connections,omitempty"` // 连接尝试数
	Errors      int64      `json:"errors,omitempty"`      // 错误数
	LastErrorAt *time.Time `json:"lastErrorAt,omitempty"` // 最近错误时间
}

// Merge 把 o 并入 d：用户、分时桶与事件桶按各自键累加。
func (d *Delta) Merge(o Delta) {
	if d.Users == nil && len(o.Users) > 0 {
		d.Users = make(map[string]CounterSet, len(o.Users))
	}
	for tag, delta := range o.Users {
		cur := d.Users[tag]
		cur.Up += delta.Up
		cur.Down += delta.Down
		d.Users[tag] = cur
	}
	if len(o.Buckets) > 0 {
		index := make(map[trafficBucketKey]int, len(d.Buckets)+len(o.Buckets))
		for i, b := range d.Buckets {
			index[trafficBucketKey{Scope: b.Scope, Series: b.Series, Start: b.Start}] = i
		}
		for _, b := range o.Buckets {
			key := trafficBucketKey{Scope: b.Scope, Series: b.Series, Start: b.Start}
			if i, ok := index[key]; ok {
				d.Buckets[i].Up += b.Up
				d.Buckets[i].Down += b.Down
				continue
			}
			index[key] = len(d.Buckets)
			d.Buckets = append(d.Buckets, b)
		}
	}
	if len(o.Events) > 0 {
		index := make(map[inboundEventKey]int, len(d.Events)+len(o.Events))
		for i, e := range d.Events {
			index[inboundEventKey{Inbound: e.Inbound, Start: e.Start}] = i
		}
		for _, e := range o.Events {
			key := inboundEventKey{Inbound: e.Inbound, Start: e.Start}
			if i, ok := index[key]; ok {
				d.Events[i].Connections += e.Connections
				d.Events[i].Errors += e.Errors
				if e.LastErrorAt != nil && (d.Events[i].LastErrorAt == nil || e.LastErrorAt.After(*d.Events[i].LastErrorAt)) {
					d.Events[i].LastErrorAt = e.LastErrorAt
				}
				continue
			}
			index[key] = len(d.Events)
			d.Events = append(d.Events, e)
		}
	}
}

// Empty 是否没有任何增量。
func (d Delta) Empty() bool {
	return len(d.Users) == 0 && len(d.Buckets) == 0 && len(d.Events) == 0
}

// Clone 深拷贝增量，供跨 goroutine 返回快照（节点 stats 响应在解锁后编码）。
func (d Delta) Clone() Delta {
	out := Delta{}
	if len(d.Users) > 0 {
		out.Users = make(map[string]CounterSet, len(d.Users))
		for tag, value := range d.Users {
			out.Users[tag] = value
		}
	}
	if len(d.Buckets) > 0 {
		out.Buckets = append([]BucketDelta(nil), d.Buckets...)
	}
	if len(d.Events) > 0 {
		out.Events = append([]EventDelta(nil), d.Events...)
	}
	return out
}

// Collector 每秒读一个 Manager 的 v2ray 计数器与日志事件，差分累加成 Delta。
// 节点模式下由 agent 直接使用；主控把多个来源（本机 Collector + 各节点）汇进 Recorder。
type Collector struct {
	mgr *Manager

	mu            sync.Mutex
	conn          *grpc.ClientConn                      // v2ray 统计 gRPC 连接
	gen           uint64                                // 连接对应的内核实例代号
	last          map[string]CounterSet                 // 按用户计数器 tag -> 上次读数（差分基线）
	lastInbound   map[string]CounterSet                 // 按入站计数器 tag -> 上次读数（差分基线）
	pending       map[string]CounterSet                 // 已测得未取走的用户增量
	pendingBucket map[trafficBucketKey]CounterSet       // 分时流量分桶增量
	pendingEvents map[inboundEventKey]inboundEventDelta // 入站连接事件增量
	lastRtc       TrafficSample                         // 最近一次全局速率样本
	lastAt        time.Time                             // 速率样本时间
}

// NewCollector 构造采集器；内部注册内核日志观察回调。
func NewCollector(mgr *Manager) *Collector {
	c := &Collector{
		mgr:           mgr,
		last:          map[string]CounterSet{},
		lastInbound:   map[string]CounterSet{},
		pending:       map[string]CounterSet{},
		pendingBucket: map[trafficBucketKey]CounterSet{},
		pendingEvents: map[inboundEventKey]inboundEventDelta{},
	}
	mgr.SetLogObserver(c.observeLog)
	return c
}

// Run 常驻采集直至 ctx 取消。
func (c *Collector) Run(ctx context.Context) {
	tick := time.NewTicker(statsInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			c.reset()
			return
		case <-tick.C:
			c.collect(ctx)
		}
	}
}

// Add 把外部增量并入待取走窗口（节点测试或其它采集来源注入用）。
func (c *Collector) Add(d Delta) {
	if d.Empty() {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for tag, value := range d.Users {
		cur := c.pending[tag]
		cur.Up += value.Up
		cur.Down += value.Down
		c.pending[tag] = cur
	}
	for _, b := range d.Buckets {
		key := trafficBucketKey{Scope: b.Scope, Series: b.Series, Start: b.Start}
		cur := c.pendingBucket[key]
		cur.Up += b.Up
		cur.Down += b.Down
		c.pendingBucket[key] = cur
	}
	for _, e := range d.Events {
		key := inboundEventKey{Inbound: e.Inbound, Start: e.Start}
		cur := c.pendingEvents[key]
		cur.Connections += e.Connections
		cur.Errors += e.Errors
		if e.LastErrorAt != nil && e.LastErrorAt.After(cur.LastErrorAt) {
			cur.LastErrorAt = *e.LastErrorAt
		}
		c.pendingEvents[key] = cur
	}
}

// Drain 取走并清空待取走的增量。
func (c *Collector) Drain() Delta {
	c.mu.Lock()
	defer c.mu.Unlock()
	d := Delta{}
	if len(c.pending) > 0 {
		d.Users = c.pending
		c.pending = make(map[string]CounterSet)
	}
	if len(c.pendingBucket) > 0 {
		d.Buckets = make([]BucketDelta, 0, len(c.pendingBucket))
		for key, v := range c.pendingBucket {
			d.Buckets = append(d.Buckets, BucketDelta{Scope: key.Scope, Series: key.Series, Start: key.Start, Up: v.Up, Down: v.Down})
		}
		slices.SortFunc(d.Buckets, func(a, b BucketDelta) int {
			if a.Start != b.Start {
				return int(a.Start - b.Start)
			}
			if a.Scope != b.Scope {
				return cmpString(a.Scope, b.Scope)
			}
			return cmpString(a.Series, b.Series)
		})
		c.pendingBucket = make(map[trafficBucketKey]CounterSet)
	}
	if len(c.pendingEvents) > 0 {
		d.Events = make([]EventDelta, 0, len(c.pendingEvents))
		for key, v := range c.pendingEvents {
			e := EventDelta{Inbound: key.Inbound, Start: key.Start, Connections: v.Connections, Errors: v.Errors}
			if !v.LastErrorAt.IsZero() {
				at := v.LastErrorAt
				e.LastErrorAt = &at
			}
			d.Events = append(d.Events, e)
		}
		slices.SortFunc(d.Events, func(a, b EventDelta) int {
			if a.Start != b.Start {
				return int(a.Start - b.Start)
			}
			return cmpString(a.Inbound, b.Inbound)
		})
		c.pendingEvents = make(map[inboundEventKey]inboundEventDelta)
	}
	return d
}

// Rates 返回最近一次全局速率样本及其采集时间。
func (c *Collector) Rates() (TrafficSample, time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastRtc, c.lastAt
}

// collect 单轮采集：读取按用户计数器并按 tag 差分累加进内存窗口累计。
func (c *Collector) collect(ctx context.Context) {
	// 内核实例每次重建计数器都会归零，基线必须同步清空，否则会把新读数算成增量或漏记
	if gen := c.mgr.Generation(); gen != c.currentGen() {
		c.reset()
	}
	conn, err := c.clientConn()
	if err != nil {
		return // 内核未运行或统计服务未就绪，下轮重试
	}
	rpcCtx, cancel := context.WithTimeout(ctx, statsRPCTimeout)
	defer cancel()
	values, inboundValues, err := c.queryCounters(rpcCtx, conn)
	if err != nil {
		// 只是一次查询失败（超时/瞬断）：内核实例没变、计数器还在原值上，
		// 此时绝不能清空基线——否则下轮会把「自内核启动以来的总量」当成增量重复累加。
		if gen := c.mgr.Generation(); gen != c.currentGen() {
			c.reset()
		}
		return
	}
	c.accumulateAll(values, inboundValues)
}

// currentGen 返回当前连接对应的实例代号。
func (c *Collector) currentGen() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen
}

// clientConn 返回统计服务连接（实例代号变化时重建连接并清空基线）。
func (c *Collector) clientConn() (*grpc.ClientConn, error) {
	addr := c.mgr.StatsAddr()
	if addr == "" {
		return nil, errNoStatsAddr
	}
	gen := c.mgr.Generation()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil && c.gen == gen {
		return c.conn, nil
	}
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
	conn, err := grpc.NewClient("passthrough:///"+addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		return nil, err
	}
	c.conn, c.gen = conn, gen
	c.last = map[string]CounterSet{}        // 新实例计数器从零开始
	c.lastInbound = map[string]CounterSet{} // 入站计数器同样归零
	return conn, nil
}

// reset 关闭连接并清空基线与速率样本；不清待取走增量——那是已测得的流量，与实例无关。
func (c *Collector) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
	c.gen = 0
	c.last = map[string]CounterSet{}
	c.lastInbound = map[string]CounterSet{}
	c.lastRtc = TrafficSample{}
	c.lastAt = time.Time{}
}

// queryCounters 一次查询取回全部按用户与按入站计数器的当前值。
//
// QueryStats 的返回已带各计数器数值，无需再逐个 GetStats，避免每秒 N 次 RPC。
// 两种计数器共用返回列表但分属不同命名空间，分别解析避免入站名与用户名相同时互相覆盖。
func (c *Collector) queryCounters(ctx context.Context, conn *grpc.ClientConn) (map[string]CounterSet, map[string]CounterSet, error) {
	var resp v2.QueryStatsResponse
	if err := invokeStats(ctx, conn, "QueryStats", &v2.QueryStatsRequest{Patterns: []string{"user>>>", "inbound>>>"}}, &resp); err != nil {
		return nil, nil, err
	}
	values := make(map[string]CounterSet, len(resp.GetStat())/2)
	inboundValues := make(map[string]CounterSet, len(resp.GetStat())/2)
	for _, stat := range resp.GetStat() {
		name := stat.GetName()
		if user, ok := userCounter(name); ok {
			set := values[user]
			if isUplink(name) {
				set.Up = stat.GetValue()
			} else {
				set.Down = stat.GetValue()
			}
			values[user] = set
			continue
		}
		if inbound, ok := inboundCounter(name); ok {
			set := inboundValues[inbound]
			if isUplink(name) {
				set.Up = stat.GetValue()
			} else {
				set.Down = stat.GetValue()
			}
			inboundValues[inbound] = set
		}
	}
	return values, inboundValues, nil
}

// accumulate 把按用户读数差分累加进内存窗口累计（测试入口）。
func (c *Collector) accumulate(values map[string]CounterSet) {
	c.accumulateAll(values, nil)
}

// accumulateAll 把用户与入站读数差分累加进内存窗口累计，并计算全局速率。
// 用户计数器负责累计/配额/速率；入站计数器负责分时总量与各入站趋势。
func (c *Collector) accumulateAll(values, inboundValues map[string]CounterSet) {
	c.mu.Lock()
	defer c.mu.Unlock()
	prev := c.last
	next := make(map[string]CounterSet, len(values))
	var totalUp, totalDown int64
	for user, cur := range values {
		next[user] = cur
		old := prev[user]
		up := max(cur.Up-old.Up, 0)
		down := max(cur.Down-old.Down, 0)
		totalUp += up
		totalDown += down
		if up > 0 || down > 0 {
			d := c.pending[user]
			d.Up += up
			d.Down += down
			c.pending[user] = d
		}
	}
	now := time.Now()
	start := bucketStartOf(now)
	prevInbound := c.lastInbound
	nextInbound := make(map[string]CounterSet, len(inboundValues))
	for inbound, cur := range inboundValues {
		nextInbound[inbound] = cur
		old := prevInbound[inbound]
		up := max(cur.Up-old.Up, 0)
		down := max(cur.Down-old.Down, 0)
		if up == 0 && down == 0 {
			continue
		}
		c.addBucketLocked(db.TrafficScopeInbound, inbound, start, CounterSet{Up: up, Down: down})
		c.addBucketLocked(db.TrafficScopeTotal, "", start, CounterSet{Up: up, Down: down})
	}
	// 跨周期采样（如 RPC 超时）按实际经过秒数归一化，避免下轮出现多倍速率尖峰
	if !c.lastAt.IsZero() {
		if dt := now.Sub(c.lastAt); dt > statsInterval+500*time.Millisecond {
			sec := dt.Seconds()
			totalUp = int64(float64(totalUp) / sec)
			totalDown = int64(float64(totalDown) / sec)
		}
	}
	c.last = next
	c.lastInbound = nextInbound
	c.lastRtc = TrafficSample{Up: totalUp, Down: totalDown}
	c.lastAt = now
}

// addBucketLocked 累加一个分时流量桶增量（调用方持 mu）。
func (c *Collector) addBucketLocked(scope, series string, start int64, delta CounterSet) {
	key := trafficBucketKey{Scope: scope, Series: series, Start: start}
	d := c.pendingBucket[key]
	d.Up += delta.Up
	d.Down += delta.Down
	c.pendingBucket[key] = d
}

// bucketStartOf 把时间对齐到 5 分钟桶起点（Unix 秒）。
func bucketStartOf(t time.Time) int64 {
	return t.Unix() - t.Unix()%int64(trafficBucketSize/time.Second)
}

// cmpString 字符串比较（用于稳定输出增量顺序）。
func cmpString(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
