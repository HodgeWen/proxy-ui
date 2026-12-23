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

// defaultGroupName 默认内置策略组名（供海外规则与兜底出站引用）。
const defaultGroupName = "proxy"

// defaultRuleSpec 默认内置路由规则规格。
type defaultRuleSpec struct {
	Key      string
	RuleSet  string
	Outbound string
}

// defaultRuleSpecs 默认内置分流规则（国内直连 + 海外代理 + 广告拦截）。
// 海外常见域名排在 geoip-cn 之前：域名阶段直接命中代理，避免落到 geoip-cn 触发多余的本地 DNS 解析。
var defaultRuleSpecs = []defaultRuleSpec{
	{Key: "default-anti-ad", RuleSet: singbox.AntiADTag, Outbound: singbox.OutboundBlock},
	{Key: "default-geosite-cn", RuleSet: singbox.GeoCNTag, Outbound: db.OutboundTypeDirect},
	{Key: "default-geosite-not-cn", RuleSet: singbox.GeoNotCNTag, Outbound: defaultGroupName},
	{Key: "default-geoip-cn", RuleSet: singbox.GeoIPCNTag, Outbound: db.OutboundTypeDirect},
}

// defaultRoutingResetResp 重置默认路由配置响应。
type defaultRoutingResetResp struct {
	Rules    int    `json:"rules"`    // 恢复的默认规则数
	RuleSets int    `json:"ruleSets"` // 恢复的内置规则集数
	Groups   int    `json:"groups"`   // 恢复的默认策略组数
	Final    string `json:"final"`    // 兜底出站
}

// EnsureDefaultRouting 启动时幂等补齐内置规则集、默认路由规则、默认策略组及兜底出站。
// 已存在（含用户编辑过的）默认规则与兜底设置不会被覆盖。
func (a *API) EnsureDefaultRouting() error {
	if err := a.EnsureBuiltinRuleSets(); err != nil {
		return fmt.Errorf("初始化内置规则集失败: %w", err)
	}
	setIDs, err := a.ruleSetIDsByName(singbox.AntiADTag, singbox.GeoCNTag, singbox.GeoNotCNTag, singbox.GeoIPCNTag)
	if err != nil {
		return fmt.Errorf("查询内置规则集失败: %w", err)
	}

	return a.db.Transaction(func(tx *gorm.DB) error {
		var existing []db.Rule
		if err := tx.Order("`order`, id").Find(&existing).Error; err != nil {
			return err
		}
		byKey := make(map[string]db.Rule, len(existing))
		untaggedBySet := make(map[uint]db.Rule)
		maxOrder := 0
		for _, r := range existing {
			if r.Order > maxOrder {
				maxOrder = r.Order
			}
			if r.BuiltinKey != "" {
				byKey[r.BuiltinKey] = r
			} else if r.MatchType == db.RuleMatchRuleSet && r.RuleSetID > 0 {
				if _, ok := untaggedBySet[r.RuleSetID]; !ok {
					untaggedBySet[r.RuleSetID] = r
				}
			}
		}

		var missing []defaultRuleSpec
		for _, spec := range defaultRuleSpecs {
			if _, ok := byKey[spec.Key]; ok {
				continue
			}
			setID := setIDs[spec.RuleSet]
			if legacy, ok := untaggedBySet[setID]; ok {
				if err := tx.Model(&db.Rule{}).Where("id = ?", legacy.ID).
					Update("builtin_key", spec.Key).Error; err != nil {
					return err
				}
				continue
			}
			missing = append(missing, spec)
		}

		proxyUsable := a.ensureDefaultProxyGroup(tx)
		if len(missing) > 0 {
			for _, spec := range missing {
				maxOrder++
				outbound := spec.Outbound
				if outbound == defaultGroupName && !proxyUsable {
					outbound = db.OutboundTypeDirect
				}
				rule := db.Rule{
					MatchType:  db.RuleMatchRuleSet,
					RuleSetID:  setIDs[spec.RuleSet],
					BuiltinKey: spec.Key,
					Outbound:   outbound,
					Order:      maxOrder,
					Enabled:    true,
				}
				if err := tx.Create(&rule).Error; err != nil {
					return err
				}
			}
		}

		// 仅在从未写过兜底出站记录时初始化默认值，保留用户刻意存为空串（内核默认）的设置
		var finalCount int64
		if err := tx.Model(&db.Setting{}).Where("key = ?", db.SettingRouteFinal).Count(&finalCount).Error; err != nil {
			return err
		}
		if finalCount == 0 {
			finalVal := db.OutboundTypeDirect
			if proxyUsable {
				finalVal = defaultGroupName
			}
			if err := tx.Save(&db.Setting{Key: db.SettingRouteFinal, Value: finalVal}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// ensureDefaultProxyGroup 确保默认 proxy 策略组可用（或存在同名启用出站）；
// 返回 proxy tag 是否可用于默认规则与兜底出站。
func (a *API) ensureDefaultProxyGroup(tx *gorm.DB) bool {
	var group db.PolicyGroup
	if err := tx.Where("name = ?", defaultGroupName).First(&group).Error; err == nil {
		return group.Enabled
	}
	var ob db.Outbound
	if err := tx.Where("name = ?", defaultGroupName).First(&ob).Error; err == nil {
		return ob.Enabled
	}
	var inCount int64
	tx.Model(&db.Inbound{}).Where("name = ?", defaultGroupName).Count(&inCount)
	if inCount > 0 {
		return false
	}
	group = db.PolicyGroup{
		Name:    defaultGroupName,
		Mode:    singbox.GroupModeAuto,
		Members: "[]",
		Enabled: true,
	}
	return tx.Create(&group).Error == nil
}

// HandleRulesResetDefault POST /api/rules/reset-default 重置内置默认规则、内置规则集、
// 默认 proxy 策略组与兜底出站；保留用户自行新增的规则、自定义规则集与其它策略组。
func (a *API) HandleRulesResetDefault(c *gin.Context) {
	res, err := a.resetDefaultRouting()
	if err != nil {
		failStatusErr(c, err)
		return
	}
	a.applyThenOK(c, res)
}

// resetDefaultRouting 在单事务内恢复默认路由配置，不清除用户自定义的规则、规则集与其它策略组。
func (a *API) resetDefaultRouting() (defaultRoutingResetResp, error) {
	var resp defaultRoutingResetResp
	err := a.db.Transaction(func(tx *gorm.DB) error {
		// 1. 恢复内置规则集与默认内容项（自定义规则集与内容项不动）
		setIDs, err := a.resetBuiltinRuleSetsTx(tx)
		if err != nil {
			return &statusErr{http.StatusInternalServerError, "恢复内置规则集失败: " + err.Error()}
		}

		// 2. 恢复默认 proxy 策略组（其它策略组不动）
		if err := a.resetDefaultProxyGroupTx(tx); err != nil {
			return &statusErr{http.StatusBadRequest, "恢复默认策略组失败: " + err.Error()}
		}

		// 3. 恢复 4 条默认规则（Order=1..4），保留并顺延自定义规则（Order=5..N）
		if err := a.resetDefaultRulesTx(tx, setIDs); err != nil {
			return &statusErr{http.StatusInternalServerError, "恢复默认路由规则失败: " + err.Error()}
		}

		// 4. 恢复兜底出站
		if err := tx.Save(&db.Setting{Key: db.SettingRouteFinal, Value: defaultGroupName}).Error; err != nil {
			return &statusErr{http.StatusInternalServerError, "恢复兜底出站失败: " + err.Error()}
		}

		resp = defaultRoutingResetResp{
			Rules:    len(defaultRuleSpecs),
			RuleSets: len(singbox.BuiltinRuleSets),
			Groups:   1,
			Final:    defaultGroupName,
		}
		return nil
	})
	return resp, err
}

func (a *API) resetBuiltinRuleSetsTx(tx *gorm.DB) (map[string]uint, error) {
	setIDs := make(map[string]uint, len(singbox.BuiltinRuleSets))
	for _, def := range singbox.BuiltinRuleSets {
		mihomoURL, behavior, _ := singbox.BuiltinMihomoSource(def.Name)
		var set db.RuleSet
		err := tx.Where("name = ?", def.Name).First(&set).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			set = db.RuleSet{Name: def.Name, Description: def.Description, Builtin: true}
			if err := tx.Create(&set).Error; err != nil {
				return nil, err
			}
		} else if err != nil {
			return nil, err
		} else {
			if err := tx.Model(&set).Updates(map[string]any{
				"description": def.Description,
				"builtin":     true,
			}).Error; err != nil {
				return nil, err
			}
		}

		if err := tx.Model(&db.RuleSetItem{}).Where("rule_set_id = ?", set.ID).
			Update("enabled", false).Error; err != nil {
			return nil, err
		}
		var item db.RuleSetItem
		itemErr := tx.Where("rule_set_id = ? AND builtin = ?", set.ID, true).First(&item).Error
		if errors.Is(itemErr, gorm.ErrRecordNotFound) {
			itemErr = tx.Where("rule_set_id = ? AND remark = ?", set.ID, builtinDefaultItemRemark).First(&item).Error
		}
		if errors.Is(itemErr, gorm.ErrRecordNotFound) {
			item = db.RuleSetItem{
				RuleSetID: set.ID, Remark: builtinDefaultItemRemark, SingBoxURL: def.SingBoxURL,
				MihomoURL: mihomoURL, MihomoBehavior: behavior, Enabled: true, Builtin: true,
			}
			if err := tx.Create(&item).Error; err != nil {
				return nil, err
			}
		} else if itemErr != nil {
			return nil, itemErr
		} else {
			item.Remark = builtinDefaultItemRemark
			item.SingBoxURL = def.SingBoxURL
			item.MihomoURL = mihomoURL
			item.MihomoBehavior = behavior
			item.Enabled = true
			item.Builtin = true
			if err := tx.Save(&item).Error; err != nil {
				return nil, err
			}
		}
		setIDs[def.Name] = set.ID
	}
	return setIDs, nil
}

func (a *API) resetDefaultProxyGroupTx(tx *gorm.DB) error {
	var group db.PolicyGroup
	err := tx.Where("name = ?", defaultGroupName).First(&group).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	enabled := true
	req := groupReq{
		Name:    defaultGroupName,
		Mode:    singbox.GroupModeAuto,
		Members: []string{},
		Enabled: &enabled,
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		group = db.PolicyGroup{Enabled: true}
		if err := a.applyGroupReq(tx, &group, req, 0); err != nil {
			return err
		}
		return tx.Create(&group).Error
	}
	if err := a.applyGroupReq(tx, &group, req, group.ID); err != nil {
		return err
	}
	return tx.Save(&group).Error
}

func (a *API) resetDefaultRulesTx(tx *gorm.DB, setIDs map[string]uint) error {
	handledIDs := make([]uint, 0, len(defaultRuleSpecs))
	for i, spec := range defaultRuleSpecs {
		setID := setIDs[spec.RuleSet]
		var rule db.Rule
		err := tx.Where("builtin_key = ?", spec.Key).First(&rule).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// 若旧库里存在未打标的同规则集规则，直接收编并重置为默认
			err = tx.Where("builtin_key = '' AND match_type = ? AND rule_set_id = ?", db.RuleMatchRuleSet, setID).
				Order("`order`, id").First(&rule).Error
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			rule = db.Rule{
				MatchType:  db.RuleMatchRuleSet,
				RuleSetID:  setID,
				BuiltinKey: spec.Key,
				Outbound:   spec.Outbound,
				Order:      i + 1,
				Enabled:    true,
			}
			if err := tx.Create(&rule).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else {
			rule.MatchType = db.RuleMatchRuleSet
			rule.MatchMethod = ""
			rule.Value = ""
			rule.RuleSetID = setID
			rule.BuiltinKey = spec.Key
			rule.Outbound = spec.Outbound
			rule.Order = i + 1
			rule.Enabled = true
			if err := tx.Save(&rule).Error; err != nil {
				return err
			}
		}
		handledIDs = append(handledIDs, rule.ID)
	}

	var customRules []db.Rule
	q := tx.Where("builtin_key = ''")
	if len(handledIDs) > 0 {
		q = q.Where("id NOT IN ?", handledIDs)
	}
	if err := q.Order("`order`, id").Find(&customRules).Error; err != nil {
		return err
	}
	for i, r := range customRules {
		order := len(defaultRuleSpecs) + i + 1
		if r.Order != order {
			if err := tx.Model(&db.Rule{}).Where("id = ?", r.ID).Update("`order`", order).Error; err != nil {
				return err
			}
		}
	}
	return nil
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

// ---------- 默认路由重置 AI 工具 ----------

// registerDefaultRoutingAITools 注册恢复默认路由配置的 AI 工具。
func (a *API) registerDefaultRoutingAITools() {
	a.registerModify(ai.Tool{
		Name:  "reset_default_rules",
		Defer: true,
		Description: "将内置默认分流规则（国内直连 + 海外代理 + 广告拦截）、内置规则集默认源、默认 proxy 策略组与兜底出站恢复默认状态。" +
			"不会删除或重置用户自行新增的路由规则、自定义规则集与其它策略组",
		Parameters:   map[string]any{"type": "object", "properties": map[string]any{}},
		NeedsConfirm: true,
		Exec: func(_ context.Context, _ json.RawMessage) (any, error) {
			return a.resetDefaultRouting()
		},
	})
}
