package api

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
)

// ginCtx 构造带路径参数与 JSON 请求体的 gin 测试上下文（handler 级测试共用）。
func ginCtx(method, target, body string, params gin.Params) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Params = params
	return c, w
}

// TestHandleRuleSetUpdateRejectsBuiltinName 重命名不能改成内置规则集名：
// 内置默认源按名字补齐，被冒名后该内置规则集永远补不回来。
func TestHandleRuleSetUpdateRejectsBuiltinName(t *testing.T) {
	a := newInboundTestAPI(t)
	set, err := a.createRuleSet(ruleSetReq{Name: "custom-set", Description: "自定义"})
	if err != nil {
		t.Fatalf("创建规则集失败: %v", err)
	}
	target := "/api/rule-sets/" + strconv.Itoa(int(set.ID))
	params := gin.Params{{Key: "id", Value: strconv.Itoa(int(set.ID))}}

	for _, builtin := range []string{"anti-ad", "geosite-cn", "geosite-geolocation-!cn", "geoip-cn"} {
		if _, err := a.createRuleSet(ruleSetReq{Name: builtin}); err == nil || !strings.Contains(err.Error(), "内置名称") {
			t.Fatalf("新建内置名 %s 应因内置名称被拒, got err=%v", builtin, err)
		}
		c, w := ginCtx(http.MethodPut, target, `{"name":"`+builtin+`"}`, params)
		a.HandleRuleSetUpdate(c)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "内置名称") {
			t.Fatalf("重命名为内置名 %s 应返回 400 且提示内置名称, got %d: %s", builtin, w.Code, w.Body.String())
		}
		var got db.RuleSet
		if err := a.db.First(&got, set.ID).Error; err != nil {
			t.Fatal(err)
		}
		if got.Name != "custom-set" {
			t.Fatalf("重命名被拒后名称不应变化, got %q", got.Name)
		}
	}

	// 普通重命名不受挡板影响
	c, w := ginCtx(http.MethodPut, target, `{"name":"renamed"}`, params)
	a.HandleRuleSetUpdate(c)
	if w.Code != http.StatusOK {
		t.Fatalf("普通重命名应成功, got %d: %s", w.Code, w.Body.String())
	}
	var got db.RuleSet
	if err := a.db.First(&got, set.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Name != "renamed" {
		t.Errorf("重命名后名称 = %q, want renamed", got.Name)
	}

	// 内置规则集不可修改名称，保持同名更新说明不受挡板影响
	builtin := db.RuleSet{Name: "anti-ad", Description: "旧说明", Builtin: true}
	if err := a.db.Create(&builtin).Error; err != nil {
		t.Fatal(err)
	}
	builtinTarget := "/api/rule-sets/" + strconv.Itoa(int(builtin.ID))
	c, w = ginCtx(http.MethodPut, builtinTarget, `{"name":"anti-ad-renamed","description":"新说明"}`,
		gin.Params{{Key: "id", Value: strconv.Itoa(int(builtin.ID))}})
	a.HandleRuleSetUpdate(c)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "不可修改") {
		t.Fatalf("内置规则集改名应返回 400, got %d: %s", w.Code, w.Body.String())
	}
	c, w = ginCtx(http.MethodPut, builtinTarget, `{"name":"anti-ad","description":"新说明"}`,
		gin.Params{{Key: "id", Value: strconv.Itoa(int(builtin.ID))}})
	a.HandleRuleSetUpdate(c)
	if w.Code != http.StatusOK {
		t.Fatalf("内置规则集同名更新应成功, got %d: %s", w.Code, w.Body.String())
	}
	var updated db.RuleSet
	if err := a.db.First(&updated, builtin.ID).Error; err != nil {
		t.Fatal(err)
	}
	if updated.Description != "新说明" {
		t.Errorf("说明应已更新, got %q", updated.Description)
	}
}

// TestEnsureBuiltinRuleSetsSyncLegacyAntiAD 补齐缺失内置规则集，并仅同步旧库中未改动的 anti-ad 默认项。
func TestEnsureBuiltinRuleSetsSyncLegacyAntiAD(t *testing.T) {
	t.Run("空库补齐全部内置规则集", func(t *testing.T) {
		a := newInboundTestAPI(t)
		if err := a.EnsureBuiltinRuleSets(); err != nil {
			t.Fatalf("补齐内置规则集失败: %v", err)
		}
		views, err := a.ruleSetViews()
		if err != nil {
			t.Fatalf("查询规则集视图失败: %v", err)
		}
		if len(views) != len(singbox.BuiltinRuleSets) {
			t.Fatalf("内置规则集数量 = %d, want %d", len(views), len(singbox.BuiltinRuleSets))
		}
		byName := make(map[string]ruleSetView, len(views))
		for _, v := range views {
			byName[v.Name] = v
		}
		notCN, ok := byName[singbox.GeoNotCNTag]
		if !ok || len(notCN.Items) != 1 {
			t.Fatalf("应补齐 %s 及其默认内容项: %+v", singbox.GeoNotCNTag, notCN)
		}
		if notCN.Items[0].MihomoURL != singbox.GeoNotCNMihomoURL || notCN.Items[0].MihomoBehavior != "domain" {
			t.Errorf("%s 默认 mihomo 源不符: %+v", singbox.GeoNotCNTag, notCN.Items[0])
		}
		antiAD := byName[singbox.AntiADTag]
		if len(antiAD.Items) != 1 || antiAD.Items[0].MihomoURL != singbox.AntiADMihomoURL {
			t.Errorf("anti-ad 默认 mihomo 源应为 .mrs: %+v", antiAD.Items)
		}
	})

	t.Run("旧库升级同步未改动默认项并保留用户自定义项", func(t *testing.T) {
		a := newInboundTestAPI(t)
		legacy := db.RuleSet{Name: singbox.AntiADTag, Description: legacyAntiADDescription, Builtin: true}
		if err := a.db.Create(&legacy).Error; err != nil {
			t.Fatal(err)
		}
		defaultItem := db.RuleSetItem{
			RuleSetID: legacy.ID, Remark: builtinDefaultItemRemark,
			SingBoxURL: singbox.AntiADBuiltinURL, MihomoURL: legacyAntiADMihomoURL,
			MihomoBehavior: "domain", Enabled: false,
		}
		customItem := db.RuleSetItem{
			RuleSetID: legacy.ID, Remark: "手动保留的 YAML 源",
			SingBoxURL: singbox.AntiADBuiltinURL, MihomoURL: legacyAntiADMihomoURL,
			MihomoBehavior: "domain", Enabled: true,
		}
		if err := a.db.Create(&defaultItem).Error; err != nil {
			t.Fatal(err)
		}
		if err := a.db.Create(&customItem).Error; err != nil {
			t.Fatal(err)
		}

		if err := a.EnsureBuiltinRuleSets(); err != nil {
			t.Fatalf("同步内置规则集失败: %v", err)
		}

		var gotSet db.RuleSet
		if err := a.db.First(&gotSet, legacy.ID).Error; err != nil {
			t.Fatal(err)
		}
		if gotSet.Description == legacyAntiADDescription {
			t.Errorf("未改动的旧 anti-ad 说明应同步为新版, got %q", gotSet.Description)
		}

		var gotDefault, gotCustom db.RuleSetItem
		if err := a.db.First(&gotDefault, defaultItem.ID).Error; err != nil {
			t.Fatal(err)
		}
		if gotDefault.MihomoURL != singbox.AntiADMihomoURL || gotDefault.MihomoBehavior != "domain" {
			t.Errorf("旧默认项应升级为 .mrs 源: %+v", gotDefault)
		}
		if gotDefault.Enabled {
			t.Error("同步默认项不应改写启用状态")
		}
		if err := a.db.First(&gotCustom, customItem.ID).Error; err != nil {
			t.Fatal(err)
		}
		if gotCustom.MihomoURL != legacyAntiADMihomoURL || !gotCustom.Enabled {
			t.Errorf("用户自定义内容项不应被改写: %+v", gotCustom)
		}

		// 缺失的新内置规则集同步补齐
		var notCN db.RuleSet
		if err := a.db.Where("name = ?", singbox.GeoNotCNTag).First(&notCN).Error; err != nil {
			t.Fatalf("旧库应补齐 %s: %v", singbox.GeoNotCNTag, err)
		}
	})

	t.Run("用户手动改过默认项或说明时保持不变", func(t *testing.T) {
		a := newInboundTestAPI(t)
		edited := db.RuleSet{Name: singbox.AntiADTag, Description: "我的自定义广告集", Builtin: true}
		if err := a.db.Create(&edited).Error; err != nil {
			t.Fatal(err)
		}
		editedItem := db.RuleSetItem{
			RuleSetID: edited.ID, Remark: builtinDefaultItemRemark,
			SingBoxURL: singbox.AntiADBuiltinURL, MihomoURL: "https://example.com/my-ads.yaml",
			MihomoBehavior: "classical", Enabled: true,
		}
		if err := a.db.Create(&editedItem).Error; err != nil {
			t.Fatal(err)
		}

		if err := a.EnsureBuiltinRuleSets(); err != nil {
			t.Fatalf("执行 EnsureBuiltinRuleSets 失败: %v", err)
		}

		var gotSet db.RuleSet
		if err := a.db.First(&gotSet, edited.ID).Error; err != nil {
			t.Fatal(err)
		}
		if gotSet.Description != "我的自定义广告集" {
			t.Errorf("用户自定义说明被覆盖: %q", gotSet.Description)
		}
		var gotItem db.RuleSetItem
		if err := a.db.First(&gotItem, editedItem.ID).Error; err != nil {
			t.Fatal(err)
		}
		if gotItem.MihomoURL != "https://example.com/my-ads.yaml" || gotItem.MihomoBehavior != "classical" {
			t.Errorf("用户修改过的默认项被覆盖: %+v", gotItem)
		}
	})
}
