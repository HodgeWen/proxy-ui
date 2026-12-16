package api

import (
	"net/http"
	"strings"
	"testing"

	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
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

// TestRuleAndRuleSetValidation 覆盖 IP CIDR 校验、空白逗号值、无启用来源规则集与部分重排不冲突。
func TestRuleAndRuleSetValidation(t *testing.T) {
	a := newInboundTestAPI(t)

	// IP 规则必须为合法 CIDR
	if err := a.applyRuleReq(&db.Rule{}, ruleReq{
		MatchType: db.RuleMatchIP, MatchMethod: db.RuleMethodCIDR,
		Value: "10.0.0.0/8, 2001:db8::/32", Outbound: "direct",
	}); err != nil {
		t.Fatalf("合法 CIDR 应通过: %v", err)
	}
	for _, bad := range []string{"1.2.3.4", "not-a-cidr", "10.0.0.0/8,999.0.0.1/24"} {
		if err := a.applyRuleReq(&db.Rule{}, ruleReq{
			MatchType: db.RuleMatchIP, MatchMethod: db.RuleMethodCIDR, Value: bad, Outbound: "direct",
		}); err == nil || !strings.Contains(err.Error(), "CIDR") {
			t.Errorf("非法 CIDR %q 应被拒绝, got %v", bad, err)
		}
	}

	// 纯空白逗号值应被拒绝
	if err := a.applyRuleReq(&db.Rule{}, ruleReq{
		MatchType: db.RuleMatchDomain, MatchMethod: db.RuleMethodSuffix, Value: " , , ", Outbound: "direct",
	}); err == nil {
		t.Error("纯逗号空白匹配值应被拒绝")
	}

	// 启用规则引用无启用来源的规则集应被拒；有启用来源时不可停用该唯一来源
	set, err := a.createRuleSet(ruleSetReq{Name: "custom-guard", Description: "guard"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.createRule(ruleReq{
		MatchType: db.RuleMatchRuleSet, RuleSetID: set.ID, Outbound: "direct",
	}); err == nil || !strings.Contains(err.Error(), "没有启用中的内容项") {
		t.Fatalf("规则集无启用来源时创建启用规则应报错, got %v", err)
	}
	item, err := a.createRuleSetItem(set.ID, ruleSetItemReq{
		Remark: "s1", SingBoxURL: "https://example.com/g.srs", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	r1, err := a.createRule(ruleReq{MatchType: db.RuleMatchRuleSet, RuleSetID: set.ID, Outbound: "direct"})
	if err != nil {
		t.Fatalf("有启用来源后应允许创建规则: %v", err)
	}
	if _, err := a.updateRuleSetItem(item.ID, ruleSetItemReq{
		Remark: "s1", SingBoxURL: "https://example.com/g.srs", Enabled: false,
	}); err == nil || !strings.Contains(err.Error(), "引用") {
		t.Fatalf("停用被启用规则引用的唯一来源应被拒绝, got %v", err)
	}

	// 部分 ID 重排不应产生重复 order，未提及的规则顺延至末尾
	r2, err := a.createRule(ruleReq{MatchType: db.RuleMatchDomain, MatchMethod: db.RuleMethodSuffix, Value: "a.com", Outbound: "direct"})
	if err != nil {
		t.Fatal(err)
	}
	r3, err := a.createRule(ruleReq{MatchType: db.RuleMatchDomain, MatchMethod: db.RuleMethodSuffix, Value: "b.com", Outbound: "direct"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.reorderRules([]uint{r3.ID}); err != nil {
		t.Fatal(err)
	}
	views, err := a.ruleViews()
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 3 || views[0].ID != r3.ID || views[1].ID != r1.ID || views[2].ID != r2.ID {
		t.Errorf("部分重排结果不符: %+v", views)
	}
}

// TestDNSReadPreservesGroupDetourAndSaveValidation 回归验证：
// readDNS 保留策略组 detour（设置页不再误改写成 direct），saveDNSConfig 校验 detour 合法性，
// 停用的策略组不阻断删除引用，删除被引用策略组返回 400。
func TestDNSReadPreservesGroupDetourAndSaveValidation(t *testing.T) {
	a := newInboundTestAPI(t)
	g := mustCreateGroup(t, a, groupReq{Name: "my-proxy", Mode: singbox.GroupModeAuto, Members: []string{"direct"}})

	// 保存指向策略组的 detour：应通过校验，readDNS 保留原值，buildDNS 才给服务端改写为 direct
	saved, err := a.saveDNSConfig(singbox.DNSConfig{
		Enabled: true,
		Servers: []singbox.DNSServer{
			{Tag: " cf-doh ", Type: singbox.DNSTypeHTTPS, Server: " 1.1.1.1 ", Path: "/dns-query", Detour: " my-proxy "},
		},
		Final: " cf-doh ",
	})
	if err != nil {
		t.Fatalf("指向策略组的 DNS detour 保存失败: %v", err)
	}
	if saved.Servers[0].Detour != "my-proxy" || saved.Servers[0].Tag != "cf-doh" {
		t.Errorf("保存后应规范化并保留策略组 detour: %+v", saved)
	}
	readBack, err := a.readDNS()
	if err != nil {
		t.Fatal(err)
	}
	if readBack.Servers[0].Detour != "my-proxy" {
		t.Errorf("readDNS 不应把策略组 detour 改写为 direct, got %q", readBack.Servers[0].Detour)
	}
	kernelDNS, err := a.buildDNS()
	if err != nil {
		t.Fatal(err)
	}
	if kernelDNS.Servers[0].Detour != db.OutboundTypeDirect {
		t.Errorf("buildDNS 应把服务端策略组 detour 改写为 direct, got %q", kernelDNS.Servers[0].Detour)
	}
	if kernelDNS.Servers[0].IsDirectEncrypted() {
		t.Error("经策略组访问的海外 DoH 不应被选作国内直连解析器")
	}

	// 删除被 DNS detour 引用的策略组应返回 400 statusErr
	if err := a.deleteGroup(g.ID); err == nil {
		t.Fatal("被 DNS detour 引用的策略组应拒绝删除")
	} else if se, ok := err.(*statusErr); !ok || se.status != http.StatusBadRequest {
		t.Errorf("删除被引用策略组应返回 400, got %T %v", err, err)
	}

	// 不存在或 block 的 detour 必须在保存处拒绝
	for _, bad := range []string{"ghost-out", "block"} {
		if _, err := a.saveDNSConfig(singbox.DNSConfig{
			Enabled: true,
			Servers: []singbox.DNSServer{{Tag: "doh", Type: singbox.DNSTypeHTTPS, Server: "1.1.1.1", Detour: bad}},
		}); err == nil {
			t.Errorf("非法 detour %q 应被拒绝", bad)
		}
	}
}
