package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"proxy-ui/internal/ai"
	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
)

// ruleSetItemView 规则集内容项视图。
type ruleSetItemView struct {
	ID             uint   `json:"id"`             // 主键
	Remark         string `json:"remark"`         // 备注
	SingBoxURL     string `json:"singBoxUrl"`     // sing-box 规则源
	MihomoURL      string `json:"mihomoUrl"`      // mihomo 规则源
	MihomoBehavior string `json:"mihomoBehavior"` // mihomo 行为
	Enabled        bool   `json:"enabled"`        // 是否启用
}

// ruleSetView 规则集视图：附带全部内容项与是否被规则引用。
type ruleSetView struct {
	db.RuleSet
	UsedByRules int               `json:"usedByRules"` // 被多少条规则引用
	Items       []ruleSetItemView `json:"items"`       // 内容项列表
}

// ruleSetReq 创建/更新规则集请求（名称与说明）。
type ruleSetReq struct {
	Name        string `json:"name"`        // 规则集 tag
	Description string `json:"description"` // 说明
}

// ruleSetItemReq 创建/更新规则集内容项请求；Enabled 为 true 时停用该规则集其它内容项。
type ruleSetItemReq struct {
	Remark         string `json:"remark"`         // 备注
	SingBoxURL     string `json:"singBoxUrl"`     // sing-box 规则源
	MihomoURL      string `json:"mihomoUrl"`      // mihomo 规则源
	MihomoBehavior string `json:"mihomoBehavior"` // mihomo 行为
	Enabled        bool   `json:"enabled"`        // 是否启用
}

// mihomo 规则集行为取值。
var mihomoBehaviors = []string{"domain", "ipcidr", "classical"}

// HandleRuleSetsList GET /api/rule-sets 规则集列表（内置 + 自定义，含内容项）。
func (a *API) HandleRuleSetsList(c *gin.Context) {
	views, err := a.ruleSetViews()
	if err != nil {
		Fail(c, http.StatusInternalServerError, "查询规则集失败: "+err.Error())
		return
	}
	OK(c, views)
}

// ruleSetViews 查询全部规则集并组装视图。
func (a *API) ruleSetViews() ([]ruleSetView, error) {
	if err := a.EnsureBuiltinRuleSets(); err != nil {
		return nil, err
	}
	var sets []db.RuleSet
	if err := a.db.Order("id").Find(&sets).Error; err != nil {
		return nil, err
	}
	var items []db.RuleSetItem
	if err := a.db.Order("id").Find(&items).Error; err != nil {
		return nil, err
	}
	bySet := make(map[uint][]db.RuleSetItem, len(sets))
	for _, it := range items {
		bySet[it.RuleSetID] = append(bySet[it.RuleSetID], it)
	}
	used, err := a.ruleSetUsage()
	if err != nil {
		return nil, err
	}
	views := make([]ruleSetView, 0, len(sets))
	for _, s := range sets {
		view := ruleSetView{
			RuleSet:     s,
			UsedByRules: used[s.ID],
			Items:       make([]ruleSetItemView, 0, len(bySet[s.ID])),
		}
		for _, it := range bySet[s.ID] {
			view.Items = append(view.Items, ruleSetItemViewOf(it))
		}
		views = append(views, view)
	}
	return views, nil
}

// ruleSetUsage 统计各规则集被规则引用的条数。
func (a *API) ruleSetUsage() (map[uint]int, error) {
	var rows []struct {
		RuleSetID uint
		Total     int
	}
	if err := a.db.Model(&db.Rule{}).Select("rule_set_id, COUNT(*) AS total").
		Where("match_type = ? AND rule_set_id > 0", db.RuleMatchRuleSet).
		Group("rule_set_id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	used := make(map[uint]int, len(rows))
	for _, r := range rows {
		used[r.RuleSetID] = r.Total
	}
	return used, nil
}

const (
	// builtinDefaultItemRemark 内置规则集默认内容项备注（与用户自建内容项区分）。
	builtinDefaultItemRemark = "内置默认源"
	// legacyAntiADMihomoURL 旧版 anti-ad 的 mihomo 默认源，升级时仅同步未改动的默认内容项。
	legacyAntiADMihomoURL = "https://anti-ad.net/clash.yaml"
	// legacyAntiADDescription 旧版 anti-ad 的默认说明，升级时仅同步未改动的说明。
	legacyAntiADDescription = "anti-AD 广告拦截（sing-box 官方 .srs / mihomo 官方 clash.yaml）"
)

// EnsureBuiltinRuleSets 补齐内置规则集及其默认内容项，并同步旧库中未改动的默认内置源（幂等）。
func (a *API) EnsureBuiltinRuleSets() error {
	for _, def := range singbox.BuiltinRuleSets {
		mihomoURL, behavior, _ := singbox.BuiltinMihomoSource(def.Name)
		var set db.RuleSet
		err := a.db.Where("name = ?", def.Name).First(&set).Error
		if err == nil {
			if set.Builtin && def.Name == singbox.AntiADTag {
				if err := a.syncLegacyAntiAD(&set, def.Description, mihomoURL, behavior); err != nil {
					return err
				}
			}
			// 旧库升级兼容：为尚未打 builtin 标记的内置默认内容项补打标记，供重置默认精确恢复
			if set.Builtin {
				var builtinCount int64
				if err := a.db.Model(&db.RuleSetItem{}).
					Where("rule_set_id = ? AND builtin = ?", set.ID, true).
					Count(&builtinCount).Error; err != nil {
					return err
				}
				if builtinCount == 0 {
					if err := a.db.Model(&db.RuleSetItem{}).
						Where("rule_set_id = ? AND remark = ?", set.ID, builtinDefaultItemRemark).
						Update("builtin", true).Error; err != nil {
						return err
					}
				}
			}
			continue
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		set = db.RuleSet{Name: def.Name, Description: def.Description, Builtin: true}
		if err := a.db.Create(&set).Error; err != nil {
			return err
		}
		item := db.RuleSetItem{
			RuleSetID: set.ID, Remark: builtinDefaultItemRemark, SingBoxURL: def.SingBoxURL,
			MihomoURL: mihomoURL, MihomoBehavior: behavior, Enabled: true, Builtin: true,
		}
		if err := a.db.Create(&item).Error; err != nil {
			return err
		}
	}
	return nil
}

// syncLegacyAntiAD 把旧库中未改动的 anti-ad 默认说明与 clash.yaml 源同步为新版 .mrs 默认源，
// 用户手动改过的说明或自定义内容项保持不变。
func (a *API) syncLegacyAntiAD(set *db.RuleSet, description, mihomoURL, behavior string) error {
	if set.Description == legacyAntiADDescription {
		if err := a.db.Model(set).Update("description", description).Error; err != nil {
			return err
		}
	}
	return a.db.Model(&db.RuleSetItem{}).
		Where("rule_set_id = ? AND remark = ? AND mihomo_url = ?", set.ID, builtinDefaultItemRemark, legacyAntiADMihomoURL).
		Updates(map[string]any{"mihomo_url": mihomoURL, "mihomo_behavior": behavior}).Error
}

// HandleRuleSetCreate POST /api/rule-sets 新建规则集。
func (a *API) HandleRuleSetCreate(c *gin.Context) {
	var req ruleSetReq
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	set, err := a.createRuleSet(req)
	if err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	// 新建规则集本身还没有规则引用，热应用会比对出配置未变而直接返回，不重建内核
	a.applyThenOK(c, ruleSetView{RuleSet: set, Items: []ruleSetItemView{}})
}

// isBuiltinRuleSetName 判断名称是否与内置规则集冲突（内置规则集可能尚未落库）。
func isBuiltinRuleSetName(name string) bool {
	for _, def := range singbox.BuiltinRuleSets {
		if def.Name == name {
			return true
		}
	}
	return false
}

// createRuleSet 创建规则集（校验名称唯一且不与内置冲突）。
func (a *API) createRuleSet(req ruleSetReq) (db.RuleSet, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return db.RuleSet{}, fmt.Errorf("规则集名称不能为空")
	}
	// 内置规则集按需写入，未落库时同名判断会放过；先于字符校验挡住内置名称（含带感叹号的 geosite-geolocation-!cn）
	if isBuiltinRuleSetName(name) {
		return db.RuleSet{}, fmt.Errorf("规则集 %s 为内置名称，不可使用", name)
	}
	if !validTag(name) {
		return db.RuleSet{}, fmt.Errorf("名称只能包含字母、数字、下划线、点与短横线: %s", name)
	}
	var dup int64
	a.db.Model(&db.RuleSet{}).Where("name = ?", name).Count(&dup)
	if dup > 0 {
		return db.RuleSet{}, fmt.Errorf("规则集 %s 已存在", name)
	}
	set := db.RuleSet{Name: name, Description: strings.TrimSpace(req.Description)}
	if err := a.db.Create(&set).Error; err != nil {
		return db.RuleSet{}, fmt.Errorf("创建规则集失败: %w", err)
	}
	return set, nil
}

// HandleRuleSetUpdate PUT /api/rule-sets/:id 更新规则集名称/说明（重命名同步改引用无需处理，引用按 ID）。
func (a *API) HandleRuleSetUpdate(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var req ruleSetReq
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if err := a.updateRuleSet(id, req); err != nil {
		failStatusErr(c, err)
		return
	}
	// 规则集名称是内核规则集 tag，被规则引用时必须重建
	a.applyThenOK(c, gin.H{"updated": id})
}

// updateRuleSet 按 ID 更新规则集名称与说明。
func (a *API) updateRuleSet(id uint, req ruleSetReq) error {
	var set db.RuleSet
	if err := a.db.First(&set, id).Error; err != nil {
		return &statusErr{http.StatusNotFound, "规则集不存在"}
	}
	updates := map[string]any{"description": strings.TrimSpace(req.Description)}
	if name := strings.TrimSpace(req.Name); name != "" && name != set.Name {
		if set.Builtin {
			return &statusErr{http.StatusBadRequest, "内置规则集名称不可修改"}
		}
		// 与创建同口径先挡住内置名：内置默认源按名字补齐，被冒名后该内置规则集永远补不回来
		if isBuiltinRuleSetName(name) {
			return &statusErr{http.StatusBadRequest, "规则集 " + name + " 为内置名称，不可使用"}
		}
		if !validTag(name) {
			return &statusErr{http.StatusBadRequest, "名称只能包含字母、数字、下划线、点与短横线: " + name}
		}
		var dup int64
		a.db.Model(&db.RuleSet{}).Where("name = ? AND id <> ?", name, id).Count(&dup)
		if dup > 0 {
			return &statusErr{http.StatusBadRequest, "规则集 " + name + " 已存在"}
		}
		updates["name"] = name
	}
	if err := a.db.Model(&set).Updates(updates).Error; err != nil {
		return &statusErr{http.StatusInternalServerError, "保存规则集失败: " + err.Error()}
	}
	return nil
}

// HandleRuleSetDelete DELETE /api/rule-sets/:id 删除规则集（内置或有规则引用时拒绝）。
func (a *API) HandleRuleSetDelete(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := a.deleteRuleSet(id); err != nil {
		failStatusErr(c, err)
		return
	}
	a.applyThenOK(c, deletedResp{Deleted: id})
}

// deleteRuleSet 按 ID 删除规则集（内置或仍被规则引用时拒绝）。
func (a *API) deleteRuleSet(id uint) error {
	return a.db.Transaction(func(tx *gorm.DB) error {
		var set db.RuleSet
		if err := tx.First(&set, id).Error; err != nil {
			return &statusErr{http.StatusNotFound, "规则集不存在"}
		}
		if set.Builtin {
			return &statusErr{http.StatusBadRequest, "内置规则集不可删除，可切换其内容项来源"}
		}
		var usedCount int64
		if err := tx.Model(&db.Rule{}).
			Where("match_type = ? AND rule_set_id = ?", db.RuleMatchRuleSet, id).
			Count(&usedCount).Error; err != nil {
			return &statusErr{http.StatusInternalServerError, "查询引用失败: " + err.Error()}
		}
		if usedCount > 0 {
			return &statusErr{http.StatusBadRequest, fmt.Sprintf("该规则集被 %d 条规则引用，请先修改或删除这些规则", usedCount)}
		}
		if err := tx.Where("rule_set_id = ?", id).Delete(&db.RuleSetItem{}).Error; err != nil {
			return &statusErr{http.StatusInternalServerError, "删除规则集失败: " + err.Error()}
		}
		if err := tx.Delete(&db.RuleSet{}, id).Error; err != nil {
			return &statusErr{http.StatusInternalServerError, "删除规则集失败: " + err.Error()}
		}
		return nil
	})
}

// HandleRuleSetItemsList GET /api/rule-sets/:id/items 规则集内容项列表。
func (a *API) HandleRuleSetItemsList(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	views, err := a.ruleSetItemViews(id)
	if err != nil {
		Fail(c, http.StatusInternalServerError, "查询内容项失败: "+err.Error())
		return
	}
	OK(c, views)
}

// ruleSetItemViews 查询某规则集的内容项视图。
func (a *API) ruleSetItemViews(setID uint) ([]ruleSetItemView, error) {
	var items []db.RuleSetItem
	if err := a.db.Where("rule_set_id = ?", setID).Order("id").Find(&items).Error; err != nil {
		return nil, err
	}
	views := make([]ruleSetItemView, 0, len(items))
	for _, it := range items {
		views = append(views, ruleSetItemViewOf(it))
	}
	return views, nil
}

// HandleRuleSetItemCreate POST /api/rule-sets/:id/items 新增内容项。
func (a *API) HandleRuleSetItemCreate(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var req ruleSetItemReq
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	view, err := a.createRuleSetItem(id, req)
	if err != nil {
		failStatusErr(c, err)
		return
	}
	a.applyThenOK(c, view)
}

// createRuleSetItem 为规则集新增内容项；Enabled 为 true 时同事务停用同规则集其它内容项。
func (a *API) createRuleSetItem(setID uint, req ruleSetItemReq) (ruleSetItemView, error) {
	var set db.RuleSet
	if err := a.db.First(&set, setID).Error; err != nil {
		return ruleSetItemView{}, &statusErr{http.StatusNotFound, "规则集不存在"}
	}
	item := db.RuleSetItem{RuleSetID: setID}
	if err := a.applyRuleSetItem(&item, req); err != nil {
		return ruleSetItemView{}, &statusErr{http.StatusBadRequest, err.Error()}
	}
	err := a.db.Transaction(func(tx *gorm.DB) error {
		if item.Enabled {
			if err := tx.Model(&db.RuleSetItem{}).Where("rule_set_id = ?", setID).
				Update("enabled", false).Error; err != nil {
				return err
			}
		}
		return tx.Create(&item).Error
	})
	if err != nil {
		return ruleSetItemView{}, &statusErr{http.StatusInternalServerError, "创建内容项失败: " + err.Error()}
	}
	return ruleSetItemViewOf(item), nil
}

// HandleRuleSetItemUpdate PUT /api/rule-sets/items/:itemId 更新内容项（含切换启用）。
func (a *API) HandleRuleSetItemUpdate(c *gin.Context) {
	itemID, ok := idParam(c)
	if !ok {
		return
	}
	var req ruleSetItemReq
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	view, err := a.updateRuleSetItem(itemID, req)
	if err != nil {
		failStatusErr(c, err)
		return
	}
	a.applyThenOK(c, view)
}

// updateRuleSetItem 按 ID 更新内容项；Enabled 为 true 时同事务停用同规则集其它内容项，
// 若停用当前唯一启用项且规则集仍被启用中的路由规则引用则拒绝，防止内核因无可用源而重建失败。
func (a *API) updateRuleSetItem(itemID uint, req ruleSetItemReq) (ruleSetItemView, error) {
	var item db.RuleSetItem
	if err := a.db.First(&item, itemID).Error; err != nil {
		return ruleSetItemView{}, &statusErr{http.StatusNotFound, "内容项不存在"}
	}
	wasEnabled := item.Enabled
	if err := a.applyRuleSetItem(&item, req); err != nil {
		return ruleSetItemView{}, &statusErr{http.StatusBadRequest, err.Error()}
	}
	if wasEnabled && !item.Enabled {
		var activeRules int64
		if err := a.db.Model(&db.Rule{}).
			Where("match_type = ? AND rule_set_id = ? AND enabled = ?", db.RuleMatchRuleSet, item.RuleSetID, true).
			Count(&activeRules).Error; err != nil {
			return ruleSetItemView{}, &statusErr{http.StatusInternalServerError, "查询规则引用失败: " + err.Error()}
		}
		if activeRules > 0 {
			return ruleSetItemView{}, &statusErr{
				http.StatusBadRequest,
				fmt.Sprintf("该规则集正被 %d 条启用中的路由规则引用，不可停用唯一启用来源；请改启其它内容项或先停用相关规则", activeRules),
			}
		}
	}
	err := a.db.Transaction(func(tx *gorm.DB) error {
		if item.Enabled {
			if err := tx.Model(&db.RuleSetItem{}).
				Where("rule_set_id = ? AND id <> ?", item.RuleSetID, item.ID).
				Update("enabled", false).Error; err != nil {
				return err
			}
		}
		return tx.Save(&item).Error
	})
	if err != nil {
		return ruleSetItemView{}, &statusErr{http.StatusInternalServerError, "保存内容项失败: " + err.Error()}
	}
	return ruleSetItemViewOf(item), nil
}

// HandleRuleSetItemDelete DELETE /api/rule-sets/items/:itemId 删除内容项（至少保留一条）。
func (a *API) HandleRuleSetItemDelete(c *gin.Context) {
	itemID, ok := idParam(c)
	if !ok {
		return
	}
	if err := a.deleteRuleSetItem(itemID); err != nil {
		failStatusErr(c, err)
		return
	}
	a.applyThenOK(c, deletedResp{Deleted: itemID})
}

// deleteRuleSetItem 按 ID 删除内容项（至少保留一条，删掉启用项时补启最早含 singBoxUrl 的项）。
func (a *API) deleteRuleSetItem(itemID uint) error {
	var item db.RuleSetItem
	if err := a.db.First(&item, itemID).Error; err != nil {
		return &statusErr{http.StatusNotFound, "内容项不存在"}
	}
	var total int64
	a.db.Model(&db.RuleSetItem{}).Where("rule_set_id = ?", item.RuleSetID).Count(&total)
	if total <= 1 {
		return &statusErr{http.StatusBadRequest, "每个规则集至少保留一条内容项"}
	}
	if err := a.db.Delete(&db.RuleSetItem{}, itemID).Error; err != nil {
		return &statusErr{http.StatusInternalServerError, "删除内容项失败: " + err.Error()}
	}
	// 删掉的是启用项时，把最早的一条补为启用；必须挑有 sing-box 源的那条，
	// 否则会被提升出一条服务端无法加载的规则集（空 URL 直接让内核起不来）
	if item.Enabled {
		var candidates []db.RuleSetItem
		if err := a.db.Where("rule_set_id = ? AND sing_box_url <> ?", item.RuleSetID, "").
			Order("id").Find(&candidates).Error; err != nil {
			return &statusErr{http.StatusInternalServerError, "查询内容项失败: " + err.Error()}
		}
		if len(candidates) > 0 {
			if err := a.db.Model(&db.RuleSetItem{}).Where("id = ?", candidates[0].ID).
				Update("enabled", true).Error; err != nil {
				return &statusErr{http.StatusInternalServerError, "切换启用内容项失败: " + err.Error()}
			}
		}
	}
	return nil
}

// applyRuleSetItem 把请求字段应用到内容项并校验地址与行为。
func (a *API) applyRuleSetItem(item *db.RuleSetItem, req ruleSetItemReq) error {
	item.Remark = strings.TrimSpace(req.Remark)
	item.SingBoxURL = strings.TrimSpace(req.SingBoxURL)
	item.MihomoURL = strings.TrimSpace(req.MihomoURL)
	item.MihomoBehavior = req.MihomoBehavior
	item.Enabled = req.Enabled
	if item.SingBoxURL == "" && item.MihomoURL == "" {
		return fmt.Errorf("sing-box 与 mihomo 源地址至少填一个")
	}
	// 规则在服务端也要生效（内核跑在面板进程里），缺少 sing-box 源会让配置生成出无效规则集
	if item.Enabled && item.SingBoxURL == "" {
		return fmt.Errorf("启用中的内容项必须填写 sing-box 源地址（.srs），否则服务端内核无法加载该规则集")
	}
	for _, u := range []string{item.SingBoxURL, item.MihomoURL} {
		if u != "" && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			return fmt.Errorf("源地址须以 http:// 或 https:// 开头: %s", u)
		}
	}
	if item.MihomoBehavior == "" {
		item.MihomoBehavior = "domain"
	}
	if !slices.Contains(mihomoBehaviors, item.MihomoBehavior) {
		return fmt.Errorf("mihomo 行为不支持: %s（可选 domain/ipcidr/classical）", item.MihomoBehavior)
	}
	return nil
}

// ruleSetItemViewOf 内容项转视图。
func ruleSetItemViewOf(it db.RuleSetItem) ruleSetItemView {
	return ruleSetItemView{
		ID: it.ID, Remark: it.Remark, SingBoxURL: it.SingBoxURL,
		MihomoURL: it.MihomoURL, MihomoBehavior: it.MihomoBehavior, Enabled: it.Enabled,
	}
}

// ruleSetSourceOf 查询规则集启用中的内容项（配置生成用）。
func (a *API) ruleSetSourceOf(setID uint) (*singbox.RuleSetSource, error) {
	var set db.RuleSet
	if err := a.db.First(&set, setID).Error; err != nil {
		return nil, fmt.Errorf("规则集不存在: %d", setID)
	}
	var item db.RuleSetItem
	if err := a.db.Where("rule_set_id = ? AND enabled = ?", setID, true).First(&item).Error; err != nil {
		return nil, fmt.Errorf("规则集 %s 没有启用中的内容项", set.Name)
	}
	return &singbox.RuleSetSource{
		Tag: set.Name, URL: item.SingBoxURL,
		MihomoURL: item.MihomoURL, MihomoBehavior: item.MihomoBehavior,
	}, nil
}

// ---------- 规则集 AI 工具 ----------

// registerRuleSetAITools 注册规则集与内容项相关的查询与写操作 AI 工具。
func (a *API) registerRuleSetAITools() {
	a.ai.Register(ai.Tool{
		Name:        "list_rule_sets",
		Defer:       true,
		Description: "列出全部规则集（含 sing-box 与 mihomo 源地址内容项、启用项与是否被规则引用）",
		Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
		Exec: func(_ context.Context, _ json.RawMessage) (any, error) {
			return a.ruleSetViews()
		},
	})
	a.registerModify(ai.Tool{
		Name:        "create_rule_set",
		Defer:       true,
		Description: "创建自定义规则集（不能与内置规则集同名；创建后需调用 create_rule_set_item 添加至少一条源地址内容项）",
		Parameters: toolParams(map[string]any{
			"name":        toolProp("string", "规则集 tag（字母/数字/下划线/点/短横线）"),
			"description": toolProp("string", "规则集说明"),
		}, "name"),
		Exec: func(_ context.Context, args json.RawMessage) (any, error) {
			var req ruleSetReq
			if err := decodeToolArgs(args, &req); err != nil {
				return nil, err
			}
			set, err := a.createRuleSet(req)
			if err != nil {
				return nil, err
			}
			return ruleSetView{RuleSet: set, Items: []ruleSetItemView{}}, nil
		},
	})
	a.registerModify(ai.Tool{
		Name:        "update_rule_set",
		Defer:       true,
		Description: "按 ID 更新规则集名称与说明（不可重命名为内置规则集名称；名称即内核规则集 tag，保存后立即热应用）",
		Parameters: toolParams(map[string]any{
			"id":          toolProp("integer", "规则集 ID"),
			"name":        toolProp("string", "规则集 tag"),
			"description": toolProp("string", "规则集说明"),
		}, "id"),
		Exec: func(_ context.Context, args json.RawMessage) (any, error) {
			var req ruleSetReq
			var arg idArg
			if err := decodeToolArgs(args, &req); err != nil {
				return nil, err
			}
			if err := decodeToolArgs(args, &arg); err != nil {
				return nil, err
			}
			if err := a.updateRuleSet(arg.ID, req); err != nil {
				return nil, err
			}
			return gin.H{"updated": arg.ID}, nil
		},
	})
	a.registerModify(ai.Tool{
		Name:         "delete_rule_set",
		Defer:        true,
		Description:  "按 ID 删除自定义规则集（内置规则集或仍被路由规则引用的规则集不可删除）",
		Parameters:   toolParams(map[string]any{"id": toolProp("integer", "规则集 ID")}, "id"),
		NeedsConfirm: true,
		Exec: func(_ context.Context, args json.RawMessage) (any, error) {
			var arg idArg
			if err := decodeToolArgs(args, &arg); err != nil {
				return nil, err
			}
			if err := a.deleteRuleSet(arg.ID); err != nil {
				return nil, err
			}
			return deletedResp{Deleted: arg.ID}, nil
		},
	})
	a.registerModify(ai.Tool{
		Name:        "create_rule_set_item",
		Defer:       true,
		Description: "为规则集新增内容项（一个规则集只启用一条内容项；enabled=true 时会自动停用同规则集其它项，且启用项必须填写 singBoxUrl(.srs) 以供服务端内核加载）",
		Parameters: toolParams(map[string]any{
			"ruleSetId":      toolProp("integer", "规则集 ID"),
			"remark":         toolProp("string", "备注（如镜像源名称）"),
			"singBoxUrl":     toolProp("string", "sing-box 规则集源 URL（.srs，启用项必填）"),
			"mihomoUrl":      toolProp("string", "mihomo 规则集源 URL（.mrs / .yaml）"),
			"mihomoBehavior": toolProp("string", "mihomo 行为（缺省 domain）", mihomoBehaviors...),
			"enabled":        toolProp("boolean", "是否立即启用该内容项"),
		}, "ruleSetId"),
		Exec: func(_ context.Context, args json.RawMessage) (any, error) {
			var arg struct {
				RuleSetID uint `json:"ruleSetId"`
			}
			var req ruleSetItemReq
			if err := decodeToolArgs(args, &arg); err != nil {
				return nil, err
			}
			if err := decodeToolArgs(args, &req); err != nil {
				return nil, err
			}
			return a.createRuleSetItem(arg.RuleSetID, req)
		},
	})
	a.registerModify(ai.Tool{
		Name:  "update_rule_set_item",
		Defer: true,
		Description: "按内容项 ID 更新规则集内容项（整块替换：修改前请先调用 list_rule_sets 保留原 remark、singBoxUrl、mihomoUrl、mihomoBehavior 与 enabled；" +
			"enabled=true 时自动停用同规则集其它项，且启用项必须含 singBoxUrl）",
		Parameters: toolParams(map[string]any{
			"id":             toolProp("integer", "内容项 ID"),
			"remark":         toolProp("string", "备注"),
			"singBoxUrl":     toolProp("string", "sing-box 规则集源 URL"),
			"mihomoUrl":      toolProp("string", "mihomo 规则集源 URL"),
			"mihomoBehavior": toolProp("string", "mihomo 行为", mihomoBehaviors...),
			"enabled":        toolProp("boolean", "是否启用该内容项"),
		}, "id"),
		Exec: func(_ context.Context, args json.RawMessage) (any, error) {
			var arg idArg
			var req ruleSetItemReq
			if err := decodeToolArgs(args, &arg); err != nil {
				return nil, err
			}
			if err := decodeToolArgs(args, &req); err != nil {
				return nil, err
			}
			return a.updateRuleSetItem(arg.ID, req)
		},
	})
	a.registerModify(ai.Tool{
		Name:         "delete_rule_set_item",
		Defer:        true,
		Description:  "按内容项 ID 删除规则集内容项（每个规则集至少保留一条；删掉启用项时会自动补启最早含 singBoxUrl 的项）",
		Parameters:   toolParams(map[string]any{"id": toolProp("integer", "内容项 ID")}, "id"),
		NeedsConfirm: true,
		Exec: func(_ context.Context, args json.RawMessage) (any, error) {
			var arg idArg
			if err := decodeToolArgs(args, &arg); err != nil {
				return nil, err
			}
			if err := a.deleteRuleSetItem(arg.ID); err != nil {
				return nil, err
			}
			return deletedResp{Deleted: arg.ID}, nil
		},
	})
}
