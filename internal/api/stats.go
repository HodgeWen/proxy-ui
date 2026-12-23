package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"proxy-ui/internal/ai"
	"proxy-ui/internal/db"
)

// realtimeStatsResp 实时速率视图。
type realtimeStatsResp struct {
	Up   int64     `json:"up"`   // 上行速率（字节/秒）
	Down int64     `json:"down"` // 下行速率（字节/秒）
	At   time.Time `json:"at"`   // 采样时间
}

// HandleStatsRealtime GET /api/stats/realtime 实时速率概览
// （本机最近一次采集样本 + 各节点心跳上报速率，不直接触发内核请求）。
func (a *API) HandleStatsRealtime(c *gin.Context) {
	OK(c, a.realtimeStats())
}

// realtimeStats 汇总本机与全部节点的实时速率。
func (a *API) realtimeStats() realtimeStatsResp {
	var out realtimeStatsResp
	if a.local != nil {
		out.Up, out.Down = 0, 0
		rates, at := a.local.Rates()
		out.Up, out.Down, out.At = rates.Up, rates.Down, at
	}
	if a.hub != nil {
		for _, state := range a.hub.States() {
			out.Up += state.Rate.Up
			out.Down += state.Rate.Down
		}
	}
	if out.At.IsZero() {
		out.At = time.Now()
	}
	return out
}

// userTrafficNodeRow 订阅用户在当前绑定入站下的节点用量。
type userTrafficNodeRow struct {
	UserID        uint   `json:"userId"`        // 入站用户 ID
	NodeName      string `json:"nodeName"`      // 节点名（内核统计键）
	InboundName   string `json:"inboundName"`   // 入站名
	Protocol      string `json:"protocol"`      // 协议
	Enabled       bool   `json:"enabled"`       // 是否生效
	Suspended     bool   `json:"suspended"`     // 是否被系统暂停
	UploadBytes   int64  `json:"uploadBytes"`   // 本节点上行累计
	DownloadBytes int64  `json:"downloadBytes"` // 本节点下行累计
}

// userTrafficRow 按订阅用户聚合的累计流量视图；节点明细放在 Nodes 里供展开查看。
//
// 累计值唯一来源是 TokenTraffic（与订阅页 usedBytes 同口径），不再按用户名逐节点拼接，
// 取消勾选/重新勾选入站都不会让同名旧节点的流量串到新用户或让配额清零。
type userTrafficRow struct {
	TokenID           uint                 `json:"tokenId"`           // 订阅用户 ID
	Name              string               `json:"name"`              // 订阅用户名
	UploadBytes       int64                `json:"uploadBytes"`       // 累计上传
	DownloadBytes     int64                `json:"downloadBytes"`     // 累计下载
	TotalBytes        int64                `json:"totalBytes"`        // 累计合计
	TrafficLimitBytes int64                `json:"trafficLimitBytes"` // 流量配额（0 不限）
	ExpiresAt         *time.Time           `json:"expiresAt"`         // 到期时间（空为永久）
	Expired           bool                 `json:"expired"`           // 是否已到期
	Revoked           bool                 `json:"revoked"`           // 是否手动停用
	OverQuota         bool                 `json:"overQuota"`         // 是否超出配额
	NodeCount         int                  `json:"nodeCount"`         // 当前绑定节点数
	RemovedBytes      int64                `json:"removedBytes"`      // 已移除节点留下的历史流量（仅计入合计）
	Nodes             []userTrafficNodeRow `json:"nodes"`             // 当前节点明细
}

// HandleStatsUserTraffic GET /api/stats/user-traffic 按订阅用户聚合累计流量（含零流量用户）。
func (a *API) HandleStatsUserTraffic(c *gin.Context) {
	rows, err := a.trafficRows()
	if err != nil {
		Fail(c, http.StatusInternalServerError, "查询累计流量失败: "+err.Error())
		return
	}
	OK(c, rows)
}

// trafficRows 组装按订阅用户聚合的累计流量视图：一位订阅用户一行，节点明细用于展开。
func (a *API) trafficRows() ([]userTrafficRow, error) {
	var tokens []db.SubscriptionToken
	if err := a.db.Order("id").Find(&tokens).Error; err != nil {
		return nil, err
	}
	var totals []db.TokenTraffic
	if err := a.db.Find(&totals).Error; err != nil {
		return nil, err
	}
	totalByToken := make(map[uint]db.TokenTraffic, len(totals))
	for _, t := range totals {
		totalByToken[t.TokenID] = t
	}
	nodesByToken, err := a.tokenNodesByToken()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	rows := make([]userTrafficRow, 0, len(tokens))
	for _, token := range tokens {
		total := totalByToken[token.ID]
		nodes := nodesByToken[token.ID]
		nodeRows := make([]userTrafficNodeRow, 0, len(nodes))
		var nodeUp, nodeDown int64
		for _, node := range nodes {
			nodeUp += node.UploadBytes
			nodeDown += node.DownloadBytes
			nodeRows = append(nodeRows, userTrafficNodeRow{
				UserID: node.UserID, NodeName: node.Name,
				InboundName: node.InboundName, Protocol: node.Protocol,
				Enabled: node.Enabled, Suspended: node.Suspended,
				UploadBytes: node.UploadBytes, DownloadBytes: node.DownloadBytes,
			})
		}
		used := total.UploadBytes + total.DownloadBytes
		rows = append(rows, userTrafficRow{
			TokenID: token.ID, Name: token.Name,
			UploadBytes: total.UploadBytes, DownloadBytes: total.DownloadBytes, TotalBytes: used,
			TrafficLimitBytes: token.TrafficLimitBytes, ExpiresAt: token.ExpiresAt,
			Expired:      token.ExpiresAt != nil && now.After(*token.ExpiresAt),
			Revoked:      token.Revoked,
			OverQuota:    token.TrafficLimitBytes > 0 && used >= token.TrafficLimitBytes,
			NodeCount:    len(nodeRows),
			RemovedBytes: max(used-(nodeUp+nodeDown), 0),
			Nodes:        nodeRows,
		})
	}
	return rows, nil
}

// ---------- 统计 AI 工具 ----------

// registerStatsAITools 注册内核状态与流量统计相关的查询 AI 工具。
func (a *API) registerStatsAITools() {
	a.ai.Register(ai.Tool{
		Name:        "get_kernel_status",
		Defer:       true,
		Description: "查询 sing-box 内核运行状态（内置内核、是否运行、版本、运行时长，以及 pendingChanges 是否有已保存配置未生效而内核跑在回滚配置上）",
		Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
		Exec: func(_ context.Context, _ json.RawMessage) (any, error) {
			return a.kernelStatusOf(), nil
		},
	})
	a.ai.Register(ai.Tool{
		Name:        "get_kernel_logs",
		Defer:       true,
		Description: "查询内核最近日志",
		Parameters: toolParams(map[string]any{
			"limit": map[string]any{"type": "integer", "description": "返回的最近行数，缺省 100"},
		}),
		Exec: func(_ context.Context, args json.RawMessage) (any, error) {
			var arg struct {
				Limit int `json:"limit"`
			}
			if err := decodeToolArgs(args, &arg); err != nil {
				return nil, err
			}
			if arg.Limit <= 0 {
				arg.Limit = 100
			}
			return a.core.Logs(arg.Limit), nil
		},
	})
	a.ai.Register(ai.Tool{
		Name:        "get_realtime_stats",
		Defer:       true,
		Description: "查询实时流量速率：当前上行/下行速率（字节/秒）与采样时间",
		Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
		Exec: func(_ context.Context, _ json.RawMessage) (any, error) {
			return a.realtimeStats(), nil
		},
	})
	a.ai.Register(ai.Tool{
		Name:        "get_user_traffic",
		Defer:       true,
		Description: "查询按订阅用户聚合的持久化上下行累计流量（与订阅页 usedBytes 同口径，含零流量用户）；每行带当前节点明细与已移除节点的历史流量提示，面板重启不丢失",
		Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
		Exec: func(_ context.Context, _ json.RawMessage) (any, error) {
			return a.trafficRows()
		},
	})
}
