// Package server 装配 Gin 路由、会话中间件、统一守卫与 SPA 静态资源服务。
package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"proxy-ui/internal/agent"
	"proxy-ui/internal/api"
	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
	"proxy-ui/internal/subscription"
	"proxy-ui/internal/update"
)

// Options 服务装配参数。
type Options struct {
	Context context.Context // 后台协程生命周期上下文（空时回退 context.Background）
	DB      *gorm.DB        // 数据库
	Dist    fs.FS           // 前端构建产物（web/dist 子目录）
	Version string          // 面板版本号
	DataDir string          // 数据目录（内核、配置等落盘位置）
}

// New 装配面板 HTTP 服务。
func New(opt Options) *gin.Engine {
	ctx := opt.Context
	if ctx == nil {
		ctx = context.Background()
	}
	if gin.Mode() == gin.DebugMode {
		gin.SetMode(gin.ReleaseMode)
	}
	// 数据目录统一转为绝对路径：内核 filemanager 以内核目录为 basePath，相对 basePath 会让
	// cache.db 等相对路径被双重拼接（<dir>/<dir>/cache.db）导致内核无法启动
	if absDir, err := filepath.Abs(opt.DataDir); err == nil {
		opt.DataDir = absDir
	}
	store := NewSessionStore()
	coreDir := filepath.Join(opt.DataDir, "core")
	core := singbox.New(coreDir)
	local := singbox.NewCollector(core)
	rec := singbox.NewRecorder(opt.DB)
	rec.AddSource(local.Drain)
	hub := agent.NewHub(rec)
	var servers []db.Server
	if err := opt.DB.Order("id").Find(&servers).Error; err != nil {
		slog.Warn("读取服务器列表失败，节点连接暂不可用", "err", err)
	}
	hub.Sync(servers)
	selfUpdates := update.NewSelfUpdate(opt.Version)
	go local.Run(ctx) // 本机统计采集，增量在落库窗口汇入 Recorder
	go rec.Run(ctx)   // 统计落库（本机 + 各节点）
	go hub.Run(ctx)   // 节点心跳、增量回收与配置补推
	subs := subscription.New(opt.DB, opt.DataDir)
	a := api.New(opt.DB, store, core, selfUpdates, rec, local, hub, opt.DataDir)
	// 启动时补齐内置规则集、默认分流规则、默认策略组及兜底出站，保证重启后直接拉取订阅即可生效
	if err := a.EnsureDefaultRouting(); err != nil {
		slog.Warn("初始化默认路由配置失败", "err", err)
	}
	// 内核随面板自动运行：库里有可用入站则按聚合配置启动，没有则以最小配置启动。
	// 失败只告警，不阻塞 HTTP 服务——面板必须能打开，用户才能修改配置。
	go a.StartKernel(ctx)
	// 配额与到期周期核对：只靠管理员操作触发会让超限用户一直可用
	go a.QuotaLoop(ctx, 30*time.Second)
	go func() {
		<-ctx.Done()
		_ = a.StopKernel()
	}()

	engine := gin.New()
	engine.Use(gin.Recovery(), requestLog())
	_ = engine.SetTrustedProxies(nil)

	g := engine.Group("/api")
	g.Use(guard(a, store))
	g.GET("/health", func(c *gin.Context) {
		api.OK(c, gin.H{"status": "ok", "initialized": a.Initialized(), "version": opt.Version})
	})
	g.POST("/setup", a.HandleSetup)
	g.POST("/login", a.HandleLogin)
	g.POST("/logout", a.HandleLogout)
	g.GET("/me", a.HandleMe)
	g.PUT("/password", a.HandleChangePassword)
	// 内核只读状态与日志由服务器接口承担（GET /api/servers、/api/servers/:id/logs）
	g.GET("/panel/versions", a.HandlePanelVersions)
	g.POST("/panel/update", a.HandlePanelUpdate)
	g.GET("/servers", a.HandleServersList)
	g.POST("/servers", a.HandleServerCreate)
	g.GET("/servers/:id/install", a.HandleServerInstall)
	g.GET("/servers/:id/logs", a.HandleServerLogs)
	g.POST("/servers/:id/ping", a.HandleServerPing)
	g.PUT("/servers/:id", a.HandleServerUpdate)
	g.POST("/servers/:id/reset-key", a.HandleServerResetKey)
	g.POST("/servers/:id/update", a.HandleServerUpdateNode)
	g.DELETE("/servers/:id", a.HandleServerDelete)
	g.GET("/stats/realtime", a.HandleStatsRealtime)
	g.GET("/stats/user-traffic", a.HandleStatsUserTraffic)
	g.GET("/stats/traffic-series", a.HandleStatsTrafficSeries)
	g.GET("/stats/inbound-health", a.HandleStatsInboundHealth)
	g.GET("/stats/server-traffic", a.HandleStatsServerTraffic)
	g.GET("/inbounds", a.HandleInboundsList)
	g.POST("/inbounds", a.HandleInboundCreate)
	g.GET("/inbounds/template/:protocol", a.HandleInboundTemplate)
	g.POST("/inbounds/:id/check-port", a.HandleInboundCheckPort)
	g.GET("/inbounds/:id", a.HandleInboundGet)
	g.PUT("/inbounds/:id", a.HandleInboundUpdate)
	g.PATCH("/inbounds/:id/enabled", a.HandleInboundSetEnabled)
	g.DELETE("/inbounds/:id", a.HandleInboundDelete)
	g.GET("/outbounds", a.HandleOutboundsList)
	g.POST("/outbounds", a.HandleOutboundCreate)
	g.GET("/outbounds/:id", a.HandleOutboundGet)
	g.PUT("/outbounds/:id", a.HandleOutboundUpdate)
	g.PATCH("/outbounds/:id/enabled", a.HandleOutboundSetEnabled)
	g.DELETE("/outbounds/:id", a.HandleOutboundDelete)
	g.GET("/certs", a.HandleCertsList)
	g.POST("/certs", a.HandleCertCreate)
	g.POST("/certs/self-signed", a.HandleCertSelfSigned)
	g.PUT("/certs/:id", a.HandleCertUpdate)
	g.DELETE("/certs/:id", a.HandleCertDelete)
	g.GET("/rule-sets", a.HandleRuleSetsList)
	g.POST("/rule-sets", a.HandleRuleSetCreate)
	g.PUT("/rule-sets/items/:id", a.HandleRuleSetItemUpdate)
	g.DELETE("/rule-sets/items/:id", a.HandleRuleSetItemDelete)
	g.PUT("/rule-sets/:id", a.HandleRuleSetUpdate)
	g.DELETE("/rule-sets/:id", a.HandleRuleSetDelete)
	g.GET("/rule-sets/:id/items", a.HandleRuleSetItemsList)
	g.POST("/rule-sets/:id/items", a.HandleRuleSetItemCreate)
	g.GET("/rules", a.HandleRulesList)
	g.POST("/rules", a.HandleRuleCreate)
	g.PUT("/rules/order", a.HandleRulesOrder)
	g.GET("/rules/final", a.HandleRouteFinalGet)
	g.PUT("/rules/final", a.HandleRouteFinalSet)
	g.POST("/rules/reset-default", a.HandleRulesResetDefault)
	g.PUT("/rules/:id", a.HandleRuleUpdate)
	g.PATCH("/rules/:id/enabled", a.HandleRuleSetEnabled)
	g.DELETE("/rules/:id", a.HandleRuleDelete)
	g.GET("/policy-groups", a.HandleGroupsList)
	g.POST("/policy-groups", a.HandleGroupCreate)
	g.PUT("/policy-groups/:id", a.HandleGroupUpdate)
	g.PATCH("/policy-groups/:id/enabled", a.HandleGroupSetEnabled)
	g.DELETE("/policy-groups/:id", a.HandleGroupDelete)
	g.GET("/dns", a.HandleDNSGet)
	g.PUT("/dns", a.HandleDNSSet)
	g.GET("/subscription", a.HandleSubscriptionGet)
	g.POST("/subscription/tokens", a.HandleTokenCreate)
	g.GET("/subscription/tokens/:id/preview", a.HandleTokenPreview)
	g.PUT("/subscription/tokens/:id", a.HandleTokenUpdate)
	g.PATCH("/subscription/tokens/:id/revoked", a.HandleTokenRevoke)
	g.POST("/subscription/tokens/:id/reset", a.HandleTokenReset)
	g.POST("/subscription/tokens/:id/reset-traffic", a.HandleTokenResetTraffic)
	g.DELETE("/subscription/tokens/:id", a.HandleTokenDelete)
	// AI：多供应商/多模型配置、上游 /models 拉取、transport 元数据与按供应商对话代理
	g.GET("/ai/providers", a.HandleAIProvidersList)
	g.POST("/ai/providers", a.HandleAIProviderCreate)
	g.PUT("/ai/providers/order", a.HandleAIProvidersOrder)
	g.PUT("/ai/providers/:id", a.HandleAIProviderUpdate)
	g.DELETE("/ai/providers/:id", a.HandleAIProviderDelete)
	g.POST("/ai/providers/:id/models", a.HandleAIModelCreate)
	g.POST("/ai/providers/:id/models/import", a.HandleAIModelsImport)
	g.POST("/ai/providers/:id/models/fetch", a.HandleAIModelsFetch)
	g.PUT("/ai/models/:id", a.HandleAIModelUpdate)
	g.DELETE("/ai/models/:id", a.HandleAIModelDelete)
	g.GET("/ai/transport", a.HandleAITransport)
	g.GET("/ai/tools", a.HandleAIToolsGet)
	g.POST("/ai/tools/call", a.HandleAIToolCall)
	g.POST("/ai/providers/:id/chat", a.HandleAIChat)

	// 匿名订阅端点：token 鉴权，不进会话守卫
	engine.GET("/sub/:token", subs.Handle)

	engine.NoRoute(spa(opt.Dist))
	return engine
}

// guard /api 统一守卫：健康检查与 setup 放行（setup 内部拒绝重复初始化）；
// 其余接口未初始化或未登录一律 401。
func guard(a *api.API, store *SessionStore) gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.URL.Path {
		case "/api/health", "/api/setup":
			c.Next()
			return
		case "/api/login":
			if !a.Initialized() {
				api.Fail(c, http.StatusUnauthorized, "面板未初始化")
				c.Abort()
				return
			}
			c.Next()
			return
		}
		if token, err := c.Cookie(api.SessionCookie); err == nil && store.Valid(token) {
			c.Next()
			return
		}
		api.Fail(c, http.StatusUnauthorized, "未登录或会话已过期")
		c.Abort()
	}
}

// spa SPA 静态资源回退：命中嵌入文件直接返回，否则回退 index.html 由前端路由接管。
//
// 缓存策略：Vite 产物在 assets/ 下带内容哈希，可长缓存；index.html 等未哈希文件必须
// 每次协商，否则单二进制升级后浏览器会继续用旧入口，引用已删除的旧哈希资源。
func spa(dist fs.FS) gin.HandlerFunc {
	return func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			api.Fail(c, http.StatusNotFound, "接口不存在")
			return
		}
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			api.Fail(c, http.StatusMethodNotAllowed, "方法不允许")
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+c.Request.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		info, err := fs.Stat(dist, name)
		if err != nil || info.IsDir() {
			// 缺失的构建产物不能回退 index.html：HTML 会被浏览器当作脚本解析，还可能被长缓存
			if name == "assets" || strings.HasPrefix(name, "assets/") {
				c.Status(http.StatusNotFound)
				return
			}
			name = "index.html"
		}
		if strings.HasPrefix(name, "assets/") {
			c.Header("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			// 用内容哈希做 ETag，浏览器每次协商可拿 304，升级后内容一变立即失效
			setContentETag(c, dist, name)
			c.Header("Cache-Control", "no-cache")
		}
		// 不走 http.FileServer：其对 *\/index.html 会重定向到 "./" 造成回退循环
		http.ServeFileFS(c.Writer, c.Request, dist, name)
	}
}

// setContentETag 按文件内容生成 ETag（嵌入文件无修改时间，无法依赖 Last-Modified 协商）。
func setContentETag(c *gin.Context, dist fs.FS, name string) {
	data, err := fs.ReadFile(dist, name)
	if err != nil {
		return
	}
	sum := sha256.Sum256(data)
	c.Header("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
}

// requestLog 以 slog 记录访问日志（订阅路径脱敏，避免令牌落盘）。
func requestLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		logPath := c.Request.URL.Path
		if strings.HasPrefix(logPath, "/sub/") {
			logPath = "/sub/[REDACTED]"
		}
		slog.Info("http_request",
			"method", c.Request.Method,
			"path", logPath,
			"status", c.Writer.Status(),
			"duration_ms", time.Since(start).Milliseconds(),
		)
	}
}
