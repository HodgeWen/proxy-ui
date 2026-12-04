package api

import (
	"strings"
	"testing"

	"proxy-ui/internal/db"
)

// TestApplyRuleReqRegex 域名正则规则保存前预校验：坏正则与超长 pattern 拒绝，合法单值/多值通过。
func TestApplyRuleReqRegex(t *testing.T) {
	a := newInboundTestAPI(t)

	// 合法正则（多值逗号分隔）通过
	rule := db.Rule{}
	if err := a.applyRuleReq(&rule, ruleReq{
		MatchType: db.RuleMatchDomain, MatchMethod: db.RuleMethodRegex,
		Value:    `^(www\.)?example\.com$,^[a-z]+\.cn$`,
		Outbound: "direct",
	}); err != nil {
		t.Fatalf("合法正则应通过: %v", err)
	}

	// 多值里混入坏正则时拒绝，给出可读业务错误
	err := a.applyRuleReq(&db.Rule{}, ruleReq{
		MatchType: db.RuleMatchDomain, MatchMethod: db.RuleMethodRegex,
		Value: `example\.com,([a-z`, Outbound: "direct",
	})
	if err == nil || !strings.Contains(err.Error(), "正则") {
		t.Errorf("坏正则应报业务错误, got %v", err)
	}

	// 超长 pattern 拒绝，恰好上限通过
	over := strings.Repeat("a", maxRulePatternLen+1)
	err = a.applyRuleReq(&db.Rule{}, ruleReq{
		MatchType: db.RuleMatchDomain, MatchMethod: db.RuleMethodRegex, Value: over, Outbound: "direct",
	})
	if err == nil || !strings.Contains(err.Error(), "最长") {
		t.Errorf("超长正则应报错, got %v", err)
	}
	err = a.applyRuleReq(&db.Rule{}, ruleReq{
		MatchType: db.RuleMatchDomain, MatchMethod: db.RuleMethodRegex,
		Value: strings.Repeat("a", maxRulePatternLen), Outbound: "direct",
	})
	if err != nil {
		t.Errorf("恰好上限长度的正则应通过: %v", err)
	}
}

// TestDefaultRoutingEditGuardAndReset 默认内置规则可编辑不可删，重置默认恢复内置项且保留自定义规则/规则集。
func TestDefaultRoutingEditGuardAndReset(t *testing.T) {
	a := newInboundTestAPI(t)
	if err := a.EnsureDefaultRouting(); err != nil {
		t.Fatalf("初始化默认路由失败: %v", err)
	}

	rules, err := a.ruleViews()
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != len(defaultRuleSpecs) {
		t.Fatalf("默认规则数量 = %d, want %d", len(rules), len(defaultRuleSpecs))
	}
	for _, r := range rules {
		if !r.Builtin {
			t.Errorf("启动默认规则应标记 Builtin=true: %+v", r)
		}
	}

	// 默认规则不可删除，但允许编辑与停用
	if err := a.deleteRule(rules[0].ID); err == nil || !strings.Contains(err.Error(), "不可删除") {
		t.Fatalf("删除默认规则应被拒, got %v", err)
	}
	disabled := false
	updated, err := a.updateRule(rules[0].ID, ruleReq{Outbound: "direct", Enabled: &disabled})
	if err != nil {
		t.Fatalf("编辑默认规则应允许: %v", err)
	}
	if !updated.Builtin || updated.Outbound != "direct" || updated.Enabled {
		t.Errorf("编辑后默认规则状态不符: %+v", updated)
	}

	// 自定义规则集与自定义规则
	customSet, err := a.createRuleSet(ruleSetReq{Name: "my-custom-set", Description: "自定义集"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.createRuleSetItem(customSet.ID, ruleSetItemReq{
		Remark: "自定义源", SingBoxURL: "https://example.com/custom.srs", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	customRule, err := a.createRule(ruleReq{
		MatchType: db.RuleMatchRuleSet, RuleSetID: customSet.ID, Outbound: "direct",
	})
	if err != nil {
		t.Fatal(err)
	}
	// 被引用（含停用）时不可删除该自定义规则集
	if err := a.deleteRuleSet(customSet.ID); err == nil || !strings.Contains(err.Error(), "引用") {
		t.Fatalf("被规则引用的规则集应不可删除, got %v", err)
	}

	// 重置默认：默认规则恢复为初始 4 条（Order 1..4）且重新启用，自定义规则集与自定义规则保留（Order 顺延到 5）
	resp, err := a.resetDefaultRouting()
	if err != nil {
		t.Fatalf("重置默认失败: %v", err)
	}
	if resp.Rules != len(defaultRuleSpecs) || resp.Final != defaultGroupName {
		t.Errorf("重置响应不符: %+v", resp)
	}

	afterRules, err := a.ruleViews()
	if err != nil {
		t.Fatal(err)
	}
	if len(afterRules) != len(defaultRuleSpecs)+1 {
		t.Fatalf("重置后应保留自定义规则，总计 %d 条, got %d", len(defaultRuleSpecs)+1, len(afterRules))
	}
	if afterRules[0].Outbound != "block" || !afterRules[0].Enabled {
		t.Errorf("首条默认规则应恢复为 block 且启用: %+v", afterRules[0])
	}
	last := afterRules[len(afterRules)-1]
	if last.ID != customRule.ID || last.Builtin || last.RuleSetID != customSet.ID {
		t.Errorf("自定义规则应保留在末尾: %+v", last)
	}

	// 即使停用自定义规则，仍引用着规则集，删除该规则集仍应被拒
	if err := a.db.Model(&db.Rule{}).Where("id = ?", customRule.ID).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.deleteRuleSet(customSet.ID); err == nil || !strings.Contains(err.Error(), "引用") {
		t.Fatalf("停用规则引用中的规则集仍应不可删除, got %v", err)
	}
}
