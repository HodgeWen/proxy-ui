// 统计接口：实时速率、按订阅用户累计流量、分时流量与入站连接健康度。
import { request } from './http'

/** 实时统计概览（后端缓存最近一次采集样本） */
export interface RealtimeStats {
  up: number
  down: number
  at: string
}

/** 订阅用户当前节点明细 */
export interface UserTrafficNode {
  userId: number
  nodeName: string
  inboundName: string
  protocol: string
  enabled: boolean
  suspended: boolean
  uploadBytes: number
  downloadBytes: number
}

/** 按订阅用户聚合的累计流量行 */
export interface UserTrafficRow {
  tokenId: number
  name: string
  uploadBytes: number
  downloadBytes: number
  totalBytes: number
  trafficLimitBytes: number
  expiresAt: string | null
  expired: boolean
  revoked: boolean
  overQuota: boolean
  nodeCount: number
  /** 已移除节点留在 TokenTraffic 里的历史流量 */
  removedBytes: number
  nodes: UserTrafficNode[]
}

/** 分时流量桶 */
export interface TrafficSeriesPoint {
  start: number
  up: number
  down: number
}

/** 单个入站的分时流量系列 */
export interface TrafficSeries {
  key: string
  up: number
  down: number
  points: TrafficSeriesPoint[]
}

/** 分时流量响应 */
export interface TrafficSeriesResp {
  scope: 'total' | 'inbound'
  from: number
  to: number
  step: number
  tzOffset: number
  points: TrafficSeriesPoint[]
  series: TrafficSeries[]
  total: TrafficSeriesPoint
}

/** 入站连接健康度时间桶 */
export interface InboundHealthPoint {
  start: number
  connections: number
  errors: number
}

/** 单个入站的连接健康度 */
export interface InboundHealthSeries {
  inbound: string
  connections: number
  errors: number
  errorRate: number
  lastErrorAt: string | null
  points: InboundHealthPoint[]
}

/** 入站连接健康度响应 */
export interface InboundHealthResp {
  from: number
  to: number
  step: number
  tzOffset: number
  series: InboundHealthSeries[]
}

/** 单台服务器在区间内的流量 */
export interface ServerTrafficRow {
  serverId: number
  name: string
  local: boolean
  up: number
  down: number
  total: number
  /** 该服务器下的入站名（用于入站趋势联动过滤） */
  inbounds: string[]
}

/** 服务器流量排名响应 */
export interface ServerTrafficResp {
  from: number
  to: number
  total: TrafficSeriesPoint
  rows: ServerTrafficRow[]
}

/** 分时查询参数 */
export interface SeriesQuery {
  scope?: 'total' | 'inbound'
  from: number
  to: number
  step: number
}

/** 浏览器时区偏移（分钟，东为正），与后端 tzOffset 参数一致 */
export function browserTZOffset(): number {
  return -new Date().getTimezoneOffset()
}

function seriesParams(query: SeriesQuery): string {
  const params = new URLSearchParams({
    from: String(query.from),
    to: String(query.to),
    step: String(query.step),
    tzOffset: String(browserTZOffset()),
  })
  if (query.scope) params.set('scope', query.scope)
  return params.toString()
}

/** 查询实时速率 */
export function fetchRealtimeStats(): Promise<RealtimeStats> {
  return request<RealtimeStats>('/api/stats/realtime', { silent: true })
}

/** 查询按订阅用户聚合的累计流量 */
export function fetchUserTraffic(): Promise<UserTrafficRow[]> {
  return request<UserTrafficRow[]>('/api/stats/user-traffic')
}

/** 查询分时流量趋势 */
export function fetchTrafficSeries(query: SeriesQuery): Promise<TrafficSeriesResp> {
  return request<TrafficSeriesResp>(`/api/stats/traffic-series?${seriesParams(query)}`, { silent: true })
}

/** 查询入站连接健康度（连接错误率，不是网络层丢包率） */
export function fetchInboundHealth(query: SeriesQuery): Promise<InboundHealthResp> {
  return request<InboundHealthResp>(`/api/stats/inbound-health?${seriesParams(query)}`, { silent: true })
}

/** 查询服务器流量排名 */
export function fetchServerTraffic(query: { from: number; to: number }): Promise<ServerTrafficResp> {
  const params = new URLSearchParams({ from: String(query.from), to: String(query.to) })
  return request<ServerTrafficResp>(`/api/stats/server-traffic?${params.toString()}`, { silent: true })
}
