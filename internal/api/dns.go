package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"

	"proxy-ui/internal/ai"
	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
)

// dnsView DNS 设置视图：当前配置 + 可选类型/策略/预设（前端下拉与预设卡直接消费）。
type dnsView struct {
	Config  singbox.DNSConfig   `json:"config"`     // 当前生效的 DNS 配置
	Types   []string            `json:"types"`      // 支持的服务器类型
	Strats  []string            `json:"strategies"` // 支持的域名解析策略
	Presets []singbox.DNSPreset `json:"presets"`    // 内置预设
}

// HandleDNSGet GET /api/dns DNS 设置（未设置返回默认国内外分流配置）。
func (a *API) HandleDNSGet(c *gin.Context) {
	cfg, err := a.buildDNS()
	if err != nil {
		Fail(c, http.StatusInternalServerError, "读取 DNS 配置失败: "+err.Error())
		return
	}
	OK(c, dnsView{
		Config: *cfg, Types: singbox.SupportedDNSTypes,
		Strats: singbox.SupportedDNSStrategies, Presets: singbox.DNSPresets,
	})
}

// HandleDNSSet PUT /api/dns 保存 DNS 配置（校验后落库并热应用内核）。
func (a *API) HandleDNSSet(c *gin.Context) {
	var cfg singbox.DNSConfig
	if err := c.ShouldBindJSON(&cfg); err != nil {
		Fail(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if err := cfg.Validate(); err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		Fail(c, http.StatusInternalServerError, "序列化 DNS 配置失败: "+err.Error())
		return
	}
	if err := a.setSetting(db.SettingDNS, string(raw)); err != nil {
		Fail(c, http.StatusInternalServerError, "保存 DNS 配置失败: "+err.Error())
		return
	}
	a.applyThenOK(c, cfg)
}

// ---------- DNS AI 工具 ----------

// registerDNSAITools 注册 DNS 配置相关的查询与写操作 AI 工具。
func (a *API) registerDNSAITools() {
	a.ai.Register(ai.Tool{
		Name:        "get_dns_config",
		Description: "查询面板 DNS 配置（与设置页一致：含当前 config、支持的服务器类型 types、解析策略 strategies 及内置预设 presets）",
		Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
		Exec: func(_ context.Context, _ json.RawMessage) (any, error) {
			cfg, err := a.buildDNS()
			if err != nil {
				return nil, err
			}
			return dnsView{
				Config: *cfg, Types: singbox.SupportedDNSTypes,
				Strats: singbox.SupportedDNSStrategies, Presets: singbox.DNSPresets,
			}, nil
		},
	})
	a.registerModify(ai.Tool{
		Name: "set_dns_config",
		Description: "保存面板 DNS 配置（双端生效：同时写入服务端 sing-box 与下发给客户端订阅；local 类型不填地址端口；" +
			"可先调用 get_dns_config 查看内置预设 presets 后微调保存），保存后内核立即按新配置重建",
		Parameters: toolParams(map[string]any{
			"enabled":  toolProp("boolean", "是否启用自定义 DNS"),
			"strategy": toolProp("string", "默认域名解析策略（空串表示不指定；ipv4_only 可实现裸 IPv6 连入 + 纯 IPv4 出站）", append([]string{""}, singbox.SupportedDNSStrategies...)...),
			"servers": map[string]any{
				"type":        "array",
				"description": "DNS 服务器列表（启用 DNS 时至少一条，tag 唯一且非空）",
				"items": toolParams(map[string]any{
					"tag":        toolProp("string", "服务器 tag（规则与 final 引用）"),
					"type":       toolProp("string", "服务器类型（local 为系统本地解析）", singbox.SupportedDNSTypes...),
					"server":     toolProp("string", "服务器地址（local 类型留空）"),
					"serverPort": toolProp("integer", "端口（留空按类型默认 53/853/443）"),
					"path":       toolProp("string", "DoH/DoH3 路径（默认 /dns-query）"),
					"detour":     toolProp("string", "经由此出站 tag 发起查询（留空直连）"),
				}, "tag", "type"),
			},
			"rules": map[string]any{
				"type":        "array",
				"description": "按域名分流规则（自上而下匹配，多个值英文逗号分隔）",
				"items": toolParams(map[string]any{
					"domain":        toolProp("string", "精确域名（逗号分隔）"),
					"domainSuffix":  toolProp("string", "域名后缀（逗号分隔）"),
					"domainKeyword": toolProp("string", "域名关键字（逗号分隔）"),
					"server":        toolProp("string", "目标 DNS 服务器 tag"),
				}, "server"),
			},
			"final": toolProp("string", "默认 DNS 服务器 tag（留空取 servers 首项）"),
		}),
		Exec: func(_ context.Context, args json.RawMessage) (any, error) {
			var cfg singbox.DNSConfig
			if err := decodeToolArgs(args, &cfg); err != nil {
				return nil, err
			}
			if err := cfg.Validate(); err != nil {
				return nil, err
			}
			raw, err := json.Marshal(cfg)
			if err != nil {
				return nil, err
			}
			if err := a.setSetting(db.SettingDNS, string(raw)); err != nil {
				return nil, err
			}
			return cfg, nil
		},
	})
}
