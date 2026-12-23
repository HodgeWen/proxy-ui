package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"proxy-ui/internal/agent"
	"proxy-ui/internal/ai"
	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
	"proxy-ui/internal/subscription"
)

// installScriptURL 节点接入脚本地址（与 README 一键安装同源）。
const installScriptURL = "https://raw.githubusercontent.com/HodgeWen/proxy-ui/main/scripts/install.sh"

// serverView 服务器视图：本机（id=0）与远程节点共用，合并运行状态。
type serverView struct {
	ID             uint                  `json:"id"`                       // 服务器 ID，0 = 本机
	Name           string                `json:"name"`                     // 名称
	Host           string                `json:"host"`                     // 节点地址
	AgentPort      int                   `json:"agentPort"`                // agent 端口
	IPv6           string                `json:"ipv6"`                     // 可选 IPv6 入口
	Local          bool                  `json:"local"`                    // 是否本机
	Online         bool                  `json:"online"`                   // agent 是否在线（本机恒为 true）
	Version        string                `json:"version"`                  // 面板版本
	KernelStatus   singbox.Status        `json:"kernelStatus"`             // 内核状态
	Rate           singbox.TrafficSample `json:"rate"`                     // 实时速率
	Pending        bool                  `json:"pending"`                  // 是否有配置未生效
	LastError      string                `json:"lastError,omitempty"`      // 最近错误
	DetectedIPv6s  []string              `json:"detectedIpv6s"`            // 本机公网 IPv6 探测结果（远程为 null）
	Secret         string                `json:"secret,omitempty"`         // 接入密钥（仅创建/重置时返回）
	InstallCommand string                `json:"installCommand,omitempty"` // 接入命令（仅创建/重置/接入接口返回）
	CreatedAt      *string               `json:"createdAt,omitempty"`      // 创建时间
	UpdatedAt      *string               `json:"updatedAt,omitempty"`      // 更新时间
}

// serverReq 新建/更新服务器请求；指针字段缺省表示不修改。
type serverReq struct {
	Name      *string `json:"name"`      // 名称
	Host      *string `json:"host"`      // 节点地址（域名或 IP）
	AgentPort *int    `json:"agentPort"` // agent 端口，默认 2096
	IPv6      *string `json:"ipv6"`      // 可选 IPv6 入口
}

// HandleServersList GET /api/servers 服务器列表：本机固定第一行，合并 Hub 运行状态。
func (a *API) HandleServersList(c *gin.Context) {
	views, err := a.serverViews()
	if err != nil {
		Fail(c, http.StatusInternalServerError, "查询服务器失败: "+err.Error())
		return
	}
	OK(c, views)
}

// serverViews 组装服务器视图（AI 工具与体检复用）。
func (a *API) serverViews() ([]serverView, error) {
	var servers []db.Server
	if err := a.db.Order("id").Find(&servers).Error; err != nil {
		return nil, err
	}
	states := map[uint]agent.RemoteState{}
	if a.hub != nil {
		for _, state := range a.hub.States() {
			states[state.ID] = state
		}
	}
	version := ""
	if a.selfUpdates != nil {
		version = a.selfUpdates.CurrentVersion()
	}
	localRate := singbox.TrafficSample{}
	if a.local != nil {
		localRate, _ = a.local.Rates()
	}
	localKernel := singbox.Status{}
	if a.core != nil {
		localKernel = a.core.Status()
	}
	views := make([]serverView, 0, len(servers)+1)
	views = append(views, serverView{
		ID: 0, Name: "本机", Host: a.getSetting(db.SettingServerHost),
		IPv6: a.getSetting(db.SettingServerIPv6), Local: true, Online: true,
		Version: version, KernelStatus: localKernel, Rate: localRate,
		Pending: a.pendingKernel.Load(), DetectedIPv6s: detectPublicIPv6s(),
	})
	for _, server := range servers {
		view := serverView{
			ID: server.ID, Name: server.Name, Host: server.Host, AgentPort: server.AgentPort,
			IPv6: server.IPv6,
		}
		created, updated := server.CreatedAt.Format(timeLayout), server.UpdatedAt.Format(timeLayout)
		view.CreatedAt, view.UpdatedAt = &created, &updated
		if state, ok := states[server.ID]; ok {
			view.Online = state.Online
			view.KernelStatus = state.KernelStatus
			view.Rate = state.Rate
			view.Pending = state.Pending
			view.LastError = state.LastError
			if state.Version != "" {
				view.Version = state.Version
			}
		} else {
			view.Online = false
		}
		views = append(views, view)
	}
	return views, nil
}

// timeLayout 视图时间格式。
const timeLayout = "2006-01-02T15:04:05Z07:00"

// HandleServerCreate POST /api/servers 新建远程服务器（生成接入密钥）。
func (a *API) HandleServerCreate(c *gin.Context) {
	var req serverReq
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	view, err := a.createServer(req)
	if err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	a.syncHub()
	a.applyThenOK(c, view)
}

// createServer 新建服务器（独立方法供 AI 工具复用）；返回带接入命令与密钥的视图。
func (a *API) createServer(req serverReq) (serverView, error) {
	server, err := a.serverFromReq(db.Server{AgentPort: 2096}, req)
	if err != nil {
		return serverView{}, err
	}
	if server.Name == "" {
		return serverView{}, fmt.Errorf("名称不能为空")
	}
	if server.Host == "" {
		return serverView{}, fmt.Errorf("节点地址不能为空")
	}
	var count int64
	if err := a.db.Model(&db.Server{}).Where("name = ?", server.Name).Count(&count).Error; err != nil {
		return serverView{}, fmt.Errorf("查询服务器失败: %w", err)
	}
	if count > 0 {
		return serverView{}, fmt.Errorf("名称 %s 已存在", server.Name)
	}
	server.Secret = agent.NewKey()
	if err := a.db.Create(&server).Error; err != nil {
		return serverView{}, fmt.Errorf("创建服务器失败: %w", err)
	}
	view := a.remoteServerView(server)
	view.Secret = server.Secret
	view.InstallCommand = installCommand(server)
	return view, nil
}

// HandleServerUpdate PUT /api/servers/:id 更新服务器；id=0 只接受 host / ipv6（订阅入口设置）。
func (a *API) HandleServerUpdate(c *gin.Context) {
	id, ok := uintParam(c)
	if !ok {
		return
	}
	var req serverReq
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	view, err := a.updateServer(id, req)
	if err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if id == 0 {
		OK(c, view)
		return
	}
	a.syncHub()
	a.applyThenOK(c, view)
}

// updateServer 更新服务器（id=0 写设置项，只影响订阅，不重建内核）。
func (a *API) updateServer(id uint, req serverReq) (serverView, error) {
	if id == 0 {
		settings, err := a.saveSubscriptionSettings(subscriptionSettingsReq{ServerHost: req.Host, ServerIPv6: req.IPv6})
		if err != nil {
			return serverView{}, err
		}
		views, err := a.serverViews()
		if err != nil {
			return serverView{}, err
		}
		for _, view := range views {
			if view.ID == 0 {
				view.Host, view.IPv6 = settings.ServerHost, settings.ServerIPv6
				return view, nil
			}
		}
		return serverView{}, fmt.Errorf("本机服务器不存在")
	}
	var server db.Server
	if err := a.db.First(&server, id).Error; err != nil {
		return serverView{}, fmt.Errorf("服务器不存在: %d", id)
	}
	updated, err := a.serverFromReq(server, req)
	if err != nil {
		return serverView{}, err
	}
	if updated.Name == "" || updated.Host == "" {
		return serverView{}, fmt.Errorf("名称与节点地址不能为空")
	}
	var count int64
	if err := a.db.Model(&db.Server{}).Where("name = ? AND id <> ?", updated.Name, id).Count(&count).Error; err != nil {
		return serverView{}, fmt.Errorf("查询服务器失败: %w", err)
	}
	if count > 0 {
		return serverView{}, fmt.Errorf("名称 %s 已存在", updated.Name)
	}
	if err := a.db.Save(&updated).Error; err != nil {
		return serverView{}, fmt.Errorf("保存服务器失败: %w", err)
	}
	return a.remoteServerView(updated), nil
}

// serverFromReq 把请求字段应用到服务器记录并规范化地址。
func (a *API) serverFromReq(server db.Server, req serverReq) (db.Server, error) {
	if req.Name != nil {
		server.Name = strings.TrimSpace(*req.Name)
	}
	if req.Host != nil {
		host, err := subscription.NormalizeServerHost(*req.Host)
		if err != nil {
			return server, err
		}
		server.Host = host
	}
	if req.IPv6 != nil {
		ipv6, err := subscription.NormalizeIPv6Host(*req.IPv6)
		if err != nil {
			return server, err
		}
		server.IPv6 = ipv6
	}
	if req.AgentPort != nil {
		if *req.AgentPort < 1 || *req.AgentPort > 65535 {
			return server, fmt.Errorf("agent 端口需在 1-65535 之间")
		}
		server.AgentPort = *req.AgentPort
	}
	if server.AgentPort == 0 {
		server.AgentPort = 2096
	}
	return server, nil
}

// remoteServerView 组装单台远程服务器视图（不带 Hub 状态时使用）。
func (a *API) remoteServerView(server db.Server) serverView {
	return serverView{
		ID: server.ID, Name: server.Name, Host: server.Host, AgentPort: server.AgentPort,
		IPv6: server.IPv6,
	}
}

// HandleServerDelete DELETE /api/servers/:id 删除服务器（还有入站时拒绝）。
func (a *API) HandleServerDelete(c *gin.Context) {
	id, ok := uintParam(c)
	if !ok {
		return
	}
	if id == 0 {
		Fail(c, http.StatusBadRequest, "本机服务器不能删除")
		return
	}
	if err := a.deleteServer(id); err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	a.syncHub()
	a.applyThenOK(c, deletedResp{Deleted: id})
}

// deleteServer 删除服务器；仍有入站归属时拒绝。
func (a *API) deleteServer(id uint) error {
	var server db.Server
	if err := a.db.First(&server, id).Error; err != nil {
		return fmt.Errorf("服务器不存在: %d", id)
	}
	var count int64
	if err := a.db.Model(&db.Inbound{}).Where("server_id = ?", id).Count(&count).Error; err != nil {
		return fmt.Errorf("查询入站失败: %w", err)
	}
	if count > 0 {
		return fmt.Errorf("服务器 %s 下仍有 %d 个入站，请先删除或迁移这些入站", server.Name, count)
	}
	if err := a.db.Delete(&db.Server{}, id).Error; err != nil {
		return fmt.Errorf("删除服务器失败: %w", err)
	}
	return nil
}

// HandleServerInstall GET /api/servers/:id/install 接入命令（含密钥，仅此接口与创建/重置返回）。
func (a *API) HandleServerInstall(c *gin.Context) {
	id, ok := uintParam(c)
	if !ok {
		return
	}
	if id == 0 {
		Fail(c, http.StatusBadRequest, "本机无需接入命令")
		return
	}
	var server db.Server
	if err := a.db.First(&server, id).Error; err != nil {
		Fail(c, http.StatusNotFound, "服务器不存在")
		return
	}
	view := a.remoteServerView(server)
	view.Secret = server.Secret
	view.InstallCommand = installCommand(server)
	OK(c, view)
}

// HandleServerResetKey POST /api/servers/:id/reset-key 重置接入密钥（旧节点随即失联）。
func (a *API) HandleServerResetKey(c *gin.Context) {
	id, ok := uintParam(c)
	if !ok {
		return
	}
	if id == 0 {
		Fail(c, http.StatusBadRequest, "本机没有接入密钥")
		return
	}
	var server db.Server
	if err := a.db.First(&server, id).Error; err != nil {
		Fail(c, http.StatusNotFound, "服务器不存在")
		return
	}
	server.Secret = agent.NewKey()
	if err := a.db.Save(&server).Error; err != nil {
		Fail(c, http.StatusInternalServerError, "重置密钥失败: "+err.Error())
		return
	}
	a.syncHub()
	view := a.remoteServerView(server)
	view.Secret = server.Secret
	view.InstallCommand = installCommand(server)
	a.applyThenOK(c, view)
}

// HandleServerLogs GET /api/servers/:id/logs 内核日志（0 = 本机）。
func (a *API) HandleServerLogs(c *gin.Context) {
	id, ok := uintParam(c)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	if id == 0 {
		OK(c, a.core.Logs(limit))
		return
	}
	if a.hub == nil {
		Fail(c, http.StatusServiceUnavailable, "节点连接未启用")
		return
	}
	logs, err := a.hub.Logs(c.Request.Context(), id, limit)
	if err != nil {
		if err == agent.ErrNotFound {
			Fail(c, http.StatusNotFound, "服务器不存在")
			return
		}
		Fail(c, http.StatusBadGateway, err.Error())
		return
	}
	OK(c, logs)
}

// HandleServerPing POST /api/servers/:id/ping 测量主控到节点 agent 的往返延迟（毫秒）。
func (a *API) HandleServerPing(c *gin.Context) {
	id, ok := uintParam(c)
	if !ok {
		return
	}
	if id == 0 {
		Fail(c, http.StatusBadRequest, "本机无需测速")
		return
	}
	if a.hub == nil {
		Fail(c, http.StatusServiceUnavailable, "节点连接未启用")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	latency, err := a.hub.Ping(ctx, id)
	if err != nil {
		if err == agent.ErrNotFound {
			Fail(c, http.StatusNotFound, "服务器不存在")
			return
		}
		Fail(c, http.StatusBadGateway, err.Error())
		return
	}
	OK(c, gin.H{"latencyMs": latency.Milliseconds()})
}

// HandleServerUpdateNode POST /api/servers/:id/update 更新节点到主控版本。
func (a *API) HandleServerUpdateNode(c *gin.Context) {
	id, ok := uintParam(c)
	if !ok {
		return
	}
	if id == 0 {
		Fail(c, http.StatusBadRequest, "请在「设置 → 面板更新」中更新本机")
		return
	}
	if a.hub == nil {
		Fail(c, http.StatusServiceUnavailable, "节点连接未启用")
		return
	}
	version := ""
	if a.selfUpdates != nil {
		version = a.selfUpdates.CurrentVersion()
	}
	if err := a.hub.Update(c.Request.Context(), id, version); err != nil {
		if err == agent.ErrNotFound {
			Fail(c, http.StatusNotFound, "服务器不存在")
			return
		}
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	OK(c, gin.H{"updated": id, "version": version})
}

// syncHub 把当前服务器列表同步给 Hub（增删改后调用）。
func (a *API) syncHub() {
	if a.hub == nil {
		return
	}
	var servers []db.Server
	if err := a.db.Order("id").Find(&servers).Error; err != nil {
		slog.Warn("同步服务器列表到 Hub 失败", "err", err)
		return
	}
	a.hub.Sync(servers)
}

// serverName 服务器名称（0 或不存在返回空）。
func (a *API) serverName(id uint) string {
	if id == 0 {
		return ""
	}
	var server db.Server
	if err := a.db.First(&server, id).Error; err != nil {
		return ""
	}
	return server.Name
}

// installCommand 生成节点接入命令。
func installCommand(server db.Server) string {
	return fmt.Sprintf("curl -fsSL %s | sudo bash -s -- node %s %d",
		installScriptURL, server.Secret, server.AgentPort)
}

// uintParam 解析允许 0 的路径 ID。
func uintParam(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		Fail(c, http.StatusBadRequest, "参数错误: 非法的 ID")
		return 0, false
	}
	return uint(id), true
}

// ---------- 服务器 AI 工具 ----------

// registerServerAITools 注册服务器查询与更新工具。
func (a *API) registerServerAITools() {
	a.ai.Register(ai.Tool{
		Name:  "list_servers",
		Defer: true,
		Description: "列出全部服务器：第一行为本机（id=0，host 为本机节点直连地址，detectedIpv6s 为网卡探测到的公网 IPv6），" +
			"其余为节点模式服务器（含在线状态、版本、内核状态、实时速率、待应用标记与最后错误）",
		Parameters: map[string]any{"type": "object", "properties": map[string]any{}},
		Exec: func(_ context.Context, _ json.RawMessage) (any, error) {
			return a.serverViews()
		},
	})
	a.ai.Register(ai.Tool{
		Name:  "update_server",
		Defer: true,
		Description: "更新服务器：id=0 为本机，只接受 host（节点直连地址）与 ipv6（附加 IPv6 入口），只影响订阅导出、不重建内核；" +
			"远程服务器可改名称、地址、agent 端口与 IPv6，保存后立即向该节点推送配置。地址不能带协议头或端口",
		Parameters: toolParams(map[string]any{
			"id":        toolProp("integer", "服务器 ID（0 = 本机）"),
			"name":      toolProp("string", "名称（远程服务器）"),
			"host":      toolProp("string", "节点地址：客户端连接与主控连 agent 共用（域名 / IP）"),
			"agentPort": toolProp("integer", "agent 端口，默认 2096"),
			"ipv6":      toolProp("string", "可选 IPv6 入口（纯 IPv6 地址或纯 AAAA 域名，空串关闭）"),
		}, "id"),
		Exec: func(ctx context.Context, args json.RawMessage) (any, error) {
			var arg struct {
				ID uint `json:"id"`
			}
			if err := decodeToolArgs(args, &arg); err != nil {
				return nil, err
			}
			var req serverReq
			if err := decodeToolArgs(args, &req); err != nil {
				return nil, err
			}
			view, err := a.updateServer(arg.ID, req)
			if err != nil {
				return nil, err
			}
			if arg.ID != 0 {
				a.syncHub()
				if err := a.applyKernelConfig(ctx); err != nil {
					return nil, fmt.Errorf("已保存，但配置应用失败: %w", err)
				}
			}
			return view, nil
		},
	})
}
