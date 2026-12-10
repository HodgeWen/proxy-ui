// 入站接口：真实监听的入站（协议 + 端口 + TLS 等）。
// 入站用户统一在「订阅用户」页管理（勾选入站即生成、取消勾选即删除），入站只带用户数。
import { pageQuerySuffix, request } from './http'
import type { PageQuery, PageResult } from './http'

/** 监听地址语义 */
export type ListenAddress = '::' | '0.0.0.0' | '127.0.0.1'

/** VLESS / Trojan / VMess 的传输与 CDN 覆盖。覆盖只影响订阅，不改监听 */
export interface InboundStreamConfig {
  /** tcp / ws / httpupgrade，空为 tcp */
  transport?: string
  /** ws / httpupgrade 路径，空为 / */
  path?: string
  /** HTTP Host，空则订阅跟随 TLS 域名 */
  host?: string
  /** 是否经 Cloudflare CDN 边缘连接，默认 false */
  cdn?: boolean
  /** 订阅连接地址（优选 IP 或中转域名），空则用订阅入口 */
  overrideAddress?: string
  /** 订阅连接端口，空或 0 则用入站监听端口 */
  overridePort?: number
}

/** 入站（后端视图：config 为连接层嵌套对象，warnings 为弱配置警示） */
export interface Inbound {
  id: number
  /** 所属服务器，0 = 本机 */
  serverId: number
  /** 服务器名称（本机为空） */
  serverName: string
  name: string
  protocol: string
  listen: ListenAddress
  listenPort: number
  enabled: boolean
  config: Record<string, unknown> & Partial<InboundStreamConfig>
  warnings: string[]
  /** 该入站下的用户数（来自订阅用户勾选） */
  userCount: number
  createdAt: string
  updatedAt: string
}

/** 创建/更新入站请求（listenPort 缺省时后端分配随机空闲端口） */
export interface InboundPayload {
  /** 所属服务器，0 或省略为本机 */
  serverId?: number
  name: string
  protocol: string
  listen: ListenAddress
  listenPort?: number
  config: Record<string, unknown> & Partial<InboundStreamConfig>
}

/** 分页查询入站列表；serverId 省略查全部，0 为本机 */
export function listInbounds(query?: PageQuery, serverId?: number): Promise<PageResult<Inbound>> {
  let url = `/api/inbounds${pageQuerySuffix(query)}`
  if (serverId !== undefined) url += `${url.includes('?') ? '&' : '?'}serverId=${serverId}`
  return request<PageResult<Inbound>>(url)
}

/** 查询全部入站（供策略组与订阅勾选下拉使用） */
export async function listAllInbounds(): Promise<Inbound[]> {
  const res = await request<PageResult<Inbound>>(`/api/inbounds${pageQuerySuffix(undefined, true)}`)
  return res.items
}

/** 按协议取新建默认配置模板（后端 NewTemplateConfig 单一来源，含预生成的 Reality 密钥与 SS PSK）；
    silent：拉取失败由调用方兜底空配置，不弹统一错误提示 */
export async function fetchInboundTemplate(protocol: string): Promise<Record<string, unknown>> {
  const { config } = await request<{ config: Record<string, unknown> }>(
    `/api/inbounds/template/${protocol}`,
    { silent: true },
  )
  return config
}

/** 创建入站 */
export function createInbound(payload: InboundPayload): Promise<Inbound> {
  return request<Inbound>('/api/inbounds', { method: 'POST', body: payload })
}

/** 更新入站（全量替换） */
export function updateInbound(id: number, payload: InboundPayload): Promise<Inbound> {
  return request<Inbound>(`/api/inbounds/${id}`, { method: 'PUT', body: payload })
}

/** 启停入站 */
export function setInboundEnabled(id: number, enabled: boolean): Promise<Inbound> {
  return request<Inbound>(`/api/inbounds/${id}/enabled`, { method: 'PATCH', body: { enabled } })
}

/** 删除入站（连同其用户与订阅绑定） */
export function deleteInbound(id: number): Promise<void> {
  return request<void>(`/api/inbounds/${id}`, { method: 'DELETE' })
}

/** 远程入站端口预检结果 */
export interface InboundPortCheck {
  protocol: string
  port: number
  /** 是否执行了 TCP 探测（UDP 专有协议无法探测） */
  checked: boolean
  reachable: boolean
  message: string
}

/** 从主控探测远程入站端口是否可达；失败由调用方决定是否提示 */
export function checkInboundPort(id: number): Promise<InboundPortCheck> {
  return request<InboundPortCheck>(`/api/inbounds/${id}/check-port`, { method: 'POST', body: {}, silent: true })
}
