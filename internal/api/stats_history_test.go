package api

import (
	"testing"
	"time"

	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
)

// TestTrafficSeriesAggregatesWithTimezone 分时流量按本地时区对齐时间桶，补零并返回区间汇总；
// 入站范围包含当前所有入站（零流量也返回）。
func TestTrafficSeriesAggregatesWithTimezone(t *testing.T) {
	a := newInboundTestAPI(t)
	in1, err := a.createInbound(inboundReq{Name: "in-1", Protocol: singbox.ProtoVLESS})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.createInbound(inboundReq{Name: "in-2", Protocol: singbox.ProtoVLESS}); err != nil {
		t.Fatal(err)
	}
	// 以 UTC+8 的 10:00 为起点，放两个 5 分钟桶（10:00 与 10:05）
	localStart := time.Date(2026, 12, 3, 10, 0, 0, 0, time.FixedZone("CST", 8*3600)).Unix()
	for _, row := range []db.TrafficBucket{
		{Scope: db.TrafficScopeTotal, SeriesKey: "", BucketStart: localStart, UploadBytes: 10, DownloadBytes: 20},
		{Scope: db.TrafficScopeTotal, SeriesKey: "", BucketStart: localStart + 300, UploadBytes: 5, DownloadBytes: 5},
		{Scope: db.TrafficScopeInbound, SeriesKey: in1.Name, BucketStart: localStart, UploadBytes: 10, DownloadBytes: 20},
		{Scope: db.TrafficScopeInbound, SeriesKey: in1.Name, BucketStart: localStart + 300, UploadBytes: 5, DownloadBytes: 5},
	} {
		if err := a.db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	q := seriesQuery{
		From: localStart - 3600, To: localStart + 7200, Step: 3600,
		TZOffset: 8 * 3600,
	}
	resp, err := a.trafficSeries(q, db.TrafficScopeTotal)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Points) != 3 {
		t.Fatalf("应补齐 3 个小时桶, got %+v", resp.Points)
	}
	if resp.Points[0].Up != 0 || resp.Points[1].Up != 15 || resp.Points[1].Down != 25 || resp.Points[2].Up != 0 {
		t.Errorf("小时聚合/补零不符: %+v", resp.Points)
	}
	if resp.Total.Up != 15 || resp.Total.Down != 25 {
		t.Errorf("区间汇总不符: %+v", resp.Total)
	}

	resp, err = a.trafficSeries(q, db.TrafficScopeInbound)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Series) != 2 {
		t.Fatalf("应包含当前两个入站（零流量也返回）, got %+v", resp.Series)
	}
	if resp.Series[0].Key != in1.Name || resp.Series[0].Up != 15 || len(resp.Series[0].Points) != 3 {
		t.Errorf("入站 1 系列不符: %+v", resp.Series[0])
	}
	if resp.Series[1].Key != "in-2" || resp.Series[1].Up != 0 {
		t.Errorf("入站 2 应返回零值系列: %+v", resp.Series[1])
	}
}

// TestServerTrafficRanking 服务器流量按入站归属聚合：本机与远程分开统计、按总量降序，
// 已删除入站（无归属）的历史流量被忽略。
func TestServerTrafficRanking(t *testing.T) {
	a := newInboundTestAPI(t)
	server := db.Server{Name: "hk", Host: "43.154.3.205", AgentPort: 2096, Secret: "k"}
	if err := a.db.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	local, err := a.createInbound(inboundReq{Name: "local-in", Protocol: singbox.ProtoVLESS})
	if err != nil {
		t.Fatal(err)
	}
	remote, err := a.createInbound(inboundReq{Name: "remote-in", Protocol: singbox.ProtoVLESS, ServerID: &server.ID})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC).Unix()
	for _, row := range []db.TrafficBucket{
		{Scope: db.TrafficScopeInbound, SeriesKey: local.Name, BucketStart: start, UploadBytes: 60, DownloadBytes: 40},
		{Scope: db.TrafficScopeInbound, SeriesKey: remote.Name, BucketStart: start, UploadBytes: 20, DownloadBytes: 30},
		{Scope: db.TrafficScopeInbound, SeriesKey: "deleted-in", BucketStart: start, UploadBytes: 999, DownloadBytes: 999},
		// 非入站维度不参与服务器排名
		{Scope: db.TrafficScopeTotal, SeriesKey: "", BucketStart: start, UploadBytes: 999, DownloadBytes: 999},
	} {
		if err := a.db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	resp, err := a.serverTraffic(start, start+3600)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Rows) != 2 {
		t.Fatalf("应返回本机与一台远程服务器, got %+v", resp.Rows)
	}
	if resp.Rows[0].ServerID != 0 || resp.Rows[0].Total != 100 || resp.Rows[0].Up != 60 {
		t.Errorf("本机排名行不符: %+v", resp.Rows[0])
	}
	if resp.Rows[1].ServerID != server.ID || resp.Rows[1].Total != 50 || resp.Rows[1].Name != "hk" {
		t.Errorf("远程排名行不符: %+v", resp.Rows[1])
	}
	if len(resp.Rows[1].Inbounds) != 1 || resp.Rows[1].Inbounds[0] != remote.Name {
		t.Errorf("远程入站名列表不符: %+v", resp.Rows[1].Inbounds)
	}
	if resp.Total.Up != 80 || resp.Total.Down != 70 {
		t.Errorf("总量应忽略已删除入站与非入站维度: %+v", resp.Total)
	}
}

// TestInboundHealthSummary 入站健康度按小时聚合连接/错误，返回错误率与最近错误时间，
// 当前所有入站都出现在汇总里（零错误也返回）。
func TestInboundHealthSummary(t *testing.T) {
	a := newInboundTestAPI(t)
	in1, err := a.createInbound(inboundReq{Name: "h-in", Protocol: singbox.ProtoVLESS})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.createInbound(inboundReq{Name: "quiet", Protocol: singbox.ProtoVLESS}); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC).Unix()
	lastError := time.Unix(start+120, 0)
	for _, row := range []db.InboundEventBucket{
		{Inbound: in1.Name, BucketStart: start, Connections: 10, Errors: 1, LastErrorAt: &lastError},
		{Inbound: in1.Name, BucketStart: start + 300, Connections: 10, Errors: 3, LastErrorAt: &lastError},
	} {
		if err := a.db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	resp, err := a.inboundHealth(seriesQuery{
		From: start - 3600, To: start + 7200, Step: 3600, TZOffset: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Series) != 2 {
		t.Fatalf("汇总应包含 2 个当前入站, got %+v", resp.Series)
	}
	got := resp.Series[0]
	if got.Inbound != in1.Name || got.Connections != 20 || got.Errors != 4 {
		t.Errorf("连接/错误汇总不符: %+v", got)
	}
	if got.ErrorRate != 0.2 {
		t.Errorf("错误率 = 4/20 = 0.2, got %v", got.ErrorRate)
	}
	if got.LastErrorAt == nil || !got.LastErrorAt.Equal(lastError) {
		t.Errorf("最近错误时间不符: %+v", got.LastErrorAt)
	}
	if got.Points[1].Connections != 20 || got.Points[1].Errors != 4 {
		t.Errorf("小时桶聚合不符: %+v", got.Points)
	}
	if resp.Series[1].Inbound != "quiet" || resp.Series[1].Errors != 0 || resp.Series[1].ErrorRate != 0 {
		t.Errorf("零错误入站也应返回: %+v", resp.Series[1])
	}
}
