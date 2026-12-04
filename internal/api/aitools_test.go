package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"proxy-ui/internal/ai"
	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
)

// TestDecodeToolArgs 工具参数解码：空参数保持零值、典型输入正确解码、非法输入报错。
func TestDecodeToolArgs(t *testing.T) {
	// 空参数：保持目标零值
	var arg idArg
	if err := decodeToolArgs(nil, &arg); err != nil {
		t.Fatalf("空参数应通过: %v", err)
	}
	if arg.ID != 0 {
		t.Errorf("空参数应保持零值, got %d", arg.ID)
	}

	// 典型输入：解码到目标字段，模型多给的未知字段忽略
	if err := decodeToolArgs(json.RawMessage(`{"id": 7, "extra": "x"}`), &arg); err != nil {
		t.Fatalf("合法参数应通过: %v", err)
	}
	if arg.ID != 7 {
		t.Errorf("应解码出 id=7, got %d", arg.ID)
	}

	// 类型不符
	if err := decodeToolArgs(json.RawMessage(`{"id": "abc"}`), &arg); err == nil {
		t.Errorf("id 为字符串应报错")
	}
	// 非法 JSON
	if err := decodeToolArgs(json.RawMessage(`{invalid`), &arg); err == nil {
		t.Errorf("非法 JSON 应报错")
	}
}

// TestModifyToolReportsKernelApplyFailure 写工具「落库成功 + 热应用失败」的回报语义：
// 错误信息携带「已保存，但内核按新配置重建失败」，且数据库改动保留（修正后重试即可）。
func TestModifyToolReportsKernelApplyFailure(t *testing.T) {
	a := newInboundTestAPI(t)
	// 制造无法聚合的存量配置：启用用户的凭据损坏 → buildKernelConfig 失败
	in, err := a.createInbound(inboundReq{Name: "broken", Protocol: singbox.ProtoVLESS})
	if err != nil {
		t.Fatalf("创建入站失败: %v", err)
	}
	if err := a.db.Create(&db.InboundUser{
		InboundID: in.ID, Name: "bad-cred", Credential: "not-json", Enabled: true,
	}).Error; err != nil {
		t.Fatal(err)
	}

	_, err = a.ai.Call(context.Background(), "create_outbound",
		json.RawMessage(`{"type":"socks","name":"via-tool"}`))
	if err == nil || !strings.Contains(err.Error(), "已保存，但内核按新配置重建失败") {
		t.Fatalf("热应用失败应回报已保存语义, got %v", err)
	}
	var count int64
	a.db.Model(&db.Outbound{}).Where("name = ?", "via-tool").Count(&count)
	if count != 1 {
		t.Errorf("热应用失败时改动应已落库, count=%d", count)
	}
}

// TestModifyToolReportsSaveFailure 写工具落库（校验）失败的回报语义：
// 只回报业务错误，不带「已保存」前缀，且数据库无残留。
func TestModifyToolReportsSaveFailure(t *testing.T) {
	a := newInboundTestAPI(t)
	// selector/urltest 类型保留给策略组：应被业务校验拒绝
	_, err := a.ai.Call(context.Background(), "create_outbound",
		json.RawMessage(`{"type":"selector","name":"s"}`))
	if err == nil || strings.Contains(err.Error(), "已保存") {
		t.Fatalf("落库失败不应带已保存语义, got %v", err)
	}
	if !strings.Contains(err.Error(), "保留给策略组") {
		t.Errorf("应回报业务校验错误, got %v", err)
	}
	var count int64
	a.db.Model(&db.Outbound{}).Count(&count)
	if count != 0 {
		t.Errorf("失败的操作不应落库, count=%d", count)
	}
}

// TestListInboundUsersToolHidesCredential list_inbound_users 工具返回脱敏视图：
// 不含 Credential 字段与凭据明文，其余字段保留。
func TestListInboundUsersToolHidesCredential(t *testing.T) {
	a := newInboundTestAPI(t)
	in, err := a.createInbound(inboundReq{Name: "in-1", Protocol: singbox.ProtoVLESS})
	if err != nil {
		t.Fatalf("创建入站失败: %v", err)
	}
	if err := a.db.Create(&db.InboundUser{
		InboundID: in.ID, Name: "u-plain", Credential: `{"uuid":"secret-uuid"}`, Enabled: true,
	}).Error; err != nil {
		t.Fatal(err)
	}

	result, err := a.ai.Call(context.Background(), "list_inbound_users", nil)
	if err != nil {
		t.Fatalf("查询入站用户失败: %v", err)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "credential") || strings.Contains(string(raw), "secret-uuid") {
		t.Errorf("工具结果不应含凭据: %s", raw)
	}
	if !strings.Contains(string(raw), "u-plain") || !strings.Contains(string(raw), `"inboundId"`) {
		t.Errorf("其余字段应保留: %s", raw)
	}
}

// TestCreateTokenCrossInboundNameCollision D5：用户名占用为全局口径。
// token「a」勾选入站「b-c」生成用户 a-b-c；token「a-b」勾选入站「c」撞同名时
// 应自动追加序号（a-b-c-2），而不是在同步中途因 createUser 全局查重失败。
func TestCreateTokenCrossInboundNameCollision(t *testing.T) {
	a := newInboundTestAPI(t)
	bc, err := a.createInbound(inboundReq{Name: "b-c", Protocol: singbox.ProtoVLESS})
	if err != nil {
		t.Fatalf("创建入站失败: %v", err)
	}
	inc, err := a.createInbound(inboundReq{Name: "c", Protocol: singbox.ProtoVLESS})
	if err != nil {
		t.Fatalf("创建入站失败: %v", err)
	}
	if _, err := a.createToken(tokenReq{Name: new("a"), NodeInbounds: &[]uint{bc.ID}}); err != nil {
		t.Fatalf("创建首个订阅用户失败: %v", err)
	}
	if !a.userNameTaken(a.db, "a-b-c") {
		t.Errorf("跨入站同名用户应视为已占用（全局口径）")
	}

	if _, err := a.createToken(tokenReq{Name: new("a-b"), NodeInbounds: &[]uint{inc.ID}}); err != nil {
		t.Fatalf("跨入站撞名应追加序号而不是失败: %v", err)
	}
	var users []db.InboundUser
	if err := a.db.Where("inbound_id = ?", inc.ID).Find(&users).Error; err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].Name != "a-b-c-2" {
		t.Errorf("撞名应生成 a-b-c-2, got %+v", users)
	}
}

// TestUpdateTokenRollsBackOnSyncFailure D5：token 更新的事务整体回滚。
// 改名同时勾选不存在的入站：节点同步失败后，改名也应一并回滚，不留半应用状态。
func TestUpdateTokenRollsBackOnSyncFailure(t *testing.T) {
	a := newInboundTestAPI(t)
	in, err := a.createInbound(inboundReq{Name: "n1", Protocol: singbox.ProtoVLESS})
	if err != nil {
		t.Fatalf("创建入站失败: %v", err)
	}
	view, err := a.createToken(tokenReq{Name: new("old"), NodeInbounds: &[]uint{in.ID}})
	if err != nil {
		t.Fatalf("创建订阅用户失败: %v", err)
	}

	_, err = a.updateToken(view.ID, tokenReq{
		Name: new("renamed"), NodeInbounds: &[]uint{in.ID, 9999},
	})
	if err == nil || !strings.Contains(err.Error(), "入站不存在") {
		t.Fatalf("勾选不存在的入站应失败: %v", err)
	}
	var record db.SubscriptionToken
	if err := a.db.First(&record, view.ID).Error; err != nil {
		t.Fatal(err)
	}
	if record.Name != "old" {
		t.Errorf("同步失败后改名应整体回滚, got %s", record.Name)
	}
	var users []db.InboundUser
	if err := a.db.Where("inbound_id = ?", in.ID).Find(&users).Error; err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].Name != "old-n1" {
		t.Errorf("原有节点不应被改动, got %+v", users)
	}
}

// TestUpdateTokenRenameUsesNewPrefix 漂移一：改名后新增节点用新名称做前缀。
// 此前工具路径未在更新后重读记录，沿用旧前缀。
func TestUpdateTokenRenameUsesNewPrefix(t *testing.T) {
	a := newInboundTestAPI(t)
	in1, err := a.createInbound(inboundReq{Name: "i1", Protocol: singbox.ProtoVLESS})
	if err != nil {
		t.Fatalf("创建入站失败: %v", err)
	}
	in2, err := a.createInbound(inboundReq{Name: "i2", Protocol: singbox.ProtoVLESS})
	if err != nil {
		t.Fatalf("创建入站失败: %v", err)
	}
	view, err := a.createToken(tokenReq{Name: new("old"), NodeInbounds: &[]uint{in1.ID}})
	if err != nil {
		t.Fatalf("创建订阅用户失败: %v", err)
	}

	if _, err := a.updateToken(view.ID, tokenReq{
		Name: new("new"), NodeInbounds: &[]uint{in1.ID, in2.ID},
	}); err != nil {
		t.Fatalf("改名并勾选新入站失败: %v", err)
	}
	var users []db.InboundUser
	if err := a.db.Where("inbound_id = ?", in2.ID).Find(&users).Error; err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].Name != "new-i2" {
		t.Errorf("新增节点应用新前缀 new-i2, got %+v", users)
	}
}

// TestResetTokenTrafficClearsCounters 漂移二：清零流量（共用方法内含事务）后
// 配额计数与节点展示用量一并归零。
func TestResetTokenTrafficClearsCounters(t *testing.T) {
	a := newInboundTestAPI(t)
	in, err := a.createInbound(inboundReq{Name: "r1", Protocol: singbox.ProtoVLESS})
	if err != nil {
		t.Fatalf("创建入站失败: %v", err)
	}
	view, err := a.createToken(tokenReq{Name: new("t"), NodeInbounds: &[]uint{in.ID}})
	if err != nil {
		t.Fatalf("创建订阅用户失败: %v", err)
	}
	var users []db.InboundUser
	if err := a.db.Where("inbound_id = ?", in.ID).Find(&users).Error; err != nil {
		t.Fatal(err)
	}
	tag := users[0].Name
	if err := a.db.Create(&db.TokenTraffic{TokenID: view.ID, UploadBytes: 100, DownloadBytes: 50}).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.db.Create(&db.UserTraffic{Tag: tag, TokenID: view.ID, UploadBytes: 10, DownloadBytes: 5}).Error; err != nil {
		t.Fatal(err)
	}
	// 已移除节点留下的孤儿行同样要按 token_id 清掉
	if err := a.db.Create(&db.UserTraffic{Tag: "removed-node", TokenID: view.ID, UploadBytes: 9, DownloadBytes: 9}).Error; err != nil {
		t.Fatal(err)
	}

	if _, err := a.resetTokenTraffic(view.ID); err != nil {
		t.Fatalf("清零流量失败: %v", err)
	}
	var quota, display int64
	a.db.Model(&db.TokenTraffic{}).Where("token_id = ?", view.ID).Count(&quota)
	a.db.Model(&db.UserTraffic{}).Where("token_id = ?", view.ID).Count(&display)
	if quota != 0 || display != 0 {
		t.Errorf("流量应清零, quota=%d display=%d", quota, display)
	}
}

// TestAIToolsRegistryCompleteness 校验全部面板 AI 工具已注册且高风险工具标记了 NeedsConfirm。
func TestAIToolsRegistryCompleteness(t *testing.T) {
	a := newInboundTestAPI(t)
	infos := a.ai.ToolInfos()
	byName := make(map[string]ai.ToolInfo, len(infos))
	for _, info := range infos {
		byName[info.Name] = info
	}

	expected := []struct {
		name         string
		needsConfirm bool
	}{
		{"list_inbounds", false},
		{"get_inbound_template", false},
		{"list_inbound_users", false},
		{"create_inbound", false},
		{"update_inbound", false},
		{"delete_inbound", true},
		{"list_certs", false},
		{"create_self_signed_cert", false},
		{"create_cert", false},
		{"update_cert", false},
		{"delete_cert", true},
		{"list_outbounds", false},
		{"create_outbound", false},
		{"update_outbound", false},
		{"delete_outbound", true},
		{"list_rule_sets", false},
		{"create_rule_set", false},
		{"update_rule_set", false},
		{"delete_rule_set", true},
		{"create_rule_set_item", false},
		{"update_rule_set_item", false},
		{"delete_rule_set_item", true},
		{"list_rules", false},
		{"create_rule", false},
		{"update_rule", false},
		{"reorder_rules", false},
		{"delete_rule", true},
		{"get_route_final", false},
		{"set_route_final", false},
		{"list_rule_templates", false},
		{"apply_rule_template", true},
		{"list_policy_groups", false},
		{"create_policy_group", false},
		{"update_policy_group", false},
		{"delete_policy_group", true},
		{"get_subscription_settings", false},
		{"set_subscription_settings", false},
		{"list_subscription_tokens", false},
		{"preview_subscription", false},
		{"create_subscription_token", false},
		{"update_subscription_token", false},
		{"set_subscription_token_revoked", false},
		{"delete_subscription_token", true},
		{"reset_subscription_token", true},
		{"reset_user_traffic", true},
		{"get_dns_config", false},
		{"set_dns_config", false},
		{"get_kernel_status", false},
		{"get_kernel_logs", false},
		{"get_realtime_stats", false},
		{"get_user_traffic", false},
		{"get_panel_versions", false},
		{"get_config_guide", false},
		{"diagnose_config", false},
	}
	for _, tc := range expected {
		info, ok := byName[tc.name]
		if !ok {
			t.Errorf("缺少注册工具 %s", tc.name)
			continue
		}
		if info.NeedsConfirm != tc.needsConfirm {
			t.Errorf("工具 %s NeedsConfirm = %v, want %v", tc.name, info.NeedsConfirm, tc.needsConfirm)
		}
	}
}

// TestInboundAndCDNToolsFlow 验证 get_inbound_template、create_inbound(listenPort + CF CDN) 与 update_inbound。
func TestInboundAndCDNToolsFlow(t *testing.T) {
	requireEmbeddedKernel(t)
	a := newInboundTestAPI(t)
	ctx := context.Background()

	tplRes, err := a.ai.Call(ctx, "get_inbound_template", json.RawMessage(`{"protocol":"vless"}`))
	if err != nil {
		t.Fatalf("get_inbound_template 失败: %v", err)
	}
	tplBytes, _ := json.Marshal(tplRes)
	if !strings.Contains(string(tplBytes), `"supportsTransportAndRelay":true`) {
		t.Errorf("VLESS 模板应标记 supportsTransportAndRelay=true: %s", tplBytes)
	}

	// 自签证书供 Trojan CDN 入站使用
	certRes, err := a.ai.Call(ctx, "create_self_signed_cert",
		json.RawMessage(`{"domain":"cdn.example.com","days":30,"name":"cf-cert"}`))
	if err != nil {
		t.Fatalf("创建自签证书失败: %v", err)
	}
	certViewObj := certRes.(certView)

	// 创建端口非 CF 代理端口的 CDN 入站，验证 listenPort 生效及返回 CF 警示
	inPayload := fmt.Sprintf(`{
		"protocol":"trojan",
		"name":"cf-trojan",
		"listen":"::",
		"listenPort":20443,
		"config":{
			"transport":"ws",
			"path":"/ws",
			"cdn":true,
			"overrideAddress":"104.16.0.1",
			"overridePort":20443,
			"tls":{"enabled":true,"serverName":"cdn.example.com","alpn":["http/1.1"],"certMode":"managed","certId":%d}
		}
	}`, certViewObj.ID)
	inRes, err := a.ai.Call(ctx, "create_inbound", json.RawMessage(inPayload))
	if err != nil {
		t.Fatalf("create_inbound 失败: %v", err)
	}
	inViewObj := inRes.(inboundView)
	if inViewObj.ListenPort != 20443 {
		t.Errorf("listenPort = %d, want 20443", inViewObj.ListenPort)
	}
	if !containsDiagSub(inViewObj.Warnings, "Cloudflare 不代理该端口（20443）") {
		t.Errorf("应返回 CF 非代理端口警示，got %v", inViewObj.Warnings)
	}

	// update_inbound 修改 listenPort 为 443
	upPayload := fmt.Sprintf(`{"id":%d,"listenPort":443}`, inViewObj.ID)
	upRes, err := a.ai.Call(ctx, "update_inbound", json.RawMessage(upPayload))
	if err != nil {
		t.Fatalf("update_inbound 失败: %v", err)
	}
	if upRes.(inboundView).ListenPort != 443 {
		t.Errorf("update_inbound 后 listenPort = %d, want 443", upRes.(inboundView).ListenPort)
	}
}

// TestCertRuleSetTemplateAndTokenTools 覆盖证书增删改、规则集与内容项、模板、规则排序、订阅启停、DNS 预设与流量视图。
func TestCertRuleSetTemplateAndTokenTools(t *testing.T) {
	requireEmbeddedKernel(t)
	a := newInboundTestAPI(t)
	ctx := context.Background()

	// 1. 证书 create / update / delete
	certPEM, keyPEM, err := generateSelfSigned("origin.example.com", nil, 30, KeyTypeP256)
	if err != nil {
		t.Fatal(err)
	}
	createCertArgs, _ := json.Marshal(map[string]any{
		"name": "origin-ca", "mode": "managed", "certPem": certPEM, "keyPem": keyPEM,
	})
	cRes, err := a.ai.Call(ctx, "create_cert", createCertArgs)
	if err != nil {
		t.Fatalf("create_cert 失败: %v", err)
	}
	certID := cRes.(certView).ID

	updateCertArgs, _ := json.Marshal(map[string]any{
		"id": certID, "name": "origin-ca-v2", "mode": "managed", "certPem": certPEM, "keyPem": keyPEM,
	})
	uRes, err := a.ai.Call(ctx, "update_cert", updateCertArgs)
	if err != nil {
		t.Fatalf("update_cert 失败: %v", err)
	}
	if uRes.(certView).Name != "origin-ca-v2" {
		t.Errorf("update_cert 改名未生效: %+v", uRes)
	}
	if _, err := a.ai.Call(ctx, "delete_cert", json.RawMessage(fmt.Sprintf(`{"id":%d}`, certID))); err != nil {
		t.Fatalf("delete_cert 失败: %v", err)
	}

	// 2. 规则集与内容项 CRUD
	rsRes, err := a.ai.Call(ctx, "create_rule_set", json.RawMessage(`{"name":"my-custom","description":"自定义规则集"}`))
	if err != nil {
		t.Fatalf("create_rule_set 失败: %v", err)
	}
	rsID := rsRes.(ruleSetView).ID
	if _, err := a.ai.Call(ctx, "update_rule_set",
		json.RawMessage(fmt.Sprintf(`{"id":%d,"name":"my-custom-2","description":"已改"}`, rsID))); err != nil {
		t.Fatalf("update_rule_set 失败: %v", err)
	}
	item1Res, err := a.ai.Call(ctx, "create_rule_set_item", json.RawMessage(fmt.Sprintf(
		`{"ruleSetId":%d,"remark":"源1","singBoxUrl":"https://example.com/1.srs","mihomoUrl":"https://example.com/1.mrs","mihomoBehavior":"domain","enabled":true}`, rsID)))
	if err != nil {
		t.Fatalf("create_rule_set_item 1 失败: %v", err)
	}
	item1ID := item1Res.(ruleSetItemView).ID

	item2Res, err := a.ai.Call(ctx, "create_rule_set_item", json.RawMessage(fmt.Sprintf(
		`{"ruleSetId":%d,"remark":"源2","singBoxUrl":"https://example.com/2.srs","enabled":false}`, rsID)))
	if err != nil {
		t.Fatalf("create_rule_set_item 2 失败: %v", err)
	}
	item2ID := item2Res.(ruleSetItemView).ID

	if _, err := a.ai.Call(ctx, "update_rule_set_item", json.RawMessage(fmt.Sprintf(
		`{"id":%d,"remark":"源2-启用","singBoxUrl":"https://example.com/2.srs","enabled":true}`, item2ID))); err != nil {
		t.Fatalf("update_rule_set_item 失败: %v", err)
	}
	if _, err := a.ai.Call(ctx, "delete_rule_set_item", json.RawMessage(fmt.Sprintf(`{"id":%d}`, item1ID))); err != nil {
		t.Fatalf("delete_rule_set_item 失败: %v", err)
	}
	if _, err := a.ai.Call(ctx, "delete_rule_set", json.RawMessage(fmt.Sprintf(`{"id":%d}`, rsID))); err != nil {
		t.Fatalf("delete_rule_set 失败: %v", err)
	}

	// 3. 预设规则模板与规则排序
	tplList, err := a.ai.Call(ctx, "list_rule_templates", nil)
	if err != nil || len(tplList.([]ruleTemplate)) != 3 {
		t.Fatalf("list_rule_templates 异常: %v, %+v", err, tplList)
	}
	if _, err := a.ai.Call(ctx, "apply_rule_template", json.RawMessage(`{"id":"cn-direct-adblock"}`)); err != nil {
		t.Fatalf("apply_rule_template 失败: %v", err)
	}
	rulesRes, err := a.ai.Call(ctx, "list_rules", nil)
	if err != nil {
		t.Fatal(err)
	}
	rules := rulesRes.([]ruleView)
	if len(rules) < 2 {
		t.Fatalf("模板应用后应有至少 2 条规则, got %d", len(rules))
	}
	reversedIDs := make([]uint, 0, len(rules))
	for i := len(rules) - 1; i >= 0; i-- {
		reversedIDs = append(reversedIDs, rules[i].ID)
	}
	reorderArgs, _ := json.Marshal(map[string]any{"ids": reversedIDs})
	if _, err := a.ai.Call(ctx, "reorder_rules", reorderArgs); err != nil {
		t.Fatalf("reorder_rules 失败: %v", err)
	}
	afterReorder := (func() []ruleView {
		res, _ := a.ai.Call(ctx, "list_rules", nil)
		return res.([]ruleView)
	})()
	if afterReorder[0].ID != reversedIDs[0] {
		t.Errorf("重排后首条规则 ID = %d, want %d", afterReorder[0].ID, reversedIDs[0])
	}

	// 4. 订阅启停与用户流量视图
	in, err := a.createInbound(inboundReq{Name: "vless-1", Protocol: singbox.ProtoVLESS})
	if err != nil {
		t.Fatal(err)
	}
	tok, err := a.createToken(tokenReq{Name: new("alice"), NodeInbounds: &[]uint{in.ID}})
	if err != nil {
		t.Fatal(err)
	}
	revRes, err := a.ai.Call(ctx, "set_subscription_token_revoked",
		json.RawMessage(fmt.Sprintf(`{"id":%d,"revoked":true}`, tok.ID)))
	if err != nil {
		t.Fatalf("set_subscription_token_revoked 失败: %v", err)
	}
	if !revRes.(tokenView).Revoked {
		t.Errorf("订阅用户应已停用")
	}

	trafficRes, err := a.ai.Call(ctx, "get_user_traffic", nil)
	if err != nil {
		t.Fatalf("get_user_traffic 失败: %v", err)
	}
	rows := trafficRes.([]userTrafficRow)
	if len(rows) != 1 || rows[0].Name != "alice" || len(rows[0].Nodes) != 1 || rows[0].Nodes[0].InboundName != "vless-1" {
		t.Errorf("get_user_traffic 应返回完整行视图，got %+v", rows)
	}

	// 5. get_dns_config 返回 dnsView（含 presets）
	dnsRes, err := a.ai.Call(ctx, "get_dns_config", nil)
	if err != nil {
		t.Fatalf("get_dns_config 失败: %v", err)
	}
	dv := dnsRes.(dnsView)
	if len(dv.Presets) < 4 || len(dv.Types) == 0 {
		t.Errorf("get_dns_config 应返回 types 与 presets, got %+v", dv)
	}
}

// TestConfigGuideAndDiagnoseTools 测试 get_config_guide 与 diagnose_config 避坑体检能力。
func TestConfigGuideAndDiagnoseTools(t *testing.T) {
	a := newInboundTestAPI(t)
	ctx := context.Background()

	allGuide, err := a.ai.Call(ctx, "get_config_guide", nil)
	if err != nil {
		t.Fatalf("get_config_guide(all) 失败: %v", err)
	}
	rawAll, _ := json.Marshal(allGuide)
	if !strings.Contains(string(rawAll), "cloudflare_cdn") || !strings.Contains(string(rawAll), "subscription_ipv6") {
		t.Errorf("all 指南应包含全部主题: %s", rawAll)
	}

	cfGuide, err := a.ai.Call(ctx, "get_config_guide", json.RawMessage(`{"topic":"cloudflare_cdn"}`))
	if err != nil {
		t.Fatalf("get_config_guide(cloudflare_cdn) 失败: %v", err)
	}
	if !strings.Contains(cfGuide.(guideTopic).Guide, "Origin Rules") {
		t.Errorf("cloudflare_cdn 指南应说明 Origin Rules")
	}
	if _, err := a.ai.Call(ctx, "get_config_guide", json.RawMessage(`{"topic":"unknown"}`)); err == nil {
		t.Errorf("未知指南主题应报错")
	}

	// 制造多类典型坑点：
	// 1) 直连入站（无用户） + CF CDN 入站共存但未填 serverHost
	if _, err := a.createInbound(inboundReq{Name: "direct-vless", Protocol: singbox.ProtoVLESS}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.createInbound(inboundReq{
		Name:       "cf-vmess",
		Protocol:   singbox.ProtoVMess,
		ListenPort: 10443,
		Config:     json.RawMessage(`{"transport":"tcp","cdn":true,"tls":{"enabled":true}}`),
	}); err != nil {
		t.Fatal(err)
	}
	// 2) 应用模板后再倒置 geoip-cn 与 geosite-geolocation-!cn 顺序
	if _, err := a.applyRuleTemplate("cn-direct-adblock"); err != nil {
		t.Fatal(err)
	}
	// 模板组包含入站节点、未混入 direct：确认不被误报
	reportBefore := a.diagnoseConfig()
	for _, issue := range reportBefore.Issues {
		if issue.Category == "routing" && strings.Contains(issue.Message, "混入了 direct") {
			t.Errorf("模板组未混入 direct 时不应误报: %+v", issue)
		}
	}

	rules, err := a.ruleViews()
	if err != nil {
		t.Fatal(err)
	}
	var geoIPID, geoNotCNID uint
	var otherIDs []uint
	for _, r := range rules {
		switch r.RuleSetName {
		case singbox.GeoIPCNTag:
			geoIPID = r.ID
		case singbox.GeoNotCNTag:
			geoNotCNID = r.ID
		default:
			otherIDs = append(otherIDs, r.ID)
		}
	}
	badOrder := append(append([]uint{}, otherIDs...), geoIPID, geoNotCNID)
	if err := a.reorderRules(badOrder); err != nil {
		t.Fatal(err)
	}
	// 3) 策略组混入 direct + 悬空兜底出站
	if _, err := a.createGroup(groupReq{
		Name: "mixed-auto", Mode: singbox.GroupModeAuto, Members: []string{"proxy", "direct"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.setSetting(db.SettingRouteFinal, "missing-out"); err != nil {
		t.Fatal(err)
	}

	res, err := a.ai.Call(ctx, "diagnose_config", nil)
	if err != nil {
		t.Fatalf("diagnose_config 失败: %v", err)
	}
	report := res.(diagReport)
	msgs := make([]string, 0, len(report.Issues))
	for _, is := range report.Issues {
		msgs = append(msgs, is.Category+":"+is.Message)
	}
	for _, want := range []string{
		"尚无可用入站用户",
		"只能转发 WebSocket / HTTPUpgrade",
		"Cloudflare 不代理该端口（10443）",
		"未设置节点直连地址（serverHost）",
		"排在 geoip-cn（direct）之后",
		"混入了 direct",
		"兜底出站 missing-out 不存在",
	} {
		if !containsDiagSub(msgs, want) {
			t.Errorf("diagnose_config 应包含 %q, got %v", want, msgs)
		}
	}
}

func containsDiagSub(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

var embeddedKernelBuildable = sync.OnceValue(func() bool {
	dir, err := os.MkdirTemp("", "proxy-ui-aitools-probe")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dir)
	mgr := singbox.New(dir)
	defer func() { _ = mgr.Stop() }()
	return mgr.Start(singbox.MinConfig()) == nil
})

// requireEmbeddedKernel 若当前测试二进制未带内置内核构建标签，跳过依赖 registerModify 热应用的端到端工具测试。
func requireEmbeddedKernel(t *testing.T) {
	t.Helper()
	if embeddedKernelBuildable() {
		return
	}
	t.Skip("当前测试二进制未带内核构建标签（内核无法启动），请用 make test 运行")
}
