package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"proxy-ui/internal/db"
)

// 分时查询参数与返回上限。
const (
	defaultSeriesRange = 24 * time.Hour
	maxSeriesPoints    = 2000
	minSeriesStep      = 5 * time.Minute
	maxSeriesStep      = 24 * time.Hour
)

// seriesQuery 分时查询的公共参数。
type seriesQuery struct {
	From     int64 // 区间起点（Unix 秒，按 tzOffset 对齐到 step）
	To       int64 // 区间终点（Unix 秒，不含）
	Step     int64 // 时间桶宽（秒）
	TZOffset int64 // 本地时区偏移（秒，东为正）
}

// parseSeriesQuery 解析分时查询参数：from/to 为 Unix 秒，step 为秒，tzOffset 为分钟（东为正）。
func parseSeriesQuery(c *gin.Context) (seriesQuery, error) {
	now := time.Now()
	from := now.Add(-defaultSeriesRange).Unix()
	to := now.Unix()
	var err error
	if raw := strings.TrimSpace(c.Query("from")); raw != "" {
		if from, err = strconv.ParseInt(raw, 10, 64); err != nil {
			return seriesQuery{}, errors.New("from 必须是 Unix 秒")
		}
	}
	if raw := strings.TrimSpace(c.Query("to")); raw != "" {
		if to, err = strconv.ParseInt(raw, 10, 64); err != nil {
			return seriesQuery{}, errors.New("to 必须是 Unix 秒")
		}
	}
	step := int64((60 * time.Minute).Seconds())
	if raw := strings.TrimSpace(c.Query("step")); raw != "" {
		if step, err = strconv.ParseInt(raw, 10, 64); err != nil {
			return seriesQuery{}, errors.New("step 必须是秒数")
		}
	}
	tzOffset := int64(0)
	if raw := strings.TrimSpace(c.Query("tzOffset")); raw != "" {
		if tzOffset, err = strconv.ParseInt(raw, 10, 64); err != nil {
			return seriesQuery{}, errors.New("tzOffset 必须是分钟数")
		}
	}
	if tzOffset < -14*60 || tzOffset > 14*60 {
		return seriesQuery{}, errors.New("tzOffset 超出有效范围")
	}
	if step < int64(minSeriesStep.Seconds()) || step > int64(maxSeriesStep.Seconds()) {
		return seriesQuery{}, fmt.Errorf("step 需在 %d 到 %d 秒之间", int64(minSeriesStep.Seconds()), int64(maxSeriesStep.Seconds()))
	}
	if from >= to {
		return seriesQuery{}, errors.New("from 必须早于 to")
	}
	offsetSeconds := tzOffset * 60
	alignedFrom := alignSeriesStart(from, step, offsetSeconds)
	if (to-alignedFrom+step-1)/step > maxSeriesPoints {
		return seriesQuery{}, fmt.Errorf("查询区间最多返回 %d 个点，请增大 step 或缩小范围", maxSeriesPoints)
	}
	return seriesQuery{From: alignedFrom, To: to, Step: step, TZOffset: offsetSeconds}, nil
}

// alignSeriesStart 以本地时区对齐桶起点（SQLite 里分桶存的是 Unix 秒）。
func alignSeriesStart(unix, step, offsetSeconds int64) int64 {
	local := unix + offsetSeconds
	local -= local % step
	return local - offsetSeconds
}

// trafficSeriesPoint 分时流量桶。
type trafficSeriesPoint struct {
	Start int64 `json:"start"` // 桶起点（Unix 秒）
	Up    int64 `json:"up"`    // 上行字节数
	Down  int64 `json:"down"`  // 下行字节数
}

// trafficSeries 单个入站的分时流量系列。
type trafficSeries struct {
	Key    string               `json:"key"`    // 入站名（total 为空）
	Up     int64                `json:"up"`     // 区间上行合计
	Down   int64                `json:"down"`   // 区间下行合计
	Points []trafficSeriesPoint `json:"points"` // 按时间桶排列
}

// trafficSeriesResp 分时流量接口响应。
type trafficSeriesResp struct {
	Scope    string               `json:"scope"`    // total / inbound
	From     int64                `json:"from"`     // 区间起点
	To       int64                `json:"to"`       // 区间终点（不含）
	Step     int64                `json:"step"`     // 桶宽（秒）
	TZOffset int64                `json:"tzOffset"` // 时区偏移（秒）
	Points   []trafficSeriesPoint `json:"points"`   // 全部系列聚合后的时间桶
	Series   []trafficSeries      `json:"series"`   // 按入站拆分（scope=total 时为空）
	Total    trafficSeriesPoint   `json:"total"`    // 区间总上行/下行
}

// HandleStatsTrafficSeries GET /api/stats/traffic-series 分时流量趋势。
func (a *API) HandleStatsTrafficSeries(c *gin.Context) {
	q, err := parseSeriesQuery(c)
	if err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	scope := strings.TrimSpace(c.Query("scope"))
	if scope == "" {
		scope = db.TrafficScopeTotal
	}
	if scope != db.TrafficScopeTotal && scope != db.TrafficScopeInbound {
		Fail(c, http.StatusBadRequest, "scope 仅支持 total 或 inbound")
		return
	}
	resp, err := a.trafficSeries(q, scope)
	if err != nil {
		Fail(c, http.StatusInternalServerError, "查询分时流量失败: "+err.Error())
		return
	}
	OK(c, resp)
}

// trafficSeries 查询并聚合一页分时流量。
func (a *API) trafficSeries(q seriesQuery, scope string) (trafficSeriesResp, error) {
	var rows []db.TrafficBucket
	if err := a.db.Where("scope = ? AND bucket_start >= ? AND bucket_start < ?", scope, q.From, q.To).
		Order("bucket_start").Find(&rows).Error; err != nil {
		return trafficSeriesResp{}, err
	}
	pointCount := int((q.To - q.From + q.Step - 1) / q.Step)
	all := make([]trafficSeriesPoint, 0, pointCount)
	bySeries := map[string][]trafficSeriesPoint{}
	for _, row := range rows {
		start := alignSeriesStart(row.BucketStart, q.Step, q.TZOffset)
		all = addTrafficPoint(all, start, row.UploadBytes, row.DownloadBytes)
		if scope == db.TrafficScopeInbound {
			bySeries[row.SeriesKey] = addTrafficPoint(bySeries[row.SeriesKey], start, row.UploadBytes, row.DownloadBytes)
		}
	}
	points, total := fillTrafficPoints(all, q, pointCount)
	resp := trafficSeriesResp{
		Scope: scope, From: q.From, To: q.To, Step: q.Step, TZOffset: q.TZOffset,
		Points: points, Series: []trafficSeries{}, Total: total,
	}
	if scope != db.TrafficScopeInbound {
		return resp, nil
	}
	var inbounds []db.Inbound
	if err := a.db.Order("id").Find(&inbounds).Error; err != nil {
		return trafficSeriesResp{}, err
	}
	resp.Series = make([]trafficSeries, 0, len(inbounds))
	for _, in := range inbounds {
		points, total := fillTrafficPoints(bySeries[in.Name], q, pointCount)
		resp.Series = append(resp.Series, trafficSeries{
			Key: in.Name, Up: total.Up, Down: total.Down, Points: points,
		})
	}
	return resp, nil
}

// addTrafficPoint 把一行增量并入对应时间桶（行已按桶聚合，窗口内多行只需累加）。
func addTrafficPoint(points []trafficSeriesPoint, start, up, down int64) []trafficSeriesPoint {
	for i := range points {
		if points[i].Start == start {
			points[i].Up += up
			points[i].Down += down
			return points
		}
	}
	return append(points, trafficSeriesPoint{Start: start, Up: up, Down: down})
}

// fillTrafficPoints 补齐区间内所有时间桶（无数据补零），并按起点排序。
func fillTrafficPoints(raw []trafficSeriesPoint, q seriesQuery, count int) ([]trafficSeriesPoint, trafficSeriesPoint) {
	byStart := make(map[int64]trafficSeriesPoint, len(raw))
	for _, p := range raw {
		byStart[p.Start] = p
	}
	points := make([]trafficSeriesPoint, 0, count)
	var total trafficSeriesPoint
	for start := q.From; start < q.To; start += q.Step {
		point := byStart[start]
		point.Start = start
		points = append(points, point)
		total.Up += point.Up
		total.Down += point.Down
	}
	return points, total
}

// inboundHealthPoint 入站连接健康度的单个时间桶。
type inboundHealthPoint struct {
	Start       int64 `json:"start"`       // 桶起点
	Connections int64 `json:"connections"` // 连接尝试数
	Errors      int64 `json:"errors"`      // 错误日志数
}

// inboundHealthSeries 单个入站的连接健康度。
type inboundHealthSeries struct {
	Inbound     string               `json:"inbound"`     // 入站名
	Connections int64                `json:"connections"` // 区间连接尝试数
	Errors      int64                `json:"errors"`      // 区间错误数
	ErrorRate   float64              `json:"errorRate"`   // 错误率（0-1，连接数为 0 时为 0）
	LastErrorAt *time.Time           `json:"lastErrorAt"` // 最近一次错误时间
	Points      []inboundHealthPoint `json:"points"`      // 按时间桶排列
}

// inboundHealthResp 入站连接健康度接口响应。
type inboundHealthResp struct {
	From     int64                 `json:"from"`     // 区间起点
	To       int64                 `json:"to"`       // 区间终点（不含）
	Step     int64                 `json:"step"`     // 桶宽（秒）
	TZOffset int64                 `json:"tzOffset"` // 时区偏移（秒）
	Series   []inboundHealthSeries `json:"series"`   // 每个当前入站一行
}

// HandleStatsInboundHealth GET /api/stats/inbound-health 入站连接错误率（非网络层丢包率）。
func (a *API) HandleStatsInboundHealth(c *gin.Context) {
	q, err := parseSeriesQuery(c)
	if err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	resp, err := a.inboundHealth(q)
	if err != nil {
		Fail(c, http.StatusInternalServerError, "查询入站健康度失败: "+err.Error())
		return
	}
	OK(c, resp)
}

// inboundHealth 查询并聚合入站连接事件：汇总包含当前所有入站，零错误也返回。
func (a *API) inboundHealth(q seriesQuery) (inboundHealthResp, error) {
	var events []db.InboundEventBucket
	if err := a.db.Where("bucket_start >= ? AND bucket_start < ?", q.From, q.To).
		Order("bucket_start").Find(&events).Error; err != nil {
		return inboundHealthResp{}, err
	}
	var inbounds []db.Inbound
	if err := a.db.Order("id").Find(&inbounds).Error; err != nil {
		return inboundHealthResp{}, err
	}
	pointCount := int((q.To - q.From + q.Step - 1) / q.Step)
	byInbound := make(map[string][]inboundHealthPoint, len(inbounds))
	lastError := make(map[string]time.Time, len(inbounds))
	for _, event := range events {
		start := alignSeriesStart(event.BucketStart, q.Step, q.TZOffset)
		list := byInbound[event.Inbound]
		merged := false
		for i := range list {
			if list[i].Start != start {
				continue
			}
			list[i].Connections += event.Connections
			list[i].Errors += event.Errors
			merged = true
			break
		}
		if !merged {
			list = append(list, inboundHealthPoint{
				Start: start, Connections: event.Connections, Errors: event.Errors,
			})
		}
		byInbound[event.Inbound] = list
		if event.LastErrorAt != nil && event.LastErrorAt.After(lastError[event.Inbound]) {
			lastError[event.Inbound] = *event.LastErrorAt
		}
	}
	resp := inboundHealthResp{
		From: q.From, To: q.To, Step: q.Step, TZOffset: q.TZOffset,
		Series: make([]inboundHealthSeries, 0, len(inbounds)),
	}
	for _, in := range inbounds {
		raw := byInbound[in.Name]
		byStart := make(map[int64]inboundHealthPoint, len(raw))
		for _, p := range raw {
			byStart[p.Start] = p
		}
		points := make([]inboundHealthPoint, 0, pointCount)
		var connections, errorCount int64
		for start := q.From; start < q.To; start += q.Step {
			point := byStart[start]
			point.Start = start
			points = append(points, point)
			connections += point.Connections
			errorCount += point.Errors
		}
		item := inboundHealthSeries{
			Inbound: in.Name, Connections: connections, Errors: errorCount, Points: points,
		}
		if connections > 0 {
			item.ErrorRate = float64(errorCount) / float64(connections)
		}
		if !lastError[in.Name].IsZero() {
			at := lastError[in.Name]
			item.LastErrorAt = &at
		}
		resp.Series = append(resp.Series, item)
	}
	return resp, nil
}
