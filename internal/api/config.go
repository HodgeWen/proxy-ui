package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
)

// buildKernelConfig 生成某台服务器的完整内核配置：入站按 server_id 过滤，出站/规则/DNS 全局共用。
// serverID=0 为本机；远程服务器的证书按内联 PEM 下发。
func (a *API) buildKernelConfig(serverID uint) (singbox.Config, error) {
	var inbounds []db.Inbound
	if err := a.db.Where("enabled = ? AND server_id = ?", true, serverID).Order("id").Find(&inbounds).Error; err != nil {
		return singbox.Config{}, fmt.Errorf("查询入站失败: %w", err)
	}
	var users []db.InboundUser
	if err := a.db.Where("enabled = ? AND suspended = ?", true, false).Order("id").Find(&users).Error; err != nil {
		return singbox.Config{}, fmt.Errorf("查询入站用户失败: %w", err)
	}
	usersByInbound := make(map[uint][]db.InboundUser, len(inbounds))
	for _, u := range users {
		usersByInbound[u.InboundID] = append(usersByInbound[u.InboundID], u)
	}
	resolver := a.certResolver(serverID)
	inEntries := make([]singbox.InboundEntry, 0, len(inbounds))
	for _, in := range inbounds {
		boundUsers := usersByInbound[in.ID]
		if len(boundUsers) == 0 {
			continue // 无启用用户的入站无法启动，跳过
		}
		entries := make([]singbox.InboundUserEntry, 0, len(boundUsers))
		for _, u := range boundUsers {
			cred, err := singbox.ParseCredential(in.Protocol, u.Credential)
			if err != nil {
				return singbox.Config{}, fmt.Errorf("用户 %s 凭据不合法: %w", u.Name, err)
			}
			entries = append(entries, singbox.InboundUserEntry{Name: u.Name, Credential: cred})
		}
		inEntries = append(inEntries, singbox.InboundEntry{
			Tag: in.Name, Protocol: in.Protocol, Listen: in.Listen, Port: in.ListenPort,
			Config: in.Config, Users: entries, Cert: resolver,
		})
	}
	if len(inEntries) == 0 {
		// 暂无可用入站：以最小配置运行，让面板与统计链路可用而不报错
		return singbox.MinConfig(), nil
	}
	var outbounds []db.Outbound
	if err := a.db.Where("enabled = ?", true).Order("id").Find(&outbounds).Error; err != nil {
		return singbox.Config{}, fmt.Errorf("查询出站失败: %w", err)
	}
	outEntries := make([]singbox.OutboundEntry, 0, len(outbounds))
	for _, ob := range outbounds {
		outEntries = append(outEntries, singbox.OutboundEntry{Tag: ob.Name, Type: ob.Type, Config: ob.Config})
	}
	routing, err := a.buildRouting()
	if err != nil {
		return singbox.Config{}, err
	}
	dns, err := a.buildDNS()
	if err != nil {
		return singbox.Config{}, err
	}
	return singbox.BuildConfig(inEntries, outEntries, routing, dns)
}

// buildRouting 聚合启用中的规则（解析规则集引用）与兜底出站。
//
// 策略组只服务客户端订阅：它的成员是订阅用户的节点，服务端内核没有这些出站。规则/兜底
// 指向策略组时统一改走 direct，避免把客户端分组语义带进服务端配置。
func (a *API) buildRouting() (*singbox.Routing, error) {
	var rules []db.Rule
	if err := a.db.Where("enabled = ?", true).Order("`order`").Find(&rules).Error; err != nil {
		return nil, fmt.Errorf("查询规则失败: %w", err)
	}
	groupTags, err := a.enabledGroupTags()
	if err != nil {
		return nil, err
	}
	routing := &singbox.Routing{}
	sources := map[uint]*singbox.RuleSetSource{}
	for _, r := range rules {
		outbound := r.Outbound
		if groupTags[outbound] {
			outbound = db.OutboundTypeDirect
		}
		entry := singbox.RuleEntry{
			MatchType: r.MatchType, MatchMethod: r.MatchMethod, Value: r.Value, Outbound: outbound,
			FromPolicyGroup: groupTags[r.Outbound],
		}
		if r.MatchType == db.RuleMatchRuleSet {
			src, ok := sources[r.RuleSetID]
			if !ok {
				resolved, err := a.ruleSetSourceOf(r.RuleSetID)
				if err != nil {
					return nil, fmt.Errorf("规则引用异常: %w", err)
				}
				src = resolved
				sources[r.RuleSetID] = src
			}
			entry.RuleSet = src
		}
		routing.Rules = append(routing.Rules, entry)
	}
	routing.Final = a.getSetting(db.SettingRouteFinal)
	if groupTags[routing.Final] {
		routing.Final = db.OutboundTypeDirect
	}
	return routing, nil
}

// enabledGroupTags 返回启用中的策略组 tag 集合（策略组只服务客户端，服务端引用据此改写）。
func (a *API) enabledGroupTags() (map[string]bool, error) {
	var groups []db.PolicyGroup
	if err := a.db.Where("enabled = ?", true).Select("name").Find(&groups).Error; err != nil {
		return nil, fmt.Errorf("查询策略组失败: %w", err)
	}
	tags := make(map[string]bool, len(groups))
	for _, g := range groups {
		tags[g.Name] = true
	}
	return tags, nil
}

// readDNS 读取面板保存的原始 DNS 配置（未设置时返回默认国内外分流配置，保留策略组 detour 供设置页与体检回显）。
func (a *API) readDNS() (*singbox.DNSConfig, error) {
	raw := a.getSetting(db.SettingDNS)
	if raw == "" {
		return singbox.DefaultDNSConfig(), nil
	}
	var cfg singbox.DNSConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return nil, fmt.Errorf("DNS 配置不合法: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// buildDNS 构建服务端内核使用的 DNS 配置：策略组只服务客户端，服务端把指向策略组的 detour 改写为 direct。
func (a *API) buildDNS() (*singbox.DNSConfig, error) {
	cfg, err := a.readDNS()
	if err != nil {
		return nil, err
	}
	groupTags, err := a.enabledGroupTags()
	if err != nil {
		return nil, err
	}
	for i := range cfg.Servers {
		if groupTags[cfg.Servers[i].Detour] {
			cfg.Servers[i].FromPolicyGroup = true
			cfg.Servers[i].Detour = db.OutboundTypeDirect
		}
	}
	return cfg, nil
}

// certResolver 按目标服务器返回证书解析器：本机给路径，远程读取 certs/ 下的文件返回内联 PEM。
// 远程入站引用 path 模式（主控本机路径）的证书没有意义，直接报错让用户在入站 TLS 里填节点本地路径。
func (a *API) certResolver(serverID uint) singbox.CertResolver {
	return func(certID uint) (singbox.CertMaterial, error) {
		var cert db.Certificate
		if err := a.db.First(&cert, certID).Error; err != nil {
			return singbox.CertMaterial{}, fmt.Errorf("证书 %d 不存在", certID)
		}
		if serverID == 0 {
			certPath, keyPath, err := a.resolveCertPaths(certID)
			if err != nil {
				return singbox.CertMaterial{}, err
			}
			return singbox.CertMaterial{CertPath: certPath, KeyPath: keyPath}, nil
		}
		if cert.Mode == singbox.CertModePath {
			return singbox.CertMaterial{}, fmt.Errorf("证书 %s 为路径引用（主控本机路径），远程服务器入站不能使用；请在入站 TLS 中直接填写节点上的证书路径", cert.Name)
		}
		certPath, keyPath := a.certPaths(cert)
		if certPath == "" || keyPath == "" {
			return singbox.CertMaterial{}, fmt.Errorf("证书 %s 未配置路径", cert.Name)
		}
		certPEM, err := os.ReadFile(certPath)
		if err != nil {
			return singbox.CertMaterial{}, fmt.Errorf("读取证书 %s 失败: %w", cert.Name, err)
		}
		keyPEM, err := os.ReadFile(keyPath)
		if err != nil {
			return singbox.CertMaterial{}, fmt.Errorf("读取私钥 %s 失败: %w", cert.Name, err)
		}
		return singbox.CertMaterial{CertPEM: string(certPEM), KeyPEM: string(keyPEM)}, nil
	}
}

// resolveCertPaths 把面板存储证书 ID 解析为证书/私钥绝对路径（含存在性校验）。
// 必须返回绝对路径：sing-box 对配置内的相对路径按其工作目录解析，相对路径会指错位置。
func (a *API) resolveCertPaths(certID uint) (string, string, error) {
	var cert db.Certificate
	if err := a.db.First(&cert, certID).Error; err != nil {
		return "", "", fmt.Errorf("证书 %d 不存在", certID)
	}
	rawCert, rawKey := a.certPaths(cert)
	if rawCert == "" || rawKey == "" {
		return "", "", fmt.Errorf("证书 %s 未配置路径", cert.Name)
	}
	certPath, err := filepath.Abs(rawCert)
	if err != nil {
		return "", "", fmt.Errorf("解析证书路径失败: %w", err)
	}
	keyPath, err := filepath.Abs(rawKey)
	if err != nil {
		return "", "", fmt.Errorf("解析私钥路径失败: %w", err)
	}
	for _, p := range []string{certPath, keyPath} {
		if _, err := os.Stat(p); err != nil {
			return "", "", fmt.Errorf("证书 %s 的文件不存在: %s", cert.Name, p)
		}
	}
	return certPath, keyPath, nil
}
