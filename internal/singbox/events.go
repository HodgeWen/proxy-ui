package singbox

import (
	"regexp"
	"strings"
	"time"

	boxlog "github.com/sagernet/sing-box/log"
)

// inboundLogTagPattern 从内核日志的 tag 前缀中提取入站名：
//
//	... inbound/vless[hk] : ...
//	... inbound/hysteria2[us-1] : ...
//
// 入站名经面板清洗后只含字母/数字/._-，不会包含空格或方括号。
var inboundLogTagPattern = regexp.MustCompile(`inbound/[^\s\[]+\[([^\]\s]+)\]:`)

// inboundTagFromLog 解析日志行里的入站 tag。
func inboundTagFromLog(message string) (string, bool) {
	match := inboundLogTagPattern.FindStringSubmatch(message)
	if len(match) != 2 {
		return "", false
	}
	return match[1], true
}

// isInboundConnectionAttempt 判断日志是否为一次入站连接尝试（TCP 或 UDP 会话建立）。
//
// sing-box 各协议与公共 listener 都会输出同一模板：
//   - inbound connection from ...
//   - inbound packet connection from ...
//
// 只认 "from"：认证成功后的 "inbound connection to" 是目标流量日志，不是新连接。
func isInboundConnectionAttempt(message string) bool {
	return strings.Contains(message, "inbound connection from ") ||
		strings.Contains(message, "inbound packet connection from ")
}

// observeLog 内核日志观察回调：按入站累计连接尝试与错误日志。
//
// 这不是网络层丢包率：TLS 握手失败、认证失败、异常断开、公网端口扫描都会产生错误日志，
// 因此它反映的是「连接健康度」。回调只做内存累加，落库与流量桶共用同一个 flush 事务。
func (s *StatsMonitor) observeLog(level boxlog.Level, message string) {
	inbound, ok := inboundTagFromLog(message)
	if !ok {
		return
	}
	connection := isInboundConnectionAttempt(message)
	failed := level <= boxlog.LevelError
	if !connection && !failed {
		return
	}
	now := time.Now()
	key := inboundEventKey{Inbound: inbound, Start: bucketStartOf(now)}
	s.mu.Lock()
	defer s.mu.Unlock()
	delta := s.pendingEvents[key]
	if connection {
		delta.Connections++
	}
	if failed {
		delta.Errors++
		delta.LastErrorAt = now
	}
	s.pendingEvents[key] = delta
}
