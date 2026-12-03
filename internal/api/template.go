package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"proxy-ui/internal/ai"
	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
)

var errTemplateNotFound = errors.New("模板不存在")

// ruleTemplateApplyResp 应用规则模板响应。
type ruleTemplateApplyResp struct {
	Template string `json:"template"` // 模板 ID
	Rules    int    `json:"rules"`    // 生成的规则数
	Groups   int    `json:"groups"`   // 生成的策略组数
	Final    string `json:"final"`    // 兜底出站
}

// ruleTemplate 预设规则模板定义。
type ruleTemplate struct {
	ID          string `json:"id"`          // 模板 ID
	Name        string `json:"name"`        // 名称
	Description string `json:"description"` // 说明
}

// templateGroupName 模板生成的策略组名（供路由规则与兜底出站引用）。
const templateGroupName = "proxy"

// ruleTemplates 预设模板列表；proxy 组成员取全部启用自定义出站（无则兜底 direct）。
var ruleTemplates = []ruleTemplate{
	{ID: "cn-direct-adblock", Name: "国内直连 + 海外代理 + 广告拦截",
		Description: "anti-AD 拦截广告，国内域名与 IP 直连，海外常见域名与其余兜底流量走「proxy」策略组（自动选择）"},
	{ID: "global-proxy-adblock", Name: "全局代理 + 广告拦截",
		Description: "anti-AD 拦截广告，其余全部流量走「proxy」策略组（自动选择）"},
	{ID: "direct-adblock", Name: "全局直连 + 广告拦截",
		Description: "anti-AD 拦截广告，其余全部流量直连"},
}

// HandleRuleTemplates GET /api/rule-templates 预设模板列表。
func (a *API) HandleRuleTemplates(c *gin.Context) {
	OK(c, ruleTemplates)
}

// HandleRuleTemplateApply POST /api/rule-templates/:id/apply 一键应用模板：
// 覆盖现有全部规则与策略组并设置兜底出站（前端应用前确认）。
func (a *API) HandleRuleTemplateApply(c *gin.Context) {
	res, err := a.applyRuleTemplate(c.Param("id"))
	if err != nil {
		if errors.Is(err, errTemplateNotFound) {
			Fail(c, http.StatusNotFound, err.Error())
			return
		}
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	a.applyThenOK(c, res)
}

// applyRuleTemplate 一键应用预设规则模板（覆盖全部规则、策略组并设置兜底出站）。
func (a *API) applyRuleTemplate(id string) (ruleTemplateApplyResp, error) {
	var tpl *ruleTemplate
	for i := range ruleTemplates {
		if ruleTemplates[i].ID == id {
			tpl = &ruleTemplates[i]
			break
		}
	}
	if tpl == nil {
		return ruleTemplateApplyResp{}, errTemplateNotFound
	}
	if err := a.EnsureBuiltinRuleSets(); err != nil {
		return ruleTemplateApplyResp{}, fmt.Errorf("初始化内置规则集失败: %w", err)
	}
	// 模板引用的规则集按名称解析为 ID
	setIDs, err := a.ruleSetIDsByName(singbox.AntiADTag, singbox.GeoCNTag, singbox.GeoNotCNTag, singbox.GeoIPCNTag)
	if err != nil {
		return ruleTemplateApplyResp{}, fmt.Errorf("查询规则集失败: %w", err)
	}
	members := a.proxyMembers()
	var rules []db.Rule
	var groups []db.PolicyGroup
	switch tpl.ID {
	case "cn-direct-adblock", "global-proxy-adblock":
		groups = append(groups, db.PolicyGroup{
			Name: templateGroupName, Mode: singbox.GroupModeAuto, Members: marshalMembers(members), Enabled: true,
		})
		rules = append(rules, db.Rule{
			MatchType: db.RuleMatchRuleSet, RuleSetID: setIDs[singbox.AntiADTag],
			Outbound: singbox.OutboundBlock, Enabled: true,
		})
		if tpl.ID == "cn-direct-adblock" {
			// 海外常见域名排在 geoip-cn 之前：域名阶段直接命中代理，避免落到 geoip-cn 触发多余的本地 DNS 解析
			rules = append(rules,
				db.Rule{MatchType: db.RuleMatchRuleSet, RuleSetID: setIDs[singbox.GeoCNTag],
					Outbound: "direct", Enabled: true},
				db.Rule{MatchType: db.RuleMatchRuleSet, RuleSetID: setIDs[singbox.GeoNotCNTag],
					Outbound: templateGroupName, Enabled: true},
				db.Rule{MatchType: db.RuleMatchRuleSet, RuleSetID: setIDs[singbox.GeoIPCNTag],
					Outbound: "direct", Enabled: true},
			)
		}
	case "direct-adblock":
		rules = append(rules, db.Rule{
			MatchType: db.RuleMatchRuleSet, RuleSetID: setIDs[singbox.AntiADTag],
			Outbound: singbox.OutboundBlock, Enabled: true,
		})
	}
	final := "direct"
	if len(groups) > 0 {
		final = groups[0].Name
	}

	err = a.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("1 = 1").Delete(&db.Rule{}).Error; err != nil {
			return err
		}
		if err := tx.Where("1 = 1").Delete(&db.PolicyGroup{}).Error; err != nil {
			return err
		}
		for i := range rules {
			rules[i].Order = i + 1
			if err := tx.Create(&rules[i]).Error; err != nil {
				return err
			}
		}
		for i := range groups {
			// 走同一套校验：模板也会写出策略组，不能绕过成员/同名规则（例如已存在名为 proxy 的
			// 自定义出站时，模板组会与它同名并引用自身，整份配置再也起不来）
			if err := a.applyGroupReq(tx, &groups[i], groupReq{
				Name: groups[i].Name, Mode: groups[i].Mode, Members: groupEntryOf(groups[i]).Members,
			}, 0); err != nil {
				return fmt.Errorf("模板策略组不合法: %w", err)
			}
			if err := tx.Create(&groups[i]).Error; err != nil {
				return err
			}
		}
		return tx.Save(&db.Setting{Key: db.SettingRouteFinal, Value: final}).Error
	})
	if err != nil {
		return ruleTemplateApplyResp{}, fmt.Errorf("应用模板失败: %w", err)
	}
	return ruleTemplateApplyResp{Template: tpl.ID, Rules: len(rules), Groups: len(groups), Final: final}, nil
}

// ruleSetIDsByName 按名称批量查规则集 ID。
func (a *API) ruleSetIDsByName(names ...string) (map[string]uint, error) {
	var sets []db.RuleSet
	if err := a.db.Where("name IN ?", names).Find(&sets).Error; err != nil {
		return nil, err
	}
	ids := make(map[string]uint, len(sets))
	for _, s := range sets {
		ids[s.Name] = s.ID
	}
	for _, name := range names {
		if ids[name] == 0 {
			return nil, gorm.ErrRecordNotFound
		}
	}
	return ids, nil
}

// proxyMembers 收集启用中的自定义出站 tag 作为策略组成员；没有自定义出站时以 direct 兜底。
//
// 这里的成员是「服务端出站 tag」：内核要求策略组至少有一个成员，而没有自定义出站时
// direct 就是服务端唯一的出口，所以写 direct 是服务端配置的正确表达，不是占位垃圾数据。
// 客户端订阅里没有这些自定义出站，成员会按该订阅用户的实际节点重算（见 subscription.Assemble）。
//
// 排除名为 proxy 的出站：模板生成的策略组也叫 proxy，同 tag 会出现「组引用自身」与
// 「组与出站同名」，整份配置直接起不来。
func (a *API) proxyMembers() []string {
	var outbounds []db.Outbound
	a.db.Where("enabled = ? AND type <> ? AND name <> ?", true, db.OutboundTypeDirect, templateGroupName).
		Order("id").Find(&outbounds)
	members := make([]string, 0, len(outbounds))
	for _, ob := range outbounds {
		members = append(members, ob.Name)
	}
	if len(members) == 0 {
		members = []string{"direct"}
	}
	return members
}

// ---------- 预设模板 AI 工具 ----------

// registerTemplateAITools 注册预设路由模板相关的查询与覆盖应用 AI 工具。
func (a *API) registerTemplateAITools() {
	a.ai.Register(ai.Tool{
		Name:        "list_rule_templates",
		Description: "列出面板内置的预设路由规则模板（cn-direct-adblock / global-proxy-adblock / direct-adblock）",
		Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
		Exec: func(_ context.Context, _ json.RawMessage) (any, error) {
			return ruleTemplates, nil
		},
	})
	a.registerModify(ai.Tool{
		Name: "apply_rule_template",
		Description: "一键应用预设路由规则模板。警告：会覆盖现有全部路由规则与策略组，并重置兜底出站！" +
			"注意如果面板中已存在名为 proxy 的自定义出站，模板生成同名策略组会失败",
		Parameters: toolParams(map[string]any{
			"id": toolProp("string", "预设模板 ID", "cn-direct-adblock", "global-proxy-adblock", "direct-adblock"),
		}, "id"),
		NeedsConfirm: true,
		Exec: func(_ context.Context, args json.RawMessage) (any, error) {
			var arg struct {
				ID string `json:"id"`
			}
			if err := decodeToolArgs(args, &arg); err != nil {
				return nil, err
			}
			return a.applyRuleTemplate(arg.ID)
		},
	})
}
