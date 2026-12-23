package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"proxy-ui/internal/ai"
	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
)

// inboundView 入站响应视图：连接层配置 + 用户数 + 弱配置警示。
// 用户统一在「订阅用户」页管理，入站视图只给出其下用户数量。
type inboundView struct {
	ID         uint            `json:"id"`         // 主键
	ServerID   uint            `json:"serverId"`   // 所属服务器，0 = 本机
	ServerName string          `json:"serverName"` // 服务器名称（本机为空）
	Name       string          `json:"name"`       // 名称（内核入站 tag）
	Protocol   string          `json:"protocol"`   // 协议
	Listen     string          `json:"listen"`     // 监听地址
	ListenPort int             `json:"listenPort"` // 监听端口
	Enabled    bool            `json:"enabled"`    // 是否启用
	Config     json.RawMessage `json:"config"`     // 连接层配置（对象，不含用户凭据）
	Warnings   []string        `json:"warnings"`   // 弱配置警示
	UserCount  int64           `json:"userCount"`  // 该入站下的用户数
	CreatedAt  time.Time       `json:"createdAt"`  // 创建时间
	UpdatedAt  time.Time       `json:"updatedAt"`  // 更新时间
}

// inboundReq 创建/更新入站请求；Config 为空时按协议填默认值，ListenPort 为空时取随机空闲端口。
type inboundReq struct {
	ServerID   *uint           `json:"serverId"`   // 所属服务器，缺省 0（本机）
	Name       string          `json:"name"`       // 名称，空时按 协议-序号 生成
	Protocol   string          `json:"protocol"`   // 协议
	Listen     string          `json:"listen"`     // 监听地址，空时默认双栈
	ListenPort int             `json:"listenPort"` // 监听端口，0 时随机
	Enabled    *bool           `json:"enabled"`    // 是否启用，缺省 true
	Config     json.RawMessage `json:"config"`     // 连接层配置 JSON
}

// HandleInboundsList GET /api/inbounds 入站列表（支持 page/pageSize/all 分页与 serverId 过滤）。
func (a *API) HandleInboundsList(c *gin.Context) {
	var serverID *uint
	if raw := c.Query("serverId"); raw != "" {
		id, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			Fail(c, http.StatusBadRequest, "参数错误: 非法的 serverId")
			return
		}
		value := uint(id)
		serverID = &value
	}
	res, err := a.inboundViewsPage(parsePageQuery(c), serverID)
	if err != nil {
		Fail(c, http.StatusInternalServerError, "查询入站列表失败: "+err.Error())
		return
	}
	OK(c, res)
}

// inboundViews 查询全部入站并组装视图（AI 工具等内部调用）。
func (a *API) inboundViews() ([]inboundView, error) {
	res, err := a.inboundViewsPage(pageQuery{Page: 1, All: true}, nil)
	if err != nil {
		return nil, err
	}
	return res.Items, nil
}

// inboundViewsPage 分页查询入站并组装视图。
func (a *API) inboundViewsPage(q pageQuery, serverID *uint) (pageResp[inboundView], error) {
	scope := func(tx *gorm.DB) *gorm.DB {
		if serverID != nil {
			return tx.Where("server_id = ?", *serverID)
		}
		return tx
	}
	var total, enabledTotal int64
	if err := scope(a.db.Model(&db.Inbound{})).Count(&total).Error; err != nil {
		return pageResp[inboundView]{}, err
	}
	if err := scope(a.db.Model(&db.Inbound{})).Where("enabled = ?", true).Count(&enabledTotal).Error; err != nil {
		return pageResp[inboundView]{}, err
	}
	query := scope(a.db.Order("id"))
	if !q.All {
		query = query.Offset((q.Page - 1) * q.PageSize).Limit(q.PageSize)
	}
	var records []db.Inbound
	if err := query.Find(&records).Error; err != nil {
		return pageResp[inboundView]{}, err
	}
	views := make([]inboundView, 0, len(records))
	if len(records) > 0 {
		ids := make([]uint, 0, len(records))
		for _, r := range records {
			ids = append(ids, r.ID)
		}
		counts, err := a.inboundUserCounts(ids...)
		if err != nil {
			return pageResp[inboundView]{}, err
		}
		for _, in := range records {
			views = append(views, a.inboundToView(in, counts[in.ID]))
		}
	}
	pageSize := q.PageSize
	if q.All {
		pageSize = len(views)
	}
	return pageResp[inboundView]{
		Items:        views,
		Total:        total,
		Page:         q.Page,
		PageSize:     pageSize,
		EnabledTotal: &enabledTotal,
	}, nil
}

// inboundUserCounts 分组统计各入站下的用户数（键为入站 ID）；传入 ids 时仅统计指定入站。
func (a *API) inboundUserCounts(ids ...uint) (map[uint]int64, error) {
	var rows []struct {
		InboundID uint
		Count     int64
	}
	query := a.db.Model(&db.InboundUser{}).Select("inbound_id, COUNT(*) AS count")
	if len(ids) > 0 {
		query = query.Where("inbound_id IN ?", ids)
	}
	if err := query.Group("inbound_id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	counts := make(map[uint]int64, len(rows))
	for _, r := range rows {
		counts[r.InboundID] = r.Count
	}
	return counts, nil
}

// inboundUserCount 统计单个入站下的用户数。
func (a *API) inboundUserCount(inboundID uint) (int64, error) {
	var count int64
	if err := a.db.Model(&db.InboundUser{}).Where("inbound_id = ?", inboundID).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// HandleInboundCreate POST /api/inbounds 创建入站（空配置填默认值，端口默认随机空闲端口）。
func (a *API) HandleInboundCreate(c *gin.Context) {
	var req inboundReq
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	view, err := a.createInbound(req)
	if err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	a.applyThenOK(c, view)
}

// inboundPortCheckResp 远程入站端口预检结果。
type inboundPortCheckResp struct {
	Protocol  string `json:"protocol"`  // 协议
	Port      int    `json:"port"`      // 监听端口
	Checked   bool   `json:"checked"`   // 是否执行了 TCP 探测（UDP 专有协议无法探测）
	Reachable bool   `json:"reachable"` // 端口是否可达
	Message   string `json:"message"`   // 结果说明
}

// udpOnlyProtocols 纯 UDP 传输协议：无法用 TCP 探测端口连通性。
var udpOnlyProtocols = map[string]bool{"hysteria2": true, "tuic": true}

// HandleInboundCheckPort POST /api/inbounds/:id/check-port 从主控探测远程入站端口是否可达。
// 本机入站无需预检；UDP 专有协议返回 checked=false，由前端提示手动确认防火墙。
func (a *API) HandleInboundCheckPort(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in db.Inbound
	if err := a.db.First(&in, id).Error; err != nil {
		Fail(c, http.StatusNotFound, "入站不存在")
		return
	}
	resp := inboundPortCheckResp{Protocol: in.Protocol, Port: in.ListenPort}
	if in.ServerID == 0 {
		resp.Reachable = true
		resp.Message = "本机入站无需预检"
		OK(c, resp)
		return
	}
	var server db.Server
	if err := a.db.First(&server, in.ServerID).Error; err != nil {
		Fail(c, http.StatusNotFound, "服务器不存在")
		return
	}
	if udpOnlyProtocols[in.Protocol] {
		resp.Message = "UDP 端口无法自动探测，请确认节点防火墙与云安全组已放行该端口"
		OK(c, resp)
		return
	}
	resp.Checked = true
	addr := net.JoinHostPort(server.Host, strconv.Itoa(in.ListenPort))
	conn, err := net.DialTimeout("tcp", addr, 4*time.Second)
	if err != nil {
		resp.Message = fmt.Sprintf("从主控连接 %s 失败，请检查节点防火墙与云安全组是否放行该端口", addr)
		OK(c, resp)
		return
	}
	_ = conn.Close()
	resp.Reachable = true
	resp.Message = "端口可达"
	OK(c, resp)
}

// HandleInboundTemplate GET /api/inbounds/template/:protocol 按协议返回默认连接层配置模板
// （VLESS 含预生成的 Reality 密钥材料、Shadowsocks 含随机 PSK）。新建弹框的默认值以此端点
// 为单一来源，前端不再自带一份默认配置。
func (a *API) HandleInboundTemplate(c *gin.Context) {
	protocol := c.Param("protocol")
	if !supportedProtocol(protocol) {
		Fail(c, http.StatusBadRequest, "不支持的入站协议: "+protocol)
		return
	}
	cfg, err := singbox.NewTemplateConfig(protocol)
	if err != nil {
		Fail(c, http.StatusInternalServerError, "生成默认配置失败: "+err.Error())
		return
	}
	OK(c, gin.H{"config": cfg})
}

// HandleInboundGet GET /api/inbounds/:id 入站详情。
func (a *API) HandleInboundGet(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in db.Inbound
	if err := a.db.First(&in, id).Error; err != nil {
		Fail(c, http.StatusNotFound, "入站不存在")
		return
	}
	count, err := a.inboundUserCount(in.ID)
	if err != nil {
		Fail(c, http.StatusInternalServerError, "查询用户数失败: "+err.Error())
		return
	}
	OK(c, a.inboundToView(in, count))
}

// HandleInboundUpdate PUT /api/inbounds/:id 更新入站（全量替换请求给出的字段）。
func (a *API) HandleInboundUpdate(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var req inboundReq
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	view, err := a.updateInbound(id, req)
	if err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	a.applyThenOK(c, view)
}

// HandleInboundSetEnabled PATCH /api/inbounds/:id/enabled 启停入站。
func (a *API) HandleInboundSetEnabled(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var req enabledReq
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	var in db.Inbound
	if err := a.db.First(&in, id).Error; err != nil {
		Fail(c, http.StatusNotFound, "入站不存在")
		return
	}
	if err := a.db.Model(&in).Update("enabled", req.Enabled).Error; err != nil {
		Fail(c, http.StatusInternalServerError, "更新入站状态失败: "+err.Error())
		return
	}
	in.Enabled = req.Enabled
	count, _ := a.inboundUserCount(in.ID)
	a.applyThenOK(c, a.inboundToView(in, count))
}

// HandleInboundDelete DELETE /api/inbounds/:id 删除入站（连同其用户与订阅绑定）。
func (a *API) HandleInboundDelete(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := a.deleteInbound(id); err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	a.applyThenOK(c, deletedResp{Deleted: id})
}

// applyInboundReq 把请求字段应用到入站：归一化连接层配置、校验协议/端口/名称唯一性与证书引用。
// applyInboundReq 把请求字段应用到入站；返回是否需要重建该入站下的 Shadowsocks 用户密钥
// （方法变更时密钥长度不符，必须在保存成功后整体重建）。所有校验通过后才写库。
func (a *API) applyInboundReq(in *db.Inbound, req inboundReq, id uint, origProtocol, origName string) (bool, error) {
	if req.ServerID != nil {
		if *req.ServerID != 0 {
			var count int64
			if err := a.db.Model(&db.Server{}).Where("id = ?", *req.ServerID).Count(&count).Error; err != nil {
				return false, fmt.Errorf("校验服务器失败: %w", err)
			}
			if count == 0 {
				return false, fmt.Errorf("服务器不存在: %d", *req.ServerID)
			}
		}
		in.ServerID = *req.ServerID
	}
	if req.Protocol != "" {
		in.Protocol = req.Protocol
	}
	if req.Name != "" {
		in.Name = req.Name
	}
	if req.Listen != "" {
		if !validListen(req.Listen) {
			return false, fmt.Errorf("监听地址不合法: %s", req.Listen)
		}
		in.Listen = req.Listen
	}
	if in.Listen == "" {
		in.Listen = singbox.DefaultListen
	}
	if req.Enabled != nil {
		in.Enabled = *req.Enabled
	}
	if in.Protocol == "" {
		return false, fmt.Errorf("协议不能为空")
	}
	if !supportedProtocol(in.Protocol) {
		return false, fmt.Errorf("不支持的入站协议: %s", in.Protocol)
	}
	if in.Name == "" {
		in.Name = a.uniqueInboundName(in.Protocol, id)
	}
	// 端口：显式给出则校验，否则分配随机空闲端口（项目不用 443 做默认值）
	if req.ListenPort != 0 {
		if req.ListenPort < 1 || req.ListenPort > 65535 {
			return false, fmt.Errorf("监听端口需在 1-65535 之间")
		}
		in.ListenPort = req.ListenPort
	} else if in.ListenPort == 0 {
		port, err := a.allocateInboundPort(in.Protocol, in.ServerID, id)
		if err != nil {
			return false, err
		}
		in.ListenPort = port
	}
	rawCfg := string(req.Config)
	if rawCfg == "" && id != 0 {
		if in.Protocol != origProtocol {
			return false, fmt.Errorf("变更协议时需同时提供完整配置")
		}
		rawCfg = in.Config
	}
	cfg, err := singbox.ParseInboundConfig(in.Protocol, rawCfg)
	if err != nil {
		return false, err
	}
	// Reality 缺私钥会让内核拒绝启动：保存时补齐（经归一化落库，后续重建复用同一密钥）
	if err := singbox.CompleteRealityKeys(cfg); err != nil {
		return false, err
	}
	if err := singbox.ValidateInboundStream(cfg); err != nil {
		return false, err
	}
	// Shadowsocks-2022 的入站 PSK 与各用户密钥长度都取决于方法：方法变更或首次配置时
	// 必须重新生成，否则内核会以 bad key 拒绝启动（多用户模式下 PSK 还要下发给客户端）。
	// 这里只做校验与内存内赋值；真正落库在全部校验通过之后（见 commitSSKeys），
	// 避免一次被拒绝的编辑把用户密钥改坏、进而让内核起不来。
	ssRegen := false
	if ss, ok := cfg.(*singbox.ShadowsocksConfig); ok {
		regen, err := a.prepareSSKeys(in.ID, ss, id != 0)
		if err != nil {
			return false, err
		}
		ssRegen = regen
	}
	if tls := singbox.InboundTLS(cfg); tls != nil && tls.CertMode == singbox.CertModeManaged && tls.CertID != 0 {
		var cert db.Certificate
		if err := a.db.First(&cert, tls.CertID).Error; err != nil {
			return false, fmt.Errorf("引用的证书不存在: %d", tls.CertID)
		}
		if in.ServerID != 0 && cert.Mode == singbox.CertModePath {
			return false, fmt.Errorf("证书 %s 为路径引用（主控本机路径），远程服务器入站不能使用；请在入站 TLS 中直接填写节点上的证书路径", cert.Name)
		}
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return false, fmt.Errorf("归一化入站配置失败: %w", err)
	}
	in.Config = string(raw)

	var dup int64
	a.db.Model(&db.Inbound{}).Where("name = ? AND id <> ?", in.Name, id).Count(&dup)
	if dup > 0 {
		return false, fmt.Errorf("名称 %s 已存在", in.Name)
	}
	if in.Name != origName {
		// direct / block 是内核与规则动作的保留 tag；入站名会作为客户端节点 tag，占用后
		// 客户端订阅会出现同名出站或拦截语义冲突
		if in.Name == db.OutboundTypeDirect || in.Name == singbox.OutboundBlock {
			return false, fmt.Errorf("名称 %s 为内置动作保留字，请换一个名称", in.Name)
		}
		// 入站名与用户名共用流量表的键：改成某个已有用户的名字会让两者用量互相覆盖
		var userClash int64
		a.db.Model(&db.InboundUser{}).Where("name = ?", in.Name).Count(&userClash)
		if userClash > 0 {
			return false, fmt.Errorf("名称 %s 与已有用户名冲突，请换一个", in.Name)
		}
		// 入站名会作为客户端节点 tag 参与策略组成员，必须与出站/策略组共享唯一命名空间
		var outboundClash, groupClash int64
		a.db.Model(&db.Outbound{}).Where("name = ?", in.Name).Count(&outboundClash)
		a.db.Model(&db.PolicyGroup{}).Where("name = ?", in.Name).Count(&groupClash)
		if outboundClash > 0 || groupClash > 0 {
			return false, fmt.Errorf("名称 %s 与出站或策略组同名，请换一个", in.Name)
		}
	}
	a.db.Model(&db.Inbound{}).Where("listen_port = ? AND server_id = ? AND id <> ?", in.ListenPort, in.ServerID, id).Count(&dup)
	if dup > 0 {
		return false, fmt.Errorf("端口 %d 已被本服务器上的其它入站占用", in.ListenPort)
	}
	return ssRegen, nil
}

// parseSSConfig 从入站连接层配置里取 Shadowsocks 方法（非 SS 协议返回 false）。
func parseSSConfig(raw string) (string, bool) {
	cfg, err := singbox.ParseInboundConfig(singbox.ProtoShadowsocks, raw)
	if err != nil {
		return "", false
	}
	ss, ok := cfg.(*singbox.ShadowsocksConfig)
	if !ok {
		return "", false
	}
	return ss.Method, true
}

// prepareSSKeys 校验 Shadowsocks-2022 方法是否支持多用户，并在需要时于内存中补出/更新 PSK，
// 返回是否需要重建用户密钥（真正落库由 commitSSKeys 在全部校验通过后执行）。
func (a *API) prepareSSKeys(inboundID uint, cfg *singbox.ShadowsocksConfig, existing bool) (bool, error) {
	method := cfg.Method
	if method == "" {
		method = "2022-blake3-aes-128-gcm"
	}
	if !singbox.SSMethodMultiUser(method) {
		return false, fmt.Errorf("Shadowsocks 多用户模式只支持 2022-blake3-aes-128-gcm 与 2022-blake3-aes-256-gcm")
	}
	cfg.Method = method
	want, _ := singbox.SSKeyLength(method)
	regenUsers := false
	switch {
	case !existing:
		// 新建：PSK 必须现生成（用户密钥由 createUser 按方法生成）
	case keyLen(cfg.PSK) != want:
		regenUsers = true // 方法变了（或历史数据长度不符），用户密钥要跟着重建
	}
	if cfg.PSK == "" || regenUsers {
		psk, err := singbox.NewSSKey(method)
		if err != nil {
			return false, err
		}
		cfg.PSK = psk
	}
	if regenUsers || !existing {
		return regenUsers, nil
	}
	// PSK 未变时也要确认现有用户密钥长度与方法一致（例如数据曾被改坏）
	var users []db.InboundUser
	if err := a.db.Where("inbound_id = ?", inboundID).Find(&users).Error; err != nil {
		return false, err
	}
	for _, u := range users {
		cred, err := singbox.ParseCredential(singbox.ProtoShadowsocks, u.Credential)
		if err != nil || keyLen(cred.Password) != want {
			return true, nil
		}
	}
	return false, nil
}

// commitSSKeys 在入站保存成功后重建该入站下全部用户的 Shadowsocks 密钥（方法变更场景）。
func (a *API) commitSSKeys(inboundID uint, method string) error {
	return a.db.Transaction(func(tx *gorm.DB) error {
		var users []db.InboundUser
		if err := tx.Where("inbound_id = ?", inboundID).Find(&users).Error; err != nil {
			return err
		}
		for _, u := range users {
			key, err := singbox.NewSSKey(method)
			if err != nil {
				return err
			}
			raw, err := json.Marshal(singbox.Credential{Password: key})
			if err != nil {
				return fmt.Errorf("序列化凭据失败: %w", err)
			}
			if err := tx.Model(&db.InboundUser{}).Where("id = ?", u.ID).
				Update("credential", string(raw)).Error; err != nil {
				return fmt.Errorf("更新用户 %s 密钥失败: %w", u.Name, err)
			}
		}
		return nil
	})
}

// keyLen 返回 base64 密钥解码后的字节数；解码失败返回 -1。
func keyLen(encoded string) int {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return -1
	}
	return len(raw)
}

// uniqueInboundName 生成未占用的入站名（协议-序号）。
func (a *API) uniqueInboundName(protocol string, id uint) string {
	for i := 1; ; i++ {
		name := fmt.Sprintf("%s-%d", protocol, i)
		var count int64
		a.db.Model(&db.Inbound{}).Where("name = ? AND id <> ?", name, id).Count(&count)
		if count == 0 {
			return name
		}
	}
}

// allocateInboundPort 分配一个未被占用的随机端口：本机还需系统层面可绑定；
// 远程服务器只排除库里同服务器已占用的端口（真冲突时节点应用会失败并报错）。
func (a *API) allocateInboundPort(protocol string, serverID, excludeID uint) (int, error) {
	quic := singbox.QUICProtocol(protocol)
	for range 200 {
		port := singbox.RandomPortMin + rand.IntN(singbox.RandomPortMax-singbox.RandomPortMin)
		var used int64
		a.db.Model(&db.Inbound{}).Where("listen_port = ? AND server_id = ? AND id <> ?", port, serverID, excludeID).Count(&used)
		if used > 0 {
			continue
		}
		if serverID != 0 || portFree(port, quic) {
			return port, nil
		}
	}
	return 0, fmt.Errorf("未能在 %d-%d 范围内找到空闲端口", singbox.RandomPortMin, singbox.RandomPortMax)
}

// portFree 检查端口在 TCP（及 QUIC 协议的 UDP）上是否可绑定。
func portFree(port int, quic bool) bool {
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	if !quic {
		return true
	}
	pc, err := net.ListenPacket("udp", fmt.Sprintf(":%d", port))
	if err != nil {
		return false
	}
	_ = pc.Close()
	return true
}

// inboundToView 把入站转为响应视图（解析配置计算弱配置警示）。
func (a *API) inboundToView(in db.Inbound, userCount int64) inboundView {
	cfg, err := singbox.ParseInboundConfig(in.Protocol, in.Config)
	view := inboundView{
		ID: in.ID, ServerID: in.ServerID, ServerName: a.serverName(in.ServerID),
		Name: in.Name, Protocol: in.Protocol, Listen: in.Listen,
		ListenPort: in.ListenPort, Enabled: in.Enabled,
		CreatedAt: in.CreatedAt, UpdatedAt: in.UpdatedAt,
		UserCount: userCount,
	}
	if err != nil { // 库内数据异常时原样返回配置，不阻断列表
		view.Config = json.RawMessage(in.Config)
		return view
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		view.Config = json.RawMessage(in.Config)
		return view
	}
	view.Config = raw
	view.Warnings = singbox.InboundWarnings(in.Protocol, cfg, in.ListenPort)
	return view
}

// supportedProtocol 判断是否为面板支持的入站协议。
func supportedProtocol(protocol string) bool {
	return slices.Contains(singbox.SupportedProtocols, protocol)
}

// validListen 校验监听地址（仅接受面板给出的三种语义地址）。
func validListen(listen string) bool {
	return slices.Contains([]string{singbox.ListenAll, singbox.ListenIPv4, singbox.ListenLoopback}, listen)
}

// ---------- 供 AI 工具复用的写操作 ----------

// createInbound 创建入站（与 REST handler 同一校验路径）。
func (a *API) createInbound(req inboundReq) (inboundView, error) {
	in := db.Inbound{Enabled: true}
	if _, err := a.applyInboundReq(&in, req, 0, "", ""); err != nil {
		return inboundView{}, err
	}
	if err := a.db.Create(&in).Error; err != nil {
		return inboundView{}, fmt.Errorf("创建入站失败: %w", err)
	}
	return a.inboundToView(in, 0), nil
}

// updateInbound 更新入站；改名时同步改写策略组成员里的同名引用（入站在订阅侧就是节点 tag）。
func (a *API) updateInbound(id uint, req inboundReq) (inboundView, error) {
	var in db.Inbound
	if err := a.db.First(&in, id).Error; err != nil {
		return inboundView{}, fmt.Errorf("入站不存在: %d", id)
	}
	oldName := in.Name
	regenSS, err := a.applyInboundReq(&in, req, id, in.Protocol, oldName)
	if err != nil {
		return inboundView{}, err
	}
	err = a.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&in).Error; err != nil {
			return fmt.Errorf("保存入站失败: %w", err)
		}
		if in.Name != oldName {
			if err := rewriteGroupMembers(tx, oldName, in.Name); err != nil {
				return fmt.Errorf("更新策略组成员引用失败: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return inboundView{}, err
	}
	// 方法变更导致用户密钥长度不符：在保存成功后再整体重建，避免被拒绝的编辑改坏密钥
	if regenSS {
		if ss, ok := parseSSConfig(in.Config); ok {
			if err := a.commitSSKeys(in.ID, ss); err != nil {
				return inboundView{}, err
			}
		}
	}
	count, err := a.inboundUserCount(in.ID)
	if err != nil {
		return inboundView{}, fmt.Errorf("查询用户数失败: %w", err)
	}
	return a.inboundToView(in, count), nil
}

// deleteInbound 删除入站及其用户与订阅绑定；入站名仍被策略组成员引用时拒绝。
func (a *API) deleteInbound(id uint) error {
	var in db.Inbound
	if err := a.db.First(&in, id).Error; err != nil {
		return fmt.Errorf("入站不存在: %d", id)
	}
	refs, err := groupMemberRefCount(a.db, in.Name)
	if err != nil {
		return fmt.Errorf("查询策略组引用失败: %w", err)
	}
	if refs > 0 {
		return fmt.Errorf("入站 %s 仍被 %d 处策略组成员引用，请先在「规则 → 策略组」中移除该成员", in.Name, refs)
	}
	return a.db.Transaction(func(tx *gorm.DB) error {
		var users []db.InboundUser
		if err := tx.Where("inbound_id = ?", id).Find(&users).Error; err != nil {
			return err
		}
		ids := make([]uint, 0, len(users))
		for _, u := range users {
			ids = append(ids, u.ID)
		}
		if len(ids) > 0 {
			if err := tx.Where("inbound_user_id IN ?", ids).Delete(&db.SubscriptionNode{}).Error; err != nil {
				return err
			}
			if err := deleteUsersTraffic(tx, users); err != nil {
				return err
			}
		}
		if err := tx.Where("inbound_id = ?", id).Delete(&db.InboundUser{}).Error; err != nil {
			return err
		}
		return tx.Delete(&db.Inbound{}, id).Error
	})
}

// ---------- 入站 AI 工具 ----------

// inboundUserView 入站用户视图：与 db.InboundUser 字段一致但**不含 Credential**，
// 凭据明文（uuid/password）不得进入 AI 对话上下文。
type inboundUserView struct {
	ID        uint      `json:"id"`        // 主键
	InboundID uint      `json:"inboundId"` // 所属入站
	Name      string    `json:"name"`      // 用户名（客户端节点名）
	Suspended bool      `json:"suspended"` // 被系统暂停
	Enabled   bool      `json:"enabled"`   // 生效状态
	CreatedAt time.Time `json:"createdAt"` // 创建时间
	UpdatedAt time.Time `json:"updatedAt"` // 更新时间
}

// inboundUserViews 查询全部入站用户并转为脱敏视图（不含凭据）。
func (a *API) inboundUserViews() ([]inboundUserView, error) {
	var users []db.InboundUser
	if err := a.db.Order("inbound_id, id").Find(&users).Error; err != nil {
		return nil, err
	}
	views := make([]inboundUserView, 0, len(users))
	for _, u := range users {
		views = append(views, inboundUserView{
			ID: u.ID, InboundID: u.InboundID, Name: u.Name,
			Suspended: u.Suspended, Enabled: u.Enabled,
			CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt,
		})
	}
	return views, nil
}

// registerInboundAITools 注册入站相关的查询与写操作 AI 工具（写操作委托 createInbound 等共用方法）。
func (a *API) registerInboundAITools() {
	a.ai.Register(ai.Tool{
		Name:        "list_inbounds",
		Defer:       true,
		Description: "列出面板全部入站（含所属服务器、协议、监听地址与端口、启用状态、连接层配置、用户数与弱配置警示）",
		Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
		Exec: func(_ context.Context, _ json.RawMessage) (any, error) {
			return a.inboundViews()
		},
	})
	a.ai.Register(ai.Tool{
		Name:        "get_inbound_template",
		Defer:       true,
		Description: "按协议返回入站默认连接层配置模板（VLESS 含预生成 Reality 密钥对、Shadowsocks 含随机 PSK）及协议能力标记，新建或改协议前建议先获取",
		Parameters: toolParams(map[string]any{
			"protocol": toolProp("string", "入站协议", singbox.SupportedProtocols...),
		}, "protocol"),
		Exec: func(_ context.Context, args json.RawMessage) (any, error) {
			var arg struct {
				Protocol string `json:"protocol"`
			}
			if err := decodeToolArgs(args, &arg); err != nil {
				return nil, err
			}
			if !supportedProtocol(arg.Protocol) {
				return nil, fmt.Errorf("不支持的入站协议: %s", arg.Protocol)
			}
			cfg, err := singbox.NewTemplateConfig(arg.Protocol)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"protocol":                  arg.Protocol,
				"config":                    cfg,
				"supportsTransportAndRelay": arg.Protocol == singbox.ProtoVLESS || arg.Protocol == singbox.ProtoTrojan || arg.Protocol == singbox.ProtoVMess,
				"supportsMultiplex":         singbox.MultiplexSupported(arg.Protocol),
				"quic":                      singbox.QUICProtocol(arg.Protocol),
			}, nil
		},
	})
	a.ai.Register(ai.Tool{
		Name:        "list_inbound_users",
		Defer:       true,
		Description: "列出全部入站用户（订阅用户勾选入站生成的认证身份，含所属入站、用户名、启用/暂停状态）",
		Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
		Exec: func(_ context.Context, _ json.RawMessage) (any, error) {
			return a.inboundUserViews()
		},
	})
	a.registerModify(ai.Tool{
		Name:  "create_inbound",
		Defer: true,
		Description: "创建入站（真实监听）。入站只配连接层参数，用户凭据通过订阅用户勾选入站创建；" +
			"listenPort 省略或 0 时自动分配随机空闲端口（Cloudflare CDN 回源常用 443/2053/2083/2087/2096/8443 等）；" +
			"注意新入站在无启用用户时不会写入内核配置，需再创建或更新订阅用户勾选该入站；保存后内核立即按新配置重建",
		Parameters: toolParams(map[string]any{
			"serverId":   toolProp("integer", "所属服务器 ID，0 或缺省为本机；可先调 list_servers 查询"),
			"protocol":   toolProp("string", "入站协议", singbox.SupportedProtocols...),
			"name":       toolProp("string", "入站名称，缺省按 协议-序号 生成"),
			"listen":     toolProp("string", "监听地址：:: 双栈（默认） / 0.0.0.0 仅 IPv4 / 127.0.0.1 仅本机反代"),
			"listenPort": toolProp("integer", "监听端口（1-65535），省略或 0 时自动分配 10000-60000 随机空闲端口（远程服务器只排除库内同服务器已占用端口）"),
			"config": map[string]any{"type": "object", "description": "协议连接层配置对象，缺省按协议填默认值（可先调 get_inbound_template 查看完整字段）：" +
				"通用 TLS：tls{enabled,serverName,alpn,minVersion,maxVersion,ech{enabled,key,keyPath},certMode(managed/path),certId,certPath,keyPath}；" +
				"通用监听：tcpFastOpen（QUIC 无效）、multiplex{enabled,padding}（仅 VLESS/Trojan/VMess/Shadowsocks 生效）；" +
				"传输层与 Cloudflare CDN 中转（仅 VLESS/Trojan/VMess）：transport(tcp/ws/httpupgrade)、path(默认 /)、host(HTTP Host，空则跟随 TLS 域名)、" +
				"cdn(boolean，经 Cloudflare 边缘连接时开启，主节点强制校验 TLS 证书，端口转发类中转勿开)、overrideAddress(优选 IP 或中转域名)、overridePort(中转端口，0 沿用监听端口，与监听端口不同需配 CF Origin Rule)；" +
				"VLESS：flow(xtls-rprx-vision 或空；ws/httpupgrade 不下发)、reality{enabled,privateKey,publicKey,shortId,handshakeServer,handshakePort}（密钥留空自动生成，走 CDN 时须关闭 Reality 改用普通 TLS）；" +
				"Hysteria2：obfsEnabled/obfsPassword、upMbps/downMbps(客户端视角；仅填 upMbps 不启 Brutal)、ignoreClientBandwidth、bbrProfile(standard/conservative/aggressive)、masquerade{type(file/proxy/string),directory,proxyUrl,statusCode,content}；" +
				"TUIC：congestionControl(bbr/cubic/new_reno)、zeroRttHandshake、heartbeat(如 10s)；" +
				"Shadowsocks：method(2022-blake3-aes-128-gcm / 2022-blake3-aes-256-gcm)、psk(留空自动生成)、network(空=TCP+UDP / tcp / udp)"},
			"enabled": toolProp("boolean", "是否启用，缺省 true"),
		}, "protocol"),
		Exec: func(_ context.Context, args json.RawMessage) (any, error) {
			var req inboundReq
			if err := decodeToolArgs(args, &req); err != nil {
				return nil, err
			}
			dropEmptyConfig(&req)
			return a.createInbound(req)
		},
	})
	a.registerModify(ai.Tool{
		Name:  "update_inbound",
		Defer: true,
		Description: "按 ID 更新入站；仅更新给出的顶层字段。注意：config 若提供则为整块替换（不会局部合并），" +
			"修改 config 前必须先调用 list_inbounds 读取原 config，保留 Reality 密钥对、obfsPassword、psk 等既有字段后再整体传入；变更 protocol 时必须提供完整 config",
		Parameters: toolParams(map[string]any{
			"id":         toolProp("integer", "入站 ID"),
			"serverId":   toolProp("integer", "迁移到的服务器 ID，0 为本机；缺省保持原服务器"),
			"name":       toolProp("string", "入站名称"),
			"protocol":   toolProp("string", "入站协议（变更协议时必须同时提供完整 config）", singbox.SupportedProtocols...),
			"listen":     toolProp("string", "监听地址：:: / 0.0.0.0 / 127.0.0.1"),
			"listenPort": toolProp("integer", "监听端口（1-65535）"),
			"config":     map[string]any{"type": "object", "description": "完整协议连接层配置对象（整块替换，请先通过 list_inbounds 读取原配置并保留密钥字段）"},
			"enabled":    toolProp("boolean", "是否启用"),
		}, "id"),
		Exec: func(_ context.Context, args json.RawMessage) (any, error) {
			var req inboundReq
			if err := decodeToolArgs(args, &req); err != nil {
				return nil, err
			}
			var arg idArg
			if err := decodeToolArgs(args, &arg); err != nil {
				return nil, err
			}
			dropEmptyConfig(&req)
			return a.updateInbound(arg.ID, req)
		},
	})
	a.registerModify(ai.Tool{
		Name:         "delete_inbound",
		Defer:        true,
		Description:  "按 ID 删除入站（连同其下全部用户与累计流量）",
		Parameters:   toolParams(map[string]any{"id": toolProp("integer", "入站 ID")}, "id"),
		NeedsConfirm: true,
		Exec: func(_ context.Context, args json.RawMessage) (any, error) {
			var arg idArg
			if err := decodeToolArgs(args, &arg); err != nil {
				return nil, err
			}
			if err := a.deleteInbound(arg.ID); err != nil {
				return nil, err
			}
			return deletedResp{Deleted: arg.ID}, nil
		},
	})
}
