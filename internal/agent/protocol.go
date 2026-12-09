package agent

import (
	"proxy-ui/internal/singbox"
)

// Agent 接口前缀。
const Prefix = "/agent/v1"

// StatsRequest 心跳 + 回收增量请求；Ack 为主控已落库的最后一个批次序号。
type StatsRequest struct {
	Ack    uint64 `json:"ack"`              // 已确认批次序号
	BootID string `json:"bootId,omitempty"` // 主控记住的节点启动 ID；空表示主控刚重启
}

// StatsResponse 节点状态与待确认增量。
type StatsResponse struct {
	BootID     string                `json:"bootId"`     // 节点进程启动随机 ID
	Seq        uint64                `json:"seq"`        // 本批次序号（0 表示无待确认批次）
	Delta      singbox.Delta         `json:"delta"`      // 待确认增量
	Rate       singbox.TrafficSample `json:"rate"`       // 节点实时速率
	Status     singbox.Status        `json:"status"`     // 节点内核状态
	ConfigHash string                `json:"configHash"` // 节点当前运行配置哈希
	Version    string                `json:"version"`    // 节点面板版本
}

// ConfigResponse 配置应用结果。
type ConfigResponse struct {
	Hash string `json:"hash"` // 节点已运行配置的哈希
}

// UpdateRequest 更新节点到指定版本。
type UpdateRequest struct {
	Version string `json:"version"` // 目标版本 tag，空为最新稳定版
}
