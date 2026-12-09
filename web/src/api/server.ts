// 服务器接口：本机（id=0）+ 节点模式服务器，合并 agent 心跳状态。
import { request } from './http'

/** 内核运行状态 */
export interface ServerKernelStatus {
  installed: boolean
  running: boolean
  /** 运行中时为本机/节点内嵌内核版本 */
  version?: string
  uptimeSeconds?: number
  /** 恒为 true：内核已内置 */
  embedded: boolean
  /** 上次启动失败原因（仅未运行时给出） */
  error?: string
}

/** 内核日志行 */
export interface KernelLogLine {
  time: string
  stream: string
  line: string
}

/** 实时速率（字节/秒） */
export interface ServerRate {
  up: number
  down: number
}

/** 服务器视图 */
export interface ServerInfo {
  /** 0 = 本机 */
  id: number
  name: string
  /** 节点地址（客户端连接与主控连 agent 共用；本机为空表示跟随请求 Host） */
  host: string
  agentPort: number
  ipv6: string
  local: boolean
  online: boolean
  /** 面板版本；远程节点为节点上报版本 */
  version: string
  kernelStatus: ServerKernelStatus
  rate: ServerRate
  /** 有已保存配置未生效 */
  pending: boolean
  lastError?: string
  /** 本机网卡探测到的公网 IPv6（仅本机行） */
  detectedIpv6s?: string[]
  /** 接入密钥（仅创建 / 重置 / 接入命令接口返回） */
  secret?: string
  /** 接入命令（仅创建 / 重置 / 接入命令接口返回） */
  installCommand?: string
  createdAt?: string
  updatedAt?: string
}

/** 新建 / 更新服务器请求 */
export interface ServerPayload {
  name?: string
  host?: string
  agentPort?: number
  ipv6?: string
}

/** 查询服务器列表 */
export function listServers(): Promise<ServerInfo[]> {
  return request<ServerInfo[]>('/api/servers')
}

/** 新建远程服务器（返回含接入密钥与接入命令） */
export function createServer(payload: ServerPayload): Promise<ServerInfo> {
  return request<ServerInfo>('/api/servers', { method: 'POST', body: payload })
}

/** 更新服务器；id=0 时只接受 host / ipv6（只影响订阅导出，不重建内核） */
export function updateServer(id: number, payload: ServerPayload): Promise<ServerInfo> {
  return request<ServerInfo>(`/api/servers/${id}`, { method: 'PUT', body: payload })
}

/** 删除远程服务器（仍有入站时被拒绝） */
export function deleteServer(id: number): Promise<{ deleted: number }> {
  return request<{ deleted: number }>(`/api/servers/${id}`, { method: 'DELETE' })
}

/** 获取接入命令（含密钥，仅此接口返回） */
export function fetchServerInstall(id: number): Promise<ServerInfo> {
  return request<ServerInfo>(`/api/servers/${id}/install`)
}

/** 重置接入密钥（旧节点随即失联，需要在节点上重新执行接入命令） */
export function resetServerKey(id: number): Promise<ServerInfo> {
  return request<ServerInfo>(`/api/servers/${id}/reset-key`, { method: 'POST', body: {} })
}

/** 查询内核日志；id=0 为本机 */
export function fetchServerLogs(id: number, limit = 500): Promise<KernelLogLine[]> {
  return request<KernelLogLine[]>(`/api/servers/${id}/logs?limit=${limit}`)
}

/** 检测节点响应延迟（毫秒，含主控到节点的 HTTPS 往返）；失败由调用方按节点汇总展示 */
export function pingServer(id: number): Promise<{ latencyMs: number }> {
  return request<{ latencyMs: number }>(`/api/servers/${id}/ping`, { method: 'POST', body: {}, silent: true })
}

/** 更新节点到主控版本 */
export function updateServerNode(id: number): Promise<{ updated: number; version: string }> {
  return request<{ updated: number; version: string }>(`/api/servers/${id}/update`, {
    method: 'POST',
    body: {},
  })
}
