package singbox

import (
	"testing"
	"time"

	boxlog "github.com/sagernet/sing-box/log"

	"proxy-ui/internal/db"
)

// TestInboundTagFromLog 解析内核日志的入站 tag 前缀。
func TestInboundTagFromLog(t *testing.T) {
	tests := []struct {
		name string
		line string
		tag  string
		ok   bool
	}{
		{"vless", `INFO[0012] inbound/vless[hk]: inbound connection from 1.2.3.4:1234`, "hk", true},
		{"hysteria2", `ERROR[0012] inbound/hysteria2[us-1]: process connection from x: y`, "us-1", true},
		{"中文入站", `INFO[0012] inbound/tuic[日本-1]: inbound packet connection from x`, "日本-1", true},
		{"非入站日志", `INFO[0012] router: match[1] => direct`, "", false},
		{"缺 tag", `INFO[0012] inbound/vless: inbound connection from x`, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tag, ok := inboundTagFromLog(tt.line)
			if ok != tt.ok || tag != tt.tag {
				t.Errorf("inboundTagFromLog(%q) = %q, %v; want %q, %v", tt.line, tag, ok, tt.tag, tt.ok)
			}
		})
	}
}

// TestInboundConnectionAttemptLog 只把 "from" 模板算作连接尝试。
func TestInboundConnectionAttemptLog(t *testing.T) {
	if !isInboundConnectionAttempt("inbound connection from 1.2.3.4") {
		t.Error("TCP 连接应计入尝试")
	}
	if !isInboundConnectionAttempt("inbound packet connection from 1.2.3.4") {
		t.Error("UDP 会话应计入尝试")
	}
	if isInboundConnectionAttempt("inbound connection to 1.1.1.1") {
		t.Error("目标流量日志不应计入连接尝试")
	}
}

// TestObserveLogCountsInboundEvents 连接尝试与错误按入站/5 分钟桶累加并落库，
// 后续只有连接没有错误时保留最近错误时间。
func TestObserveLogCountsInboundEvents(t *testing.T) {
	s := newStatsHarness(t)
	s.collector.observeLog(boxlog.LevelInfo, `INFO[0012] inbound/vless[hk]: inbound connection from 1.2.3.4:1234`)
	s.collector.observeLog(boxlog.LevelInfo, `INFO[0012] inbound/vless[hk]: inbound packet connection from 5.6.7.8:443`)
	s.collector.observeLog(boxlog.LevelError, `ERROR[0013] inbound/vless[hk]: process connection from 9.9.9.9: TLS handshake`)
	s.collector.observeLog(boxlog.LevelInfo, `INFO[0014] inbound/tuic[jp]: inbound connection from 2.2.2.2:443`)
	s.collector.observeLog(boxlog.LevelInfo, `INFO[0014] router: match[1] => direct`) // 非入站日志忽略
	s.recorder.flushPending()

	var rows []db.InboundEventBucket
	if err := s.database.Order("inbound").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("应有 2 个入站的连接事件桶, got %+v", rows)
	}
	if rows[0].Inbound != "hk" || rows[0].Connections != 2 || rows[0].Errors != 1 || rows[0].LastErrorAt == nil {
		t.Errorf("hk 事件桶不符: %+v", rows[0])
	}
	if rows[1].Inbound != "jp" || rows[1].Connections != 1 || rows[1].Errors != 0 || rows[1].LastErrorAt != nil {
		t.Errorf("jp 事件桶不符: %+v", rows[1])
	}
	firstErrorAt := *rows[0].LastErrorAt

	// 同一桶只来连接：错误数累加、最近错误时间保留
	time.Sleep(2 * time.Millisecond)
	s.collector.observeLog(boxlog.LevelInfo, `INFO[0015] inbound/vless[hk]: inbound connection from 3.3.3.3:443`)
	s.recorder.flushPending()
	if err := s.database.First(&rows[0], "inbound = ? AND bucket_start = ?", "hk", rows[0].BucketStart).Error; err != nil {
		t.Fatal(err)
	}
	if rows[0].Connections != 3 || rows[0].Errors != 1 {
		t.Errorf("同桶增量应累加: %+v", rows[0])
	}
	if rows[0].LastErrorAt == nil || !rows[0].LastErrorAt.Equal(firstErrorAt) {
		t.Errorf("无新错误时应保留最近错误时间: %+v", rows[0].LastErrorAt)
	}
}

// TestPruneExpired 过期流量桶与连接事件桶按保留期清理，新桶保留。
func TestPruneExpired(t *testing.T) {
	s := newStatsHarness(t)
	oldStart := time.Now().Add(-statsRetention - time.Hour).Unix()
	newStart := time.Now().Unix()
	rows := []db.TrafficBucket{
		{Scope: db.TrafficScopeTotal, SeriesKey: "", BucketStart: oldStart, UploadBytes: 1},
		{Scope: db.TrafficScopeTotal, SeriesKey: "", BucketStart: newStart, UploadBytes: 2},
	}
	if err := s.database.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	events := []db.InboundEventBucket{
		{Inbound: "in", BucketStart: oldStart, Connections: 1},
		{Inbound: "in", BucketStart: newStart, Connections: 2},
	}
	if err := s.database.Create(&events).Error; err != nil {
		t.Fatal(err)
	}
	s.recorder.pruneExpired()
	var traffic, inbound int64
	s.database.Model(&db.TrafficBucket{}).Count(&traffic)
	s.database.Model(&db.InboundEventBucket{}).Count(&inbound)
	if traffic != 1 || inbound != 1 {
		t.Errorf("应只保留新桶, traffic=%d inbound=%d", traffic, inbound)
	}
}

// TestAccumulateInboundBuckets 入站计数差分写入总量与单入站分桶，同桶多轮合并。
func TestAccumulateInboundBuckets(t *testing.T) {
	s := newStatsHarness(t)
	s.collector.accumulateAll(nil, map[string]CounterSet{
		"in-a": {Up: 100, Down: 200},
		"in-b": {Up: 10, Down: 20},
	})
	s.recorder.flushPending()
	s.collector.accumulateAll(nil, map[string]CounterSet{
		"in-a": {Up: 150, Down: 250},
		"in-b": {Up: 10, Down: 20},
	})
	s.recorder.flushPending()

	var total db.TrafficBucket
	if err := s.database.First(&total, "scope = ? AND series_key = ?", db.TrafficScopeTotal, "").Error; err != nil {
		t.Fatal(err)
	}
	if total.UploadBytes != 160 || total.DownloadBytes != 270 {
		t.Errorf("总量分桶不符: %+v", total)
	}
	var inbound db.TrafficBucket
	if err := s.database.First(&inbound, "scope = ? AND series_key = ?", db.TrafficScopeInbound, "in-a").Error; err != nil {
		t.Fatal(err)
	}
	if inbound.UploadBytes != 150 || inbound.DownloadBytes != 250 {
		t.Errorf("入站分桶不符: %+v", inbound)
	}
	var count int64
	if err := s.database.Model(&db.TrafficBucket{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Errorf("同一 5 分钟桶应合并为 3 行（total + 2 入站）, got %d", count)
	}
}
