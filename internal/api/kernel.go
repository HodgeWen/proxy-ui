package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
)

// errKernelStopped 服务生命周期已取消或已调用 StopKernel 时拒绝继续拉起/重建内核。
var errKernelStopped = errors.New("服务已停机，跳过内核热应用")

// kernelStatusView 内核状态视图：singbox.Status 附加热应用失败标记（内嵌结构体在 JSON 中扁平展开）。
type kernelStatusView struct {
	singbox.Status
	// 有已保存配置未生效：上次本机热应用失败，内核在回滚配置上运行，重新保存相关配置可重试
	PendingChanges bool `json:"pendingChanges"`
}

// kernelStatusOf 组合本机内核状态与热应用失败标记。
func (a *API) kernelStatusOf() kernelStatusView {
	return kernelStatusView{Status: a.core.Status(), PendingChanges: a.pendingKernel.Load()}
}

// StartKernel 面板启动即拉起内核（无可用入站时以最小配置运行），并同步全部节点。
// 失败只告警：面板保持可用，用户修正配置后任意一次保存都会重新热应用。
func (a *API) StartKernel(ctx context.Context) {
	if err := a.applyKernelConfig(ctx); err != nil {
		if ctx.Err() != nil || errors.Is(err, errKernelStopped) {
			return
		}
		slog.Warn("启动时配置未在全部服务器应用成功，面板仍可用；修正配置后再保存任一配置即可重试", "err", err)
		return
	}
	slog.Info("内核已随面板启动", "version", singbox.EmbeddedVersion)
}

// StopKernel 标记停机并停止运行中的内核实例。
// 与 applyKernelConfig 共用 applyMu，确保先到先得、不会在停机后又被异步启动或热应用拉起内核。
func (a *API) StopKernel() error {
	a.applyMu.Lock()
	defer a.applyMu.Unlock()
	a.stopped = true
	return a.core.Stop()
}

// applyKernelConfig 聚合当前配置并热应用：本机与各远程服务器分别重建。
//
// 所有写操作落库成功后都调用它，因此「保存即生效」；本机重建失败时 Manager 会自动回滚到
// 上一份可用配置（代理不中断），远程节点失败由节点侧校验/回滚。失败原因按服务器合并带回
// 本次请求。调用方的数据库改动一律保留，用户修正配置后再保存即可重试。
//
// 整个过程串行化：并发保存若各自聚合再各自重建，后完成的一方可能把先落库的改动覆盖掉；
// 同时检查生命周期 ctx 与停机标记，防止停机竞态导致后台协程在关闭后重新拉起内核。
func (a *API) applyKernelConfig(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.applyMu.Lock()
	defer a.applyMu.Unlock()
	if a.stopped {
		return errKernelStopped
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// 用户↔订阅归属只在写路径变化，而所有写 handler 落库后都收口到这里：无论接下来热应用
	// 成败，库内归属已变，在此失效统计采集的归属缓存即覆盖全部写路径，且天然与写路径串行
	if a.rec != nil {
		a.rec.InvalidateOwners()
	}
	localErr, remoteErr := a.applyKernelConfigLocked(ctx)
	// 本机失败置位「有配置未生效」、成功清除；远程 pending 由 Hub 各自记录
	a.pendingKernel.Store(localErr != nil)
	switch {
	case localErr != nil && remoteErr != nil:
		return fmt.Errorf("本机: %v；%v", localErr, remoteErr)
	case localErr != nil:
		return fmt.Errorf("本机: %w", localErr)
	default:
		return remoteErr
	}
}

// applyKernelConfigLocked 本机与远程并发聚合/应用配置（调用方持 applyMu）。
func (a *API) applyKernelConfigLocked(ctx context.Context) (localErr, remoteErr error) {
	var servers []db.Server
	if err := a.db.Order("id").Find(&servers).Error; err != nil {
		localErr = fmt.Errorf("查询服务器失败: %w", err)
		return localErr, nil
	}
	var wg sync.WaitGroup
	wg.Go(func() { localErr = a.applyLocalConfig() })

	type result struct {
		name string
		err  error
	}
	results := make([]result, len(servers))
	for i, server := range servers {
		if a.hub == nil {
			break
		}
		wg.Go(func() {
			cfg, err := a.buildKernelConfig(server.ID)
			if err != nil {
				a.hub.MarkPending(server.ID, err)
			} else {
				err = a.hub.Apply(ctx, server.ID, cfg)
			}
			results[i] = result{name: server.Name, err: err}
		})
	}
	wg.Wait()

	parts := make([]string, 0, len(servers))
	for i, r := range results {
		if r.err != nil {
			name := r.name
			if name == "" {
				name = fmt.Sprintf("服务器#%d", servers[i].ID)
			}
			parts = append(parts, name+": "+r.err.Error())
		}
	}
	if len(parts) > 0 {
		remoteErr = errors.New(strings.Join(parts, "；"))
	}
	return localErr, remoteErr
}

// applyLocalConfig 聚合本机配置并热应用。
func (a *API) applyLocalConfig() error {
	cfg, err := a.buildKernelConfig(0)
	if err != nil {
		return err
	}
	if err := a.core.CheckConfig(cfg); err != nil {
		return err
	}
	// 统计服务监听地址由 Manager 在应用时按实例端口写入
	return a.core.Apply(cfg)
}

// applyThenOK 落库成功后的统一收尾：热应用内核并写出成功响应。
// 热应用失败时数据已保存，仍写成功响应（msg 携带失败原因供前端提示），
// 本机内核由 Manager 回滚到上一份可用配置，用户修正配置后再保存即可重试。
func (a *API) applyThenOK(c *gin.Context, data any) {
	if err := a.applyKernelConfig(c.Request.Context()); err != nil {
		OKWarn(c, data, "已保存，但配置应用失败: "+err.Error())
		return
	}
	OK(c, data)
}

// QuotaLoop 周期核对配额与到期：用户生效状态有变化时热应用，
// 否则超限用户会一直可用到下次管理员操作。
// 循环保留作出期兜底；即时核对回调也在此装配——配额核对逻辑归本包，
// singbox 反向 import api 会成环，故以方法值注入统计落库（落库成功后只对本轮有流量的 token 触发）。
func (a *API) QuotaLoop(ctx context.Context, interval time.Duration) {
	if a.rec != nil {
		a.rec.SetQuotaReconciler(func(ids []uint) { a.reconcileQuotaTokens(ctx, ids) })
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			changed, err := a.ReconcileQuota()
			if err != nil || !changed {
				continue
			}
			if err := a.applyKernelConfig(ctx); err != nil {
				if ctx.Err() != nil || errors.Is(err, errKernelStopped) {
					return
				}
				slog.Warn("配额核对后热应用内核配置失败", "err", err)
			}
		}
	}
}
