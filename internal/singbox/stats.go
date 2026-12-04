package singbox

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	v2 "github.com/sagernet/sing-box/experimental/v2rayapi"

	"proxy-ui/internal/db"
)

// 统计采集参数。
const (
	statsInterval      = time.Second         // 采集周期
	statsFlushEvery    = 5 * time.Second     // 落库窗口：窗口内差分在内存聚合，到期合并为单事务批量落库
	statsRPCTimeout    = 3 * time.Second     // 单轮 RPC 超时：内核卡死时不能拖住采集循环
	trafficBucketSize  = 5 * time.Minute     // 分时流量/连接事件桶宽
	statsRetention     = 30 * 24 * time.Hour // 分时数据保留时长
	statsPruneInterval = time.Hour           // 过期分时数据清理周期
)

// StatsMonitor 内核统计采集：周期读取 v2ray 统计服务的按用户与按入站计数器。
// 用户计数器负责累计流量、配额与实时速率；入站计数器只写入 5 分钟分时桶，供趋势图与热力图聚合。
// 两类计数器分属不同命名空间，分别存基线与累计，避免入站名与用户名相同时互相覆盖。
//
// 同时监听内核日志（入站连接尝试/错误）写入连接事件桶；所有增量在同一个落库窗口
// 合并为单事务批量落库（面板重启后累计值保留）。
type StatsMonitor struct {
	mgr *Manager
	db  *gorm.DB

	mu            sync.Mutex
	conn          *grpc.ClientConn                      // v2ray 统计 gRPC 连接
	gen           uint64                                // 连接对应的内核实例代号
	last          map[string]CounterSet                 // 按用户计数器 tag -> 上次读数（差分基线）
	lastInbound   map[string]CounterSet                 // 按入站计数器 tag -> 上次读数（差分基线）
	pending       map[string]CounterSet                 // 落库窗口内已累计未落库的用户增量（已测得的流量，内核实例重建也不清）
	pendingBucket map[trafficBucketKey]CounterSet       // 分时流量分桶增量
	pendingEvents map[inboundEventKey]inboundEventDelta // 入站连接事件增量
	onQuota       func(tokenIDs []uint)                 // 落库成功后的即时配额核对回调（api 侧注入，见 SetQuotaReconciler）
	lastRtc       TrafficSample                         // 最近一次全局速率样本
	lastAt        time.Time                             // 速率样本时间

	ownersMu sync.Mutex
	owners   map[string]uint // 用户归属缓存：用户名 -> 订阅用户 ID（nil＝未加载或已失效）
}

// trafficBucketKey 分时流量桶的内存键。
type trafficBucketKey struct {
	Scope  string
	Series string
	Start  int64
}

// inboundEventKey 入站连接事件桶的内存键。
type inboundEventKey struct {
	Inbound string
	Start   int64
}

// inboundEventDelta 一个落库窗口内某入站新增的连接尝试与错误。
type inboundEventDelta struct {
	Connections int64
	Errors      int64
	LastErrorAt time.Time
}

// CounterSet 单个 tag 的上/下行读数。
type CounterSet struct {
	Up   int64
	Down int64
}

// TrafficSample 全局速率样本（字节/秒）。
type TrafficSample struct {
	Up   int64
	Down int64
}

// NewStatsMonitor 构造统计采集器；database 为面板数据库。
func NewStatsMonitor(mgr *Manager, database *gorm.DB) *StatsMonitor {
	s := &StatsMonitor{
		mgr: mgr, db: database,
		last:          map[string]CounterSet{},
		lastInbound:   map[string]CounterSet{},
		pending:       map[string]CounterSet{},
		pendingBucket: map[trafficBucketKey]CounterSet{},
		pendingEvents: map[inboundEventKey]inboundEventDelta{},
	}
	mgr.SetLogObserver(s.observeLog)
	return s
}

// Run 常驻采集直至 ctx 取消：每秒差分，按落库窗口批量落库，按小时清理过期分时数据。
func (s *StatsMonitor) Run(ctx context.Context) {
	tick := time.NewTicker(statsInterval)
	defer tick.Stop()
	flush := time.NewTicker(statsFlushEvery)
	defer flush.Stop()
	prune := time.NewTicker(statsPruneInterval)
	defer prune.Stop()
	for {
		select {
		case <-ctx.Done():
			s.flushPending() // 退出前把窗口内已测得的增量落库，尽量不丢数
			s.reset()
			return
		case <-tick.C:
			s.collect(ctx)
		case <-flush.C:
			s.flushPending()
		case <-prune.C:
			s.pruneExpired()
		}
	}
}

// pruneExpired 删除超过保留期的分时流量与连接事件桶。
func (s *StatsMonitor) pruneExpired() {
	cutoff := time.Now().Add(-statsRetention).Unix()
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("bucket_start < ?", cutoff).Delete(&db.TrafficBucket{}).Error; err != nil {
			return err
		}
		return tx.Where("bucket_start < ?", cutoff).Delete(&db.InboundEventBucket{}).Error
	}); err != nil {
		slog.Warn("清理过期分时数据失败", "err", err)
	}
}

// Rates 返回最近一次全局速率样本及其采集时间。
func (s *StatsMonitor) Rates() (TrafficSample, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastRtc, s.lastAt
}

// SetQuotaReconciler 注入「落库成功后即时核对配额」回调（参数为本轮有流量的订阅用户 ID）。
// 配额核对逻辑在 api 包，singbox 直接 import api 会成环，故由 api 侧装配时传入；缺省不核对。
// 回调在采集 goroutine 同步执行（核对顺序与落库一致；期间采集暂停，计数器是绝对值，恢复后差分不丢）。
func (s *StatsMonitor) SetQuotaReconciler(fn func(tokenIDs []uint)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onQuota = fn
}

// InvalidateOwners 失效用户归属缓存：凡会改用户或订阅绑定的写操作落库后由 api 侧调用
// （挂点在 applyKernelConfig 入口，即所有写 handler 的收口处），下轮落库按最新归属重建。
func (s *StatsMonitor) InvalidateOwners() {
	s.ownersMu.Lock()
	defer s.ownersMu.Unlock()
	s.owners = nil
}

// collect 单轮采集：读取按用户计数器并按 tag 差分累加进内存窗口累计。
func (s *StatsMonitor) collect(ctx context.Context) {
	// 内核实例每次重建计数器都会归零，基线必须同步清空，否则会把新读数算成增量或漏记
	if gen := s.mgr.Generation(); gen != s.currentGen() {
		s.reset()
	}
	conn, err := s.clientConn()
	if err != nil {
		return // 内核未运行或统计服务未就绪，下轮重试
	}
	rpcCtx, cancel := context.WithTimeout(ctx, statsRPCTimeout)
	defer cancel()
	values, inboundValues, err := s.queryCounters(rpcCtx, conn)
	if err != nil {
		// 只是一次查询失败（超时/瞬断）：内核实例没变、计数器还在原值上，
		// 此时绝不能清空基线——否则下轮会把「自内核启动以来的总量」当成增量重复累加。
		if gen := s.mgr.Generation(); gen != s.currentGen() {
			s.reset()
		}
		return
	}
	s.accumulateAll(values, inboundValues)
}

// currentGen 返回当前连接对应的实例代号。
func (s *StatsMonitor) currentGen() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gen
}

// clientConn 返回统计服务连接（实例代号变化时重建连接并清空基线）。
func (s *StatsMonitor) clientConn() (*grpc.ClientConn, error) {
	addr := s.mgr.StatsAddr()
	if addr == "" {
		return nil, errNoStatsAddr
	}
	gen := s.mgr.Generation()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil && s.gen == gen {
		return s.conn, nil
	}
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
	conn, err := grpc.NewClient("passthrough:///"+addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		return nil, err
	}
	s.conn, s.gen = conn, gen
	s.last = map[string]CounterSet{}        // 新实例计数器从零开始
	s.lastInbound = map[string]CounterSet{} // 入站计数器同样归零
	return conn, nil
}

// reset 关闭连接并清空基线与速率样本；不清待落库增量——那是已测得的流量，与实例无关。
func (s *StatsMonitor) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
	s.gen = 0
	s.last = map[string]CounterSet{}
	s.lastInbound = map[string]CounterSet{}
	s.lastRtc = TrafficSample{}
	s.lastAt = time.Time{}
}

// queryCounters 一次查询取回全部按用户与按入站计数器的当前值。
//
// QueryStats 的返回已带各计数器数值，无需再逐个 GetStats，避免每秒 N 次 RPC。
// 两种计数器共用返回列表但分属不同命名空间，分别解析避免入站名与用户名相同时互相覆盖。
func (s *StatsMonitor) queryCounters(ctx context.Context, conn *grpc.ClientConn) (map[string]CounterSet, map[string]CounterSet, error) {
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

// accumulate 把按用户读数差分累加进内存窗口累计（测试与兼容入口）。
func (s *StatsMonitor) accumulate(values map[string]CounterSet) {
	s.accumulateAll(values, nil)
}

// accumulateAll 把用户与入站读数差分累加进内存窗口累计，并计算全局速率。
// 用户计数器负责累计/配额/速率；入站计数器负责分时总量与各入站趋势。
func (s *StatsMonitor) accumulateAll(values, inboundValues map[string]CounterSet) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.last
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
			d := s.pending[user]
			d.Up += up
			d.Down += down
			s.pending[user] = d
		}
	}
	now := time.Now()
	start := bucketStartOf(now)
	prevInbound := s.lastInbound
	nextInbound := make(map[string]CounterSet, len(inboundValues))
	for inbound, cur := range inboundValues {
		nextInbound[inbound] = cur
		old := prevInbound[inbound]
		up := max(cur.Up-old.Up, 0)
		down := max(cur.Down-old.Down, 0)
		if up == 0 && down == 0 {
			continue
		}
		s.addBucketLocked(db.TrafficScopeInbound, inbound, start, CounterSet{Up: up, Down: down})
		s.addBucketLocked(db.TrafficScopeTotal, "", start, CounterSet{Up: up, Down: down})
	}
	// 跨周期采样（如 RPC 超时）按实际经过秒数归一化，避免下轮出现多倍速率尖峰
	if !s.lastAt.IsZero() {
		if dt := now.Sub(s.lastAt); dt > statsInterval+500*time.Millisecond {
			sec := dt.Seconds()
			totalUp = int64(float64(totalUp) / sec)
			totalDown = int64(float64(totalDown) / sec)
		}
	}
	s.last = next
	s.lastInbound = nextInbound
	s.lastRtc = TrafficSample{Up: totalUp, Down: totalDown}
	s.lastAt = now
}

// addBucketLocked 累加一个分时流量桶增量（调用方持 mu）。
func (s *StatsMonitor) addBucketLocked(scope, series string, start int64, delta CounterSet) {
	key := trafficBucketKey{Scope: scope, Series: series, Start: start}
	d := s.pendingBucket[key]
	d.Up += delta.Up
	d.Down += delta.Down
	s.pendingBucket[key] = d
}

// bucketStartOf 把时间对齐到 5 分钟桶起点（Unix 秒）。
func bucketStartOf(t time.Time) int64 {
	return t.Unix() - t.Unix()%int64(trafficBucketSize/time.Second)
}

// flushPending 落库窗口到期：取出窗口内累计的用户流量、分时桶与连接事件，单事务批量落库。
// 落库失败把全部增量并回内存累计，下轮窗口重试（不丢数）；成功后对本轮有流量的订阅用户
// 即时核对配额，超限/到期的暂停不必再等周期核对循环。
func (s *StatsMonitor) flushPending() {
	s.mu.Lock()
	if len(s.pending) == 0 && len(s.pendingBucket) == 0 && len(s.pendingEvents) == 0 {
		s.mu.Unlock()
		return
	}
	deltas := s.pending
	buckets := s.pendingBucket
	events := s.pendingEvents
	s.pending = make(map[string]CounterSet, len(deltas))
	s.pendingBucket = make(map[trafficBucketKey]CounterSet, len(buckets))
	s.pendingEvents = make(map[inboundEventKey]inboundEventDelta, len(events))
	hook := s.onQuota
	s.mu.Unlock()

	tokenIDs, err := s.flush(deltas, buckets, events, time.Now())
	if err != nil {
		slog.Warn("统计流量批量落库失败，增量并回内存待下轮重试", "err", err)
		s.requeue(deltas, buckets, events)
		return
	}
	if hook != nil && len(tokenIDs) > 0 {
		hook(tokenIDs)
	}
}

// requeue 把未落库的增量并回内存累计（期间新采到的增量在另一份 map 上，两者相加即全量）。
func (s *StatsMonitor) requeue(deltas map[string]CounterSet, buckets map[trafficBucketKey]CounterSet, events map[inboundEventKey]inboundEventDelta) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for tag, d := range deltas {
		p := s.pending[tag]
		p.Up += d.Up
		p.Down += d.Down
		s.pending[tag] = p
	}
	for key, d := range buckets {
		p := s.pendingBucket[key]
		p.Up += d.Up
		p.Down += d.Down
		s.pendingBucket[key] = p
	}
	for key, d := range events {
		p := s.pendingEvents[key]
		p.Connections += d.Connections
		p.Errors += d.Errors
		if d.LastErrorAt.After(p.LastErrorAt) {
			p.LastErrorAt = d.LastErrorAt
		}
		s.pendingEvents[key] = p
	}
}

// flush 把窗口增量合并落库：单事务内批量 upsert 用户流量、订阅用户累计、
// 5 分钟流量桶与入站连接事件桶，返回本轮有流量的订阅用户 ID。
// 单事务让各表同窗口一致、每窗口只 fsync 一次；任一步失败整体回滚，由调用方把增量并回内存重试。
func (s *StatsMonitor) flush(deltas map[string]CounterSet, buckets map[trafficBucketKey]CounterSet, events map[inboundEventKey]inboundEventDelta, now time.Time) ([]uint, error) {
	owners, err := s.userOwners()
	if err != nil {
		return nil, err
	}
	userRows := make([]db.UserTraffic, 0, len(deltas))
	tokenDeltas := map[uint]CounterSet{}
	for tag, d := range deltas {
		tokenID, alive := owners[tag]
		if !alive {
			// 用户已被删除（取消勾选/删订阅用户）：窗口内残留的增量直接丢弃。
			// 绝不写展示行，否则未来同名用户会把旧流量继承走；最多损失一个落库窗口的配额计数。
			continue
		}
		userRows = append(userRows, db.UserTraffic{
			Tag: tag, TokenID: tokenID, UploadBytes: d.Up, DownloadBytes: d.Down, UpdatedAt: now,
		})
		if tokenID == 0 {
			continue // 无订阅的手动用户不计入任何配额
		}
		sum := tokenDeltas[tokenID]
		sum.Up += d.Up
		sum.Down += d.Down
		tokenDeltas[tokenID] = sum
	}
	tokenRows := make([]db.TokenTraffic, 0, len(tokenDeltas))
	for tokenID, d := range tokenDeltas {
		tokenRows = append(tokenRows, db.TokenTraffic{
			TokenID: tokenID, UploadBytes: d.Up, DownloadBytes: d.Down, UpdatedAt: now,
		})
	}
	bucketRows := make([]db.TrafficBucket, 0, len(buckets))
	for key, d := range buckets {
		bucketRows = append(bucketRows, db.TrafficBucket{
			Scope: key.Scope, SeriesKey: key.Series, BucketStart: key.Start,
			UploadBytes: d.Up, DownloadBytes: d.Down, UpdatedAt: now,
		})
	}
	eventRows := make([]db.InboundEventBucket, 0, len(events))
	for key, d := range events {
		row := db.InboundEventBucket{
			Inbound: key.Inbound, BucketStart: key.Start,
			Connections: d.Connections, Errors: d.Errors, UpdatedAt: now,
		}
		if !d.LastErrorAt.IsZero() {
			lastErrorAt := d.LastErrorAt
			row.LastErrorAt = &lastErrorAt
		}
		eventRows = append(eventRows, row)
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if len(userRows) > 0 {
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "tag"}},
				DoUpdates: trafficIncrementSet("token_id", "updated_at"), // token_id 随最新绑定更新（用户重建后归属可能变化）
			}).Create(&userRows).Error; err != nil {
				return err
			}
		}
		if len(tokenRows) > 0 {
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "token_id"}},
				DoUpdates: trafficIncrementSet("updated_at"),
			}).Create(&tokenRows).Error; err != nil {
				return err
			}
		}
		if len(bucketRows) > 0 {
			if err := tx.Clauses(clause.OnConflict{
				Columns: []clause.Column{
					{Name: "scope"}, {Name: "series_key"}, {Name: "bucket_start"},
				},
				DoUpdates: trafficIncrementSet("updated_at"),
			}).Create(&bucketRows).Error; err != nil {
				return err
			}
		}
		if len(eventRows) > 0 {
			if err := tx.Clauses(clause.OnConflict{
				Columns: []clause.Column{{Name: "inbound"}, {Name: "bucket_start"}},
				DoUpdates: clause.Set{
					{Column: clause.Column{Name: "connections"}, Value: gorm.Expr("connections + excluded.connections")},
					{Column: clause.Column{Name: "errors"}, Value: gorm.Expr("errors + excluded.errors")},
					{Column: clause.Column{Name: "last_error_at"}, Value: gorm.Expr(
						"CASE WHEN excluded.last_error_at IS NULL THEN last_error_at ELSE excluded.last_error_at END")},
					{Column: clause.Column{Name: "updated_at"}, Value: gorm.Expr("excluded.updated_at")},
				},
			}).Create(&eventRows).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	tokenIDs := make([]uint, 0, len(tokenDeltas))
	for id := range tokenDeltas {
		tokenIDs = append(tokenIDs, id)
	}
	slices.Sort(tokenIDs)
	return tokenIDs, nil
}

// trafficIncrementSet 生成流量表批量 upsert 的更新集：累计列做增量加法（当前行 + 本行新值），
// 其余给定列直接取本行新值。SQLite 的 excluded 指代本行拟写入的值。
func trafficIncrementSet(plainColumns ...string) clause.Set {
	set := clause.Set{
		{Column: clause.Column{Name: "upload_bytes"}, Value: gorm.Expr("upload_bytes + excluded.upload_bytes")},
		{Column: clause.Column{Name: "download_bytes"}, Value: gorm.Expr("download_bytes + excluded.download_bytes")},
	}
	for _, name := range plainColumns {
		set = append(set, clause.Assignment{Column: clause.Column{Name: name}, Value: gorm.Expr("excluded." + name)})
	}
	return set
}

// userOwners 返回 用户名 -> 所属订阅用户 ID（未绑定订阅的手动用户为 0）。
// 结果缓存：全表扫描只在首轮落库与失效后发生，查询失败不写缓存。
func (s *StatsMonitor) userOwners() (map[string]uint, error) {
	s.ownersMu.Lock()
	defer s.ownersMu.Unlock()
	if s.owners != nil {
		return s.owners, nil
	}
	var users []db.InboundUser
	if err := s.db.Find(&users).Error; err != nil {
		return nil, err
	}
	var bindings []db.SubscriptionNode
	if err := s.db.Find(&bindings).Error; err != nil {
		return nil, err
	}
	byUser := make(map[uint]uint, len(bindings))
	for _, b := range bindings {
		byUser[b.InboundUserID] = b.TokenID
	}
	owners := make(map[string]uint, len(users))
	for _, u := range users {
		owners[u.Name] = byUser[u.ID]
	}
	s.owners = owners
	return owners, nil
}
