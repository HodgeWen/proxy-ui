package singbox

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"proxy-ui/internal/db"
)

// 统计落库参数。
const (
	statsFlushEvery    = 5 * time.Second     // 落库窗口：窗口内差分在内存聚合，到期合并为单事务批量落库
	statsRPCTimeout    = 3 * time.Second     // 单轮 RPC 超时：内核卡死时不能拖住采集循环
	trafficBucketSize  = 5 * time.Minute     // 分时流量/连接事件桶宽
	statsRetention     = 30 * 24 * time.Hour // 分时数据保留时长
	statsPruneInterval = time.Hour           // 过期分时数据清理周期
	statsInterval      = time.Second         // 采集周期
)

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
	Up   int64 `json:"up,omitempty"`
	Down int64 `json:"down,omitempty"`
}

// TrafficSample 全局速率样本（字节/秒）。
type TrafficSample struct {
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}

// Recorder 统计落库：把来自本机采集器与各节点的增量按 5 秒窗口单事务批量落库。
// 采集与落库拆开，节点模式只需要采集（Collector），主控把多个来源汇进 Recorder。
type Recorder struct {
	db *gorm.DB

	mu      sync.Mutex
	pending Delta
	sources []func() Delta
	onQuota func(tokenIDs []uint) // 落库成功后的即时配额核对回调（api 侧注入，见 SetQuotaReconciler）

	ownersMu sync.Mutex
	owners   map[string]uint // 用户归属缓存：用户名 -> 订阅用户 ID（nil＝未加载或已失效）
}

// NewRecorder 构造统计落库器；database 为面板数据库。
func NewRecorder(database *gorm.DB) *Recorder {
	return &Recorder{db: database}
}

// Add 把任意来源的增量并入待落库窗口（线程安全）。
func (r *Recorder) Add(d Delta) {
	if d.Empty() {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pending.Merge(d)
}

// AddSource 注册一个「每次落库前先拉取」的来源（主控本机 Collector.Drain 注册在这里）。
func (r *Recorder) AddSource(fn func() Delta) {
	if fn == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sources = append(r.sources, fn)
}

// Run 常驻落库直至 ctx 取消：按落库窗口批量落库，按小时清理过期分时数据。
func (r *Recorder) Run(ctx context.Context) {
	flush := time.NewTicker(statsFlushEvery)
	defer flush.Stop()
	prune := time.NewTicker(statsPruneInterval)
	defer prune.Stop()
	for {
		select {
		case <-ctx.Done():
			r.flushPending() // 退出前把窗口内已测得的增量落库，尽量不丢数
			return
		case <-flush.C:
			r.flushPending()
		case <-prune.C:
			r.pruneExpired()
		}
	}
}

// SetQuotaReconciler 注入「落库成功后即时核对配额」回调（参数为本轮有流量的订阅用户 ID）。
// 配额核对逻辑在 api 包，singbox 直接 import api 会成环，故由 api 侧装配时传入；缺省不核对。
// 回调在落库 goroutine 同步执行。
func (r *Recorder) SetQuotaReconciler(fn func(tokenIDs []uint)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onQuota = fn
}

// InvalidateOwners 失效用户归属缓存：凡会改用户或订阅绑定的写操作落库后由 api 侧调用。
func (r *Recorder) InvalidateOwners() {
	r.ownersMu.Lock()
	defer r.ownersMu.Unlock()
	r.owners = nil
}

// pruneExpired 删除超过保留期的分时流量与连接事件桶。
func (r *Recorder) pruneExpired() {
	cutoff := time.Now().Add(-statsRetention).Unix()
	if err := r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("bucket_start < ?", cutoff).Delete(&db.TrafficBucket{}).Error; err != nil {
			return err
		}
		return tx.Where("bucket_start < ?", cutoff).Delete(&db.InboundEventBucket{}).Error
	}); err != nil {
		slog.Warn("清理过期分时数据失败", "err", err)
	}
}

// flushPending 落库窗口到期：先拉取全部来源，再取出窗口内增量单事务批量落库。
// 落库失败把全部增量并回内存，下轮窗口重试（不丢数）；成功后对本轮有流量的订阅用户
// 即时核对配额，超限/到期的暂停不必再等周期核对循环。
func (r *Recorder) flushPending() {
	for _, source := range r.sourcesSnapshot() {
		r.Add(source())
	}
	r.mu.Lock()
	if r.pending.Empty() {
		r.mu.Unlock()
		return
	}
	deltas := r.pending
	r.pending = Delta{}
	hook := r.onQuota
	r.mu.Unlock()

	tokenIDs, err := r.flush(deltas, time.Now())
	if err != nil {
		slog.Warn("统计流量批量落库失败，增量并回内存待下轮重试", "err", err)
		r.Add(deltas)
		return
	}
	if hook != nil && len(tokenIDs) > 0 {
		hook(tokenIDs)
	}
}

// sourcesSnapshot 复制已注册来源，避免持锁调用外部方法。
func (r *Recorder) sourcesSnapshot() []func() Delta {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]func() Delta(nil), r.sources...)
}

// flush 把窗口增量合并落库：单事务内批量 upsert 用户流量、订阅用户累计、
// 5 分钟流量桶与入站连接事件桶，返回本轮有流量的订阅用户 ID。
func (r *Recorder) flush(deltas Delta, now time.Time) ([]uint, error) {
	owners, err := r.userOwners()
	if err != nil {
		return nil, err
	}
	userRows := make([]db.UserTraffic, 0, len(deltas.Users))
	tokenDeltas := map[uint]CounterSet{}
	for tag, d := range deltas.Users {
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
	bucketRows := make([]db.TrafficBucket, 0, len(deltas.Buckets))
	for _, d := range deltas.Buckets {
		bucketRows = append(bucketRows, db.TrafficBucket{
			Scope: d.Scope, SeriesKey: d.Series, BucketStart: d.Start,
			UploadBytes: d.Up, DownloadBytes: d.Down, UpdatedAt: now,
		})
	}
	eventRows := make([]db.InboundEventBucket, 0, len(deltas.Events))
	for _, d := range deltas.Events {
		row := db.InboundEventBucket{
			Inbound: d.Inbound, BucketStart: d.Start,
			Connections: d.Connections, Errors: d.Errors, UpdatedAt: now,
		}
		if d.LastErrorAt != nil && !d.LastErrorAt.IsZero() {
			lastErrorAt := *d.LastErrorAt
			row.LastErrorAt = &lastErrorAt
		}
		eventRows = append(eventRows, row)
	}
	err = r.db.Transaction(func(tx *gorm.DB) error {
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
func (r *Recorder) userOwners() (map[string]uint, error) {
	r.ownersMu.Lock()
	defer r.ownersMu.Unlock()
	if r.owners != nil {
		return r.owners, nil
	}
	var users []db.InboundUser
	if err := r.db.Find(&users).Error; err != nil {
		return nil, err
	}
	var bindings []db.SubscriptionNode
	if err := r.db.Find(&bindings).Error; err != nil {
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
	r.owners = owners
	return owners, nil
}
