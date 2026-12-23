<!-- 仪表盘：本机 + 各节点状态、实时速率与 60 秒曲线、用户统计、分时流量/热力图、入站趋势与入站稳定性 -->
<script setup lang="ts">
import {
  UAlert,
  UButton,
  UCard,
  UCardContent,
  UCardHeader,
  UIcon,
  USegment,
  UTag,
  UTip,
  vLoading,
} from '@veltra/desktop'
import { QuestionFilled } from '@veltra/icons/normal'
import { computed, onBeforeUnmount, onMounted, shallowRef, watch } from 'vue'

import { listServers } from '../api/server'
import type { ServerInfo, ServerKernelStatus } from '../api/server'
import {
  browserTZOffset,
  fetchInboundHealth,
  fetchRealtimeStats,
  fetchServerTraffic,
  fetchTrafficSeries,
  fetchUserTraffic,
} from '../api/stats'
import type {
  InboundHealthResp,
  RealtimeStats,
  ServerTrafficResp,
  ServerTrafficRow,
  TrafficSeriesPoint,
  TrafficSeriesResp,
  UserTrafficRow,
} from '../api/stats'
import { useAppNavigate } from '../app-navigation'
import ChartCanvas from '../components/ChartCanvas.vue'
import type { ChartConfiguration, ChartDataset, TooltipItem } from '../utils/chart'
import { useChartPalette, withAlpha } from '../utils/chart-theme'
import type { ChartPalette } from '../utils/chart-theme'
import { t } from '../i18n'
import { formatBytes, formatUptime } from '../utils/format'

const palette = useChartPalette()
const appNavigate = useAppNavigate()
const tipStyle = { maxWidth: '340px', lineHeight: '1.6' }
const inboundHealthTip = computed(() =>
  t('握手失败、认证失败、异常断开与公网端口扫描都会被计入错误，用于反映入站连接健康度。'),
)

// ---------- 服务器与内核状态（本机 + 各节点） ----------
// 状态只在保存配置、配额核对或节点心跳变化时才变；每 5 秒取一次以反映在线状态，
// 本机运行时长按取回时的秒数在本地走表

const servers = shallowRef<ServerInfo[]>([])
const localServer = computed(() => servers.value.find((s) => s.local) ?? null)
const status = computed<ServerKernelStatus | null>(() => localServer.value?.kernelStatus ?? null)
const pendingServers = computed(() => servers.value.filter((s) => s.pending))
const onlineCount = computed(() => servers.value.filter((s) => s.online).length)
const offlineCount = computed(() => servers.value.filter((s) => !s.online).length)
const statusFetchedAt = shallowRef(Date.now())
const now = shallowRef(Date.now())

async function refreshStatus() {
  try {
    servers.value = await listServers()
    statusFetchedAt.value = Date.now()
  } catch {
    // 静默：切回页面时重试
  }
}

/** 内核运行时长：取回时的秒数加上本地经过的时间；未运行时原样返回 */
const uptimeSeconds = computed(() => {
  const current = status.value
  if (!current?.running || current.uptimeSeconds === undefined) return current?.uptimeSeconds
  return current.uptimeSeconds + Math.floor((now.value - statusFetchedAt.value) / 1000)
})

// ---------- 实时速率 + 60 秒曲线 ----------

// 60 秒滑动窗口；后端采集周期是 1 秒，前端每 3 秒取一个点即可
const REALTIME_INTERVAL_MS = 3000
const REALTIME_SAMPLES = (60 * 1000) / REALTIME_INTERVAL_MS
const realtime = shallowRef<RealtimeStats | null>(null)
const rateSamples = shallowRef<{ up: number; down: number }[]>([])

async function refreshRealtime() {
  try {
    const sample = await fetchRealtimeStats()
    realtime.value = sample
    rateSamples.value = [...rateSamples.value.slice(-(REALTIME_SAMPLES - 1)), { up: sample.up, down: sample.down }]
  } catch {
    // 静默：下轮轮询重试
  }
}

const sparklineConfig = computed<ChartConfiguration<'line'>>(() => {
  const p = palette.value
  const samples = rateSamples.value
  return {
    type: 'line',
    data: {
      labels: samples.map((_, index) => index),
      datasets: [
        {
          label: t('上行'),
          data: samples.map((sample) => sample.up),
          borderColor: p.up.solid,
          backgroundColor: withAlpha(p.up, 0.1),
          fill: true,
          tension: 0.35,
          borderWidth: 1.5,
          pointRadius: 0,
          pointHoverRadius: 0,
        },
        {
          label: t('下行'),
          data: samples.map((sample) => sample.down),
          borderColor: p.down.solid,
          backgroundColor: withAlpha(p.down, 0.08),
          fill: true,
          tension: 0.35,
          borderWidth: 1.5,
          pointRadius: 0,
          pointHoverRadius: 0,
        },
      ],
    },
    options: {
      responsive: true,
      maintainAspectRatio: false,
      animation: false,
      interaction: { mode: 'index', intersect: false },
      plugins: { legend: { display: false }, tooltip: { enabled: false } },
      scales: {
        x: { display: false },
        y: { display: false, beginAtZero: true },
      },
    },
  }
})

// ---------- 订阅用户统计（供顶部「用户统计」卡片展示） ----------

const trafficRows = shallowRef<UserTrafficRow[]>([])

async function refreshTraffic() {
  try {
    trafficRows.value = await fetchUserTraffic()
  } catch {
    // 静默：下轮轮询重试
  }
}

const userStats = computed(() => ({
  total: trafficRows.value.length,
  revoked: trafficRows.value.filter((row) => row.revoked).length,
  expired: trafficRows.value.filter((row) => row.expired && !row.revoked).length,
  overQuota: trafficRows.value.filter((row) => row.overQuota && !row.revoked && !row.expired).length,
}))

// ---------- 流量时段分布（今天 / 近 7 天热力） ----------

type TrafficMode = 'today' | 'heatmap'
const trafficMode = shallowRef<TrafficMode>('today')
const trafficModeItems = computed(() => [
  { label: t('今天'), value: 'today' },
  { label: t('时段热力'), value: 'heatmap' },
])
const todaySeries = shallowRef<TrafficSeriesResp | null>(null)
const heatmapSeries = shallowRef<TrafficSeriesResp | null>(null)
const trafficChartLoading = shallowRef(true)

function startOfLocalDay(date = new Date()): number {
  return Math.floor(new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime() / 1000)
}

async function refreshTrafficCharts() {
  trafficChartLoading.value = true
  const todayStart = startOfLocalDay()
  try {
    const [today, heat] = await Promise.all([
      fetchTrafficSeries({ scope: 'total', from: todayStart, to: todayStart + 86400, step: 3600 }),
      fetchTrafficSeries({ scope: 'total', from: todayStart - 6 * 86400, to: todayStart + 86400, step: 3600 }),
    ])
    todaySeries.value = today
    heatmapSeries.value = heat
  } catch {
    // 静默：下轮轮询重试
  } finally {
    trafficChartLoading.value = false
  }
}

function pad2(value: number): string {
  return String(value).padStart(2, '0')
}

function hourLabel(start: number): string {
  return `${pad2(new Date(start * 1000).getHours())}:00`
}

function dayHourLabel(start: number): string {
  const date = new Date(start * 1000)
  return `${date.getMonth() + 1}/${date.getDate()} ${pad2(date.getHours())}:00`
}

const todayKPI = computed(() => {
  const resp = todaySeries.value
  const points = resp?.points ?? []
  const total = resp ? resp.total.up + resp.total.down : 0
  let peak: TrafficSeriesPoint | null = null
  for (const point of points) {
    if (!peak || point.up + point.down > peak.up + peak.down) peak = point
  }
  const peakTotal = peak ? peak.up + peak.down : 0
  return {
    total,
    up: resp?.total.up ?? 0,
    down: resp?.total.down ?? 0,
    peak,
    peakTotal,
    share: total > 0 ? peakTotal / total : 0,
  }
})

function todayPeakLabel(): string {
  const peak = todayKPI.value.peak
  if (!peak || todayKPI.value.total === 0) return '—'
  return `${hourLabel(peak.start)}–${hourLabel(peak.start + 3600)}`
}

const todayChartConfig = computed<ChartConfiguration<'bar'>>(() => {
  const p = palette.value
  const points = todaySeries.value?.points ?? []
  return {
    type: 'bar',
    data: {
      labels: points.map((point) => hourLabel(point.start)),
      datasets: [
        {
          label: t('上行'),
          data: points.map((point) => point.up),
          backgroundColor: withAlpha(p.up, 0.82),
          hoverBackgroundColor: p.up.solid,
          stack: 'traffic',
          borderRadius: 3,
          borderSkipped: false,
        },
        {
          label: t('下行'),
          data: points.map((point) => point.down),
          backgroundColor: withAlpha(p.down, 0.72),
          hoverBackgroundColor: p.down.solid,
          stack: 'traffic',
          borderRadius: 3,
          borderSkipped: false,
        },
      ],
    },
    options: barOptions(p, true, (ctx) =>
      t('{label}：{value}', { label: ctx.dataset.label ?? '', value: formatBytes(Number(ctx.raw)) }),
    ),
  }
})

interface HeatmapCell {
  hour: number
  up: number
  down: number
  value: number
  intensity: number
}

interface HeatmapDay {
  key: string
  label: string
  dateLabel: string
  cells: HeatmapCell[]
}

const heatmap = computed(() => {
  const resp = heatmapSeries.value
  const today = new Date()
  const days: HeatmapDay[] = []
  const dayMap = new Map<string, HeatmapDay>()
  for (let offset = 6; offset >= 0; offset--) {
    const date = new Date(today.getFullYear(), today.getMonth(), today.getDate() - offset)
    const weekdays = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']
    const day: HeatmapDay = {
      key: `${date.getFullYear()}-${date.getMonth()}-${date.getDate()}`,
      label: t(weekdays[date.getDay()]),
      dateLabel: `${date.getMonth() + 1}/${date.getDate()}`,
      cells: Array.from({ length: 24 }, (_, hour) => ({ hour, up: 0, down: 0, value: 0, intensity: 0 })),
    }
    days.push(day)
    dayMap.set(day.key, day)
  }
  for (const point of resp?.points ?? []) {
    const date = new Date(point.start * 1000)
    const day = dayMap.get(`${date.getFullYear()}-${date.getMonth()}-${date.getDate()}`)
    if (!day) continue
    const cell = day.cells[date.getHours()]
    cell.up += point.up
    cell.down += point.down
    cell.value += point.up + point.down
  }
  let maxValue = 0
  let maxDay: HeatmapDay | null = null
  let maxHour = 0
  for (const day of days) {
    for (const cell of day.cells) {
      if (cell.value > maxValue) {
        maxValue = cell.value
        maxDay = day
        maxHour = cell.hour
      }
    }
  }
  for (const day of days) {
    for (const cell of day.cells) {
      cell.intensity = maxValue > 0 ? cell.value / maxValue : 0
    }
  }
  return {
    days,
    maxValue,
    maxLabel: maxDay ? `${maxDay.label} ${pad2(maxHour)}:00` : '—',
    total: resp ? resp.total.up + resp.total.down : 0,
  }
})

function heatCellStyle(cell: HeatmapCell): Record<string, string> {
  const p = palette.value
  if (cell.value <= 0) {
    return {
      backgroundColor: 'var(--u-bg-color-middle)',
      borderColor: 'transparent',
    }
  }
  return {
    backgroundColor: withAlpha(p.up, 0.08 + 0.82 * Math.pow(cell.intensity, 0.72)),
    borderColor: withAlpha(p.up, 0.16),
  }
}

function heatCellTitle(day: HeatmapDay, cell: HeatmapCell): string {
  return t('{day} {start}–{end} · {value}', {
    day: day.label,
    start: `${pad2(cell.hour)}:00`,
    end: `${pad2((cell.hour + 1) % 24)}:00`,
    value: formatBytes(cell.value),
  })
}

const heatmapGradient = computed(() => {
  const p = palette.value
  return `linear-gradient(90deg, ${withAlpha(p.up, 0.06)}, ${withAlpha(p.up, 0.9)})`
})

// ---------- 服务器流量排名 ----------

type RankRange = 'today' | '7d' | '30d'
const rankRange = shallowRef<RankRange>('today')
const rankRangeItems = computed(() => [
  { label: t('今天'), value: 'today' },
  { label: t('近 7 天'), value: '7d' },
  { label: t('近 30 天'), value: '30d' },
])
const serverTraffic = shallowRef<ServerTrafficResp | null>(null)
const serverTrafficLoading = shallowRef(true)
/** 排名卡点击选中的服务器；用于过滤下方入站趋势 */
const selectedServerId = shallowRef<number | null>(null)

function rankWindow(range: RankRange): { from: number; to: number } {
  const todayStart = startOfLocalDay()
  const days = range === 'today' ? 1 : range === '7d' ? 7 : 30
  return { from: todayStart - (days - 1) * 86400, to: todayStart + 86400 }
}

async function refreshServerTraffic() {
  serverTrafficLoading.value = true
  try {
    serverTraffic.value = await fetchServerTraffic(rankWindow(rankRange.value))
  } catch {
    // 静默：下轮轮询重试
  } finally {
    serverTrafficLoading.value = false
  }
}

const rankRows = computed(() => serverTraffic.value?.rows ?? [])
const rankTotal = computed(() => rankRows.value.reduce((sum, row) => sum + row.total, 0))
const rankMax = computed(() => Math.max(0, ...rankRows.value.map((row) => row.total)))
const rankTop = computed(() => rankRows.value.find((row) => row.total > 0)?.name ?? '—')
const selectedServer = computed(() => rankRows.value.find((row) => row.serverId === selectedServerId.value) ?? null)

function rankBarWidth(row: ServerTrafficRow): string {
  return rankMax.value > 0 ? `${(row.total / rankMax.value) * 100}%` : '0%'
}

function rankShare(row: ServerTrafficRow): string {
  return rankTotal.value > 0 ? `${Math.round((row.total / rankTotal.value) * 100)}%` : '—'
}

function selectRankServer(row: ServerTrafficRow): void {
  selectedServerId.value = selectedServerId.value === row.serverId ? null : row.serverId
}

function clearRankFilter(): void {
  selectedServerId.value = null
}

// ---------- 入站流量趋势 ----------

type InboundRange = '24h' | '7d'
const inboundRange = shallowRef<InboundRange>('24h')
const inboundRangeItems = computed(() => [
  { label: t('24 小时'), value: '24h' },
  { label: t('近 7 天'), value: '7d' },
])
const inboundSeries = shallowRef<TrafficSeriesResp | null>(null)
const inboundLoading = shallowRef(true)

function rangeWindow(range: InboundRange): { from: number; to: number; step: number } {
  const step = range === '7d' ? 6 * 3600 : 3600
  const offset = browserTZOffset() * 60
  const localNow = Date.now() / 1000 + offset
  const to = Math.ceil(localNow / step) * step - offset
  return { from: to - (range === '7d' ? 7 * 86400 : 86400), to, step }
}

async function refreshInbound() {
  inboundLoading.value = true
  const window = rangeWindow(inboundRange.value)
  try {
    inboundSeries.value = await fetchTrafficSeries({ scope: 'inbound', ...window })
  } catch {
    // 静默：下轮轮询重试
  } finally {
    inboundLoading.value = false
  }
}

/** 排名卡选中服务器后，入站趋势只保留该服务器的入站 */
const filteredInboundSeries = computed(() => {
  const resp = inboundSeries.value
  if (!resp || !selectedServer.value) return resp
  const names = new Set(selectedServer.value.inbounds)
  return { ...resp, series: resp.series.filter((series) => names.has(series.key)) }
})

const inboundKPI = computed(() => {
  const resp = filteredInboundSeries.value
  if (!resp) return { total: 0, busiest: '—', count: 0 }
  const total = resp.series.reduce((sum, series) => sum + series.up + series.down, 0)
  const ranked = [...resp.series].sort((a, b) => b.up + b.down - (a.up + a.down))
  const busiest = ranked.length && ranked[0].up + ranked[0].down > 0 ? ranked[0].key : '—'
  return { total, busiest, count: resp.series.length }
})

type InboundChartDataset = ChartDataset<'bar'> & { up: number[]; down: number[] }

const inboundChartConfig = computed<ChartConfiguration<'bar'>>(() => {
  const p = palette.value
  const resp = filteredInboundSeries.value
  const labels = (resp?.points ?? []).map((point) =>
    inboundRange.value === '24h' ? hourLabel(point.start) : dayHourLabel(point.start),
  )
  const datasets: InboundChartDataset[] = (resp?.series ?? []).map((series, index) => {
    const color = p.series[index % p.series.length]
    return {
      label: series.key,
      data: series.points.map((point) => point.up + point.down),
      up: series.points.map((point) => point.up),
      down: series.points.map((point) => point.down),
      backgroundColor: withAlpha(color, 0.78),
      hoverBackgroundColor: color.solid,
      stack: 'inbound',
      borderRadius: 2,
      borderSkipped: false,
    }
  })
  return {
    type: 'bar',
    data: { labels, datasets },
    options: barOptions(p, true, (ctx) => {
      const dataset = ctx.dataset as InboundChartDataset
      return t('{label}：上行 {up} · 下行 {down}', {
        label: dataset.label ?? '',
        up: formatBytes(dataset.up[ctx.dataIndex] ?? 0),
        down: formatBytes(dataset.down[ctx.dataIndex] ?? 0),
      })
    }),
  }
})

// ---------- 入站连接健康度 ----------

const inboundHealth = shallowRef<InboundHealthResp | null>(null)
const inboundHealthLoading = shallowRef(true)

async function refreshInboundHealth() {
  inboundHealthLoading.value = true
  const { from, to } = rangeWindow('24h')
  try {
    inboundHealth.value = await fetchInboundHealth({ from, to, step: 3600 })
  } catch {
    // 静默：下轮轮询重试
  } finally {
    inboundHealthLoading.value = false
  }
}

const inboundHealthKPI = computed(() => {
  const series = inboundHealth.value?.series ?? []
  let connections = 0
  let errors = 0
  for (const item of series) {
    connections += item.connections
    errors += item.errors
  }
  return {
    connections,
    errors,
    errorRate: connections > 0 ? (errors / connections) * 100 : 0,
  }
})

const inboundHealthChartConfig = computed<ChartConfiguration<'bar'>>(() => {
  const p = palette.value
  const resp = inboundHealth.value
  const labels = (resp?.series[0]?.points ?? []).map((point) => hourLabel(point.start))
  const datasets: ChartDataset<'bar'>[] = (resp?.series ?? []).map((series, index) => {
    const color = p.series[index % p.series.length]
    return {
      label: series.inbound,
      data: series.points.map((point) => point.errors),
      backgroundColor: withAlpha(color, 0.78),
      hoverBackgroundColor: color.solid,
      stack: 'errors',
      borderRadius: 2,
      borderSkipped: false,
    }
  })
  return {
    type: 'bar',
    data: { labels, datasets },
    options: barOptions(
      p,
      true,
      (ctx) => t('{label}：{count} 个错误', { label: ctx.dataset.label ?? '', count: Number(ctx.raw) }),
      (value) => String(value),
    ),
  }
})

// ---------- 通用柱状图配置 ----------

function barOptions(
  p: ChartPalette,
  stacked: boolean,
  labelFormatter: (ctx: TooltipItem<'bar'>) => string,
  yTickFormatter: (value: string | number) => string = (value) => formatBytes(Number(value)),
): ChartConfiguration<'bar'>['options'] {
  return {
    responsive: true,
    maintainAspectRatio: false,
    animation: { duration: 380 },
    interaction: { mode: 'index', intersect: false },
    plugins: {
      legend: {
        display: true,
        position: 'top',
        align: 'end',
        labels: {
          color: p.text,
          usePointStyle: true,
          pointStyle: 'rectRounded',
          boxWidth: 8,
          boxHeight: 8,
          padding: 14,
          font: { size: 11 },
        },
      },
      tooltip: {
        backgroundColor: p.tooltipBg,
        titleColor: p.title,
        bodyColor: p.tooltipText,
        borderColor: p.border,
        borderWidth: 1,
        padding: 10,
        cornerRadius: 8,
        usePointStyle: true,
        callbacks: { label: labelFormatter },
      },
    },
    scales: {
      x: {
        stacked,
        grid: { display: false },
        border: { display: false },
        ticks: { color: p.second, font: { size: 10 }, maxRotation: 0, autoSkip: true, maxTicksLimit: 12 },
      },
      y: {
        stacked,
        beginAtZero: true,
        grid: { color: p.grid, drawTicks: false },
        border: { display: false },
        ticks: {
          color: p.second,
          font: { size: 10 },
          maxTicksLimit: 5,
          callback: yTickFormatter,
        },
      },
    },
  }
}

// ---------- 定时与可见性（页面不可见时跳过，省请求与渲染） ----------

function whenVisible(fn: () => unknown) {
  return () => {
    if (!document.hidden) void fn()
  }
}

function tickClock() {
  now.value = Date.now()
}

// 切回页面：走表同步到当前时刻，并补取一次内核状态
function onVisibilityChange() {
  if (document.hidden) return
  tickClock()
  void refreshStatus()
}

const timers: ReturnType<typeof setInterval>[] = []

onMounted(() => {
  void refreshStatus()
  void refreshRealtime()
  void refreshTraffic()
  void refreshTrafficCharts()
  void refreshServerTraffic()
  void refreshInbound()
  void refreshInboundHealth()
  document.addEventListener('visibilitychange', onVisibilityChange)
  timers.push(
    setInterval(whenVisible(tickClock), 1000),
    setInterval(whenVisible(refreshStatus), 5000),
    setInterval(whenVisible(refreshRealtime), REALTIME_INTERVAL_MS),
    setInterval(whenVisible(refreshTraffic), 15000),
    setInterval(whenVisible(refreshTrafficCharts), 60000),
    setInterval(whenVisible(refreshServerTraffic), 60000),
    setInterval(whenVisible(refreshInbound), 60000),
    setInterval(whenVisible(refreshInboundHealth), 60000),
  )
})

watch(inboundRange, () => void refreshInbound())
watch(rankRange, () => void refreshServerTraffic())

onBeforeUnmount(() => {
  timers.forEach(clearInterval)
  document.removeEventListener('visibilitychange', onVisibilityChange)
})

// ---------- 格式化 ----------

function formatRate(n: number): string {
  return `${formatBytes(n)}/s`
}
</script>

<template>
  <div class="dashboard">
    <!-- pending：任一服务器有已保存配置未生效时必须常驻提示（而非只在保存时弹一次） -->
    <u-alert v-if="pendingServers.length" type="warning" class="dash-alert">
      {{ t('有配置未生效：{names} 尚未应用成功，修正后重新保存相关配置可重试。', { names: pendingServers.map((s) => s.name).join(t('、')) }) }}
    </u-alert>

    <div class="dashboard-grid top-grid">
      <u-card class="dash-card">
        <u-card-header>
          <div class="card-title-group">
            <span>{{ t('实时速率') }}</span>
            <span class="title-note">{{ t('最近 60 秒采样') }}</span>
          </div>
        </u-card-header>
        <u-card-content class="fill-content">
          <div class="rate-body">
            <div class="rate-head">
              <div class="rate-metric">
                <span class="stat-label">{{ t('上传速率') }}</span>
                <span class="stat-value is-up">{{ realtime ? formatRate(realtime.up) : 'N/A' }}</span>
              </div>
              <div class="rate-metric">
                <span class="stat-label">{{ t('下载速率') }}</span>
                <span class="stat-value is-down">{{ realtime ? formatRate(realtime.down) : 'N/A' }}</span>
              </div>
            </div>
            <ChartCanvas :config="sparklineConfig" :height="64" class="sparkline" />
          </div>
        </u-card-content>
      </u-card>

      <u-card class="dash-card">
        <u-card-header>{{ t('用户统计') }}</u-card-header>
        <u-card-content class="fill-content">
          <div class="user-total">
            <strong>{{ userStats.total }}</strong>
            <span>{{ t('位订阅用户') }}</span>
          </div>
          <div class="sub-stats">
            <div>
              <span>{{ t('已停用') }}</span>
              <strong>{{ userStats.revoked }}</strong>
            </div>
            <div>
              <span>{{ t('到期') }}</span>
              <strong>{{ userStats.expired }}</strong>
            </div>
            <div>
              <span>{{ t('超额') }}</span>
              <strong>{{ userStats.overQuota }}</strong>
            </div>
          </div>
        </u-card-content>
      </u-card>

      <u-card class="dash-card server-card" @click="appNavigate('/servers')">
        <u-card-header>
          <div class="card-header-row">
            <div class="card-title-group">
              <span>{{ t('服务器状态') }}</span>
              <span class="title-note">{{ t('点击查看明细') }}</span>
            </div>
          </div>
        </u-card-header>
        <u-card-content class="fill-content">
          <div v-if="!servers.length" class="kernel-error">{{ t('正在加载服务器状态…') }}</div>
          <div v-else class="server-total">
            <strong>{{ onlineCount }}</strong>
            <span>/ {{ servers.length }} {{ t('台在线') }}</span>
          </div>
          <div class="server-flags">
            <div>
              <span>{{ t('离线') }}</span>
              <strong :class="{ 'is-warn': offlineCount > 0 }">{{ offlineCount }}</strong>
            </div>
            <div>
              <span>{{ t('待应用') }}</span>
              <strong :class="{ 'is-warn': pendingServers.length > 0 }">{{ pendingServers.length }}</strong>
            </div>
          </div>
          <div class="sub-stats">
            <div>
              <span>{{ t('本机内核') }}</span>
              <strong>{{ status?.version ? `v${status.version}` : '-' }}</strong>
            </div>
            <div>
              <span>{{ t('本机运行时长') }}</span>
              <strong>{{ formatUptime(uptimeSeconds) }}</strong>
            </div>
          </div>
        </u-card-content>
      </u-card>
    </div>

    <u-card class="dash-card">
      <u-card-header>
        <div class="card-header-row">
          <div class="card-title-group">
            <span>{{ t('流量时段分布') }}</span>
            <span class="title-note">{{ t('分时数据从本次升级后开始累计，无法回填历史') }}</span>
          </div>
          <u-segment v-model="trafficMode" :items="trafficModeItems" />
        </div>
      </u-card-header>
      <u-card-content>
        <div v-if="trafficMode === 'today'" v-loading="trafficChartLoading && !todaySeries" class="chart-block">
          <div class="kpi-strip">
            <div class="kpi-item">
              <span>{{ t('今日总流量') }}</span>
              <strong>{{ formatBytes(todayKPI.total) }}</strong>
            </div>
            <div class="kpi-item">
              <span>{{ t('上行 / 下行') }}</span>
              <strong>{{ formatBytes(todayKPI.up) }} / {{ formatBytes(todayKPI.down) }}</strong>
            </div>
            <div class="kpi-item">
              <span>{{ t('高峰时段') }}</span>
              <strong>{{ todayPeakLabel() }}</strong>
            </div>
            <div class="kpi-item">
              <span>{{ t('高峰占比') }}</span>
              <strong>{{ todayKPI.total > 0 ? `${(todayKPI.share * 100).toFixed(0)}%` : '—' }}</strong>
            </div>
          </div>
          <ChartCanvas :config="todayChartConfig" :height="260" />
        </div>

        <div v-else class="chart-block">
          <div class="kpi-strip">
            <div class="kpi-item">
              <span>{{ t('近 7 天总流量') }}</span>
              <strong>{{ formatBytes(heatmap.total) }}</strong>
            </div>
            <div class="kpi-item">
              <span>{{ t('最忙时段') }}</span>
              <strong>{{ heatmap.maxLabel }}</strong>
            </div>
          </div>
          <div class="heatmap-scroll">
            <div class="heatmap">
              <div class="heatmap-hours">
                <span class="heatmap-day-spacer" />
                <span v-for="hour in 24" :key="hour" class="heatmap-hour">
                  {{ (hour - 1) % 3 === 0 ? pad2(hour - 1) : '' }}
                </span>
              </div>
              <div v-for="day in heatmap.days" :key="day.key" class="heatmap-row">
                <span class="heatmap-day">
                  {{ day.label }}
                  <em>{{ day.dateLabel }}</em>
                </span>
                <i
                  v-for="cell in day.cells"
                  :key="cell.hour"
                  class="heatmap-cell"
                  :style="heatCellStyle(cell)"
                  :title="heatCellTitle(day, cell)"
                />
              </div>
            </div>
          </div>
          <div class="heatmap-legend">
            <span>{{ t('低') }}</span>
            <i :style="{ background: heatmapGradient }" />
            <span>{{ t('高') }}</span>
            <span class="heatmap-legend-note">{{ t('格子越亮表示该时段流量越大') }}</span>
          </div>
        </div>
      </u-card-content>
    </u-card>

    <u-card class="dash-card">
      <u-card-header>
        <div class="card-header-row">
          <div class="card-title-group">
            <span>{{ t('服务器流量排名') }}</span>
            <span class="title-note">{{ t('按入站归属汇总，点击服务器可筛选下方入站趋势') }}</span>
          </div>
          <u-segment v-model="rankRange" :items="rankRangeItems" />
        </div>
      </u-card-header>
      <u-card-content>
        <div class="kpi-strip kpi-strip--compact">
          <div class="kpi-item">
            <span>{{ t('区间总流量') }}</span>
            <strong>{{ formatBytes(rankTotal) }}</strong>
          </div>
          <div class="kpi-item">
            <span>{{ t('在线服务器') }}</span>
            <strong>{{ onlineCount }}/{{ servers.length }}</strong>
          </div>
          <div class="kpi-item">
            <span>{{ t('流量最高') }}</span>
            <strong>{{ rankTop }}</strong>
          </div>
        </div>
        <div v-loading="serverTrafficLoading && !serverTraffic" class="rank-list">
          <button
            v-for="row in rankRows"
            :key="row.serverId"
            type="button"
            class="rank-row"
            :class="{ 'is-active': row.serverId === selectedServerId }"
            @click="selectRankServer(row)"
          >
            <span class="rank-name">
              {{ row.name }}
              <u-tag v-if="row.local" type="info">{{ t('本机') }}</u-tag>
            </span>
            <span class="rank-bar"><i :style="{ width: rankBarWidth(row) }" /></span>
            <span class="rank-value">{{ formatBytes(row.total) }}</span>
            <span class="rank-share">{{ rankShare(row) }}</span>
          </button>
          <div v-if="!rankRows.length" class="kernel-error">{{ t('暂无流量数据') }}</div>
        </div>
      </u-card-content>
    </u-card>

    <div class="dashboard-grid charts-grid">
      <u-card class="dash-card">
        <u-card-header class="chart-header">
          <div class="card-header-row">
            <div class="card-title-group">
              <span>{{ t('入站流量趋势') }}</span>
              <span class="title-note">{{ t('按入站拆分，柱高为上下行合计') }}</span>
              <u-button v-if="selectedServer" text type="primary" size="small" @click="clearRankFilter">
                {{ t('仅看：{name} ✕', { name: selectedServer.name }) }}
              </u-button>
            </div>
            <u-segment v-model="inboundRange" :items="inboundRangeItems" />
          </div>
        </u-card-header>
        <u-card-content class="fill-content">
          <div class="kpi-strip kpi-strip--compact">
            <div class="kpi-item">
              <span>{{ t('区间总量') }}</span>
              <strong>{{ formatBytes(inboundKPI.total) }}</strong>
            </div>
            <div class="kpi-item">
              <span>{{ t('最忙入站') }}</span>
              <strong>{{ inboundKPI.busiest }}</strong>
            </div>
            <div class="kpi-item">
              <span>{{ t('入站数') }}</span>
              <strong>{{ inboundKPI.count }}</strong>
            </div>
          </div>
          <div v-loading="inboundLoading && !inboundSeries" class="chart-host">
            <ChartCanvas :config="inboundChartConfig" :height="320" fill />
          </div>
        </u-card-content>
      </u-card>

      <u-card class="dash-card">
        <u-card-header class="chart-header">
          <div class="card-header-row">
            <div class="card-title-group">
              <span>{{ t('入站稳定性') }}</span>
              <u-tip :content="inboundHealthTip" direction="bottom" alignment="start" :style="tipStyle">
                <u-icon :size="14" class="title-tip"><QuestionFilled /></u-icon>
              </u-tip>
              <span class="title-note">{{ t('近 24 小时连接错误统计') }}</span>
            </div>
          </div>
        </u-card-header>
        <u-card-content class="fill-content">
          <div class="kpi-strip kpi-strip--compact">
            <div class="kpi-item">
              <span>{{ t('连接尝试') }}</span>
              <strong>{{ inboundHealthKPI.connections }}</strong>
            </div>
            <div class="kpi-item">
              <span>{{ t('错误日志') }}</span>
              <strong>{{ inboundHealthKPI.errors }}</strong>
            </div>
            <div class="kpi-item">
              <span>{{ t('错误率') }}</span>
              <strong>{{ inboundHealthKPI.connections > 0 ? `${inboundHealthKPI.errorRate.toFixed(2)}%` : '—' }}</strong>
            </div>
          </div>
          <div v-loading="inboundHealthLoading && !inboundHealth" class="chart-host">
            <ChartCanvas :config="inboundHealthChartConfig" :height="320" fill />
          </div>
        </u-card-content>
      </u-card>
    </div>

  </div>
</template>

<style scoped>
.dashboard {
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding-bottom: 8px;
}

.dashboard-grid {
  display: grid;
  gap: 16px;
}

.top-grid {
  grid-template-columns: 1.15fr 0.85fr 1.15fr;
}

.charts-grid {
  grid-template-columns: 1.1fr 1fr;
}

.dashboard-grid > .dash-card {
  min-width: 0;
}

/* 卡片纵向排布，内容区才能撑满卡高；入场按阅读顺序逐卡错峰轻抬，路由切回仪表盘重新挂载时会再次播放 */
.dash-card {
  display: flex;
  flex-direction: column;
  animation: dash-card-in 480ms cubic-bezier(0.22, 1, 0.36, 1) both;
}

.top-grid > .dash-card:nth-child(1) {
  animation-delay: 0ms;
}

.top-grid > .dash-card:nth-child(2) {
  animation-delay: 60ms;
}

.top-grid > .dash-card:nth-child(3) {
  animation-delay: 120ms;
}

.dashboard > .dash-card {
  animation-delay: 180ms;
}

.charts-grid > .dash-card:nth-child(1) {
  animation-delay: 240ms;
}

.charts-grid > .dash-card:nth-child(2) {
  animation-delay: 300ms;
}

@keyframes dash-card-in {
  from {
    opacity: 0;
    transform: translateY(16px) scale(0.985);
  }

  to {
    opacity: 1;
    transform: none;
  }
}

@media (prefers-reduced-motion: reduce) {
  .dash-card {
    animation: none;
  }
}

/* 布局取全局 card-header-row，这里只补本页的宽松间距与标题说明 */
.card-header-row {
  flex-wrap: wrap;
  gap: var(--u-gap-large);
}

.card-title-group {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  flex-wrap: wrap;
}

.title-tip {
  color: var(--u-text-color-assist);
  cursor: help;
}

.title-note {
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
  font-weight: 400;
}

/* ---------- 顶部三卡 ---------- */

/* 实时速率：数值在左、曲线在右并排，卡高与旁边两张卡拉平；窄屏放不下时改回上下排 */
.rate-body {
  display: flex;
  flex: 1;
  align-items: stretch;
  gap: 12px 24px;
}

.rate-head {
  display: grid;
  grid-template-columns: repeat(2, max-content);
  gap: 12px;
}

.rate-metric {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.stat-label {
  font-size: var(--u-font-size-main-small);
  color: var(--u-text-color-main);
}

/* 定住数值列宽（按「99.99 KB/s」留位），位数变化时右侧曲线不抖 */
.stat-value {
  min-width: 5.4em;
  font-size: var(--u-font-size-title-large);
  font-weight: 650;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.stat-value.is-up {
  color: var(--u-color-success);
}

.stat-value.is-down {
  color: var(--u-color-primary);
}

.sparkline {
  flex: 1;
  align-self: center;
}

.user-total {
  display: flex;
  align-items: baseline;
  gap: 8px;
}

.user-total strong {
  font-size: 30px;
  line-height: 1;
  font-variant-numeric: tabular-nums;
}

.user-total span {
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
}

/* 次级指标行：贴卡片底部通栏排开，标签与数值同行，只靠留白和字重分层 */
.sub-stats {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 8px 24px;
  margin-top: auto;
  padding-top: 16px;
}

.sub-stats > div {
  display: flex;
  align-items: baseline;
  gap: 6px;
}

.sub-stats span {
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
}

.sub-stats strong {
  font-size: 16px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.kernel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.server-card {
  cursor: pointer;
}

.server-total {
  display: flex;
  align-items: baseline;
  gap: 8px;
}

.server-total strong {
  font-size: 30px;
  line-height: 1;
  font-variant-numeric: tabular-nums;
}

.server-total span {
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
}

.server-flags {
  display: flex;
  gap: 24px;
  margin-top: 14px;
}

.server-flags > div {
  display: flex;
  align-items: baseline;
  gap: 6px;
}

.server-flags span {
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
}

.server-flags strong {
  font-size: 16px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.server-flags strong.is-warn {
  color: var(--u-color-warning);
}

.kernel-error {
  margin-top: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--u-color-warning);
  font-size: var(--u-font-size-main-small);
}

/* ---------- 服务器流量排名 ---------- */

.rank-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-height: 72px;
}

.rank-row {
  display: grid;
  grid-template-columns: minmax(120px, 200px) minmax(0, 1fr) 92px 52px;
  align-items: center;
  gap: 14px;
  padding: 8px 10px;
  border: 1px solid transparent;
  border-radius: var(--u-radius-small);
  background: transparent;
  color: inherit;
  text-align: left;
  cursor: pointer;
  transition: background var(--u-transition-fast) var(--u-transition-ease-out),
    border-color var(--u-transition-fast) var(--u-transition-ease-out);
}

.rank-row:hover {
  background: var(--u-bg-color-middle);
}

.rank-row.is-active {
  border-color: var(--u-color-primary);
  background: var(--u-bg-color-middle);
}

.rank-name {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 600;
}

.rank-name .u-tag {
  flex: none;
}

.rank-bar {
  display: block;
  height: 8px;
  overflow: hidden;
  border-radius: 999px;
  background: var(--u-bg-color-middle);
}

.rank-bar i {
  display: block;
  height: 100%;
  border-radius: 999px;
  background: var(--u-color-primary);
  transition: width 380ms var(--u-transition-ease-out);
}

.rank-value,
.rank-share {
  font-variant-numeric: tabular-nums;
  text-align: right;
}

.rank-share {
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
}

/* ---------- KPI 条 ---------- */

.kpi-strip {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px;
  margin-bottom: 16px;
}

.kpi-strip--compact {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}

.kpi-item {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
  padding: 10px 12px;
  border: 1px solid var(--u-border-color);
  border-radius: var(--u-radius-default);
  background: var(--u-bg-color-middle);
}

.kpi-item span {
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
}

.kpi-item strong {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 16px;
  font-variant-numeric: tabular-nums;
}

/* 内容区撑满卡高并纵向排布，贴底元素用 margin-top: auto */
.fill-content {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-height: 0;
}

/* 并排的两张图表卡：卡头都预留一行控件的高度，带 segment 的与不带的等高，KPI 条和图表起点才对得齐 */
.chart-header {
  display: flex;
  align-items: center;
  min-height: var(--u-form-component-height-default);
}

.chart-block {
  min-height: 300px;
}

.chart-host {
  position: relative;
  flex: 1;
  display: flex;
  flex-direction: column;
  min-height: 320px;
}

/* ---------- 热力图 ---------- */

.heatmap-scroll {
  overflow-x: auto;
  padding-bottom: 2px;
}

.heatmap {
  min-width: 680px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.heatmap-hours,
.heatmap-row {
  display: grid;
  grid-template-columns: 58px repeat(24, minmax(0, 1fr));
  gap: 3px;
  align-items: center;
}

.heatmap-hour {
  color: var(--u-text-color-assist);
  font-size: 10px;
  text-align: left;
  font-variant-numeric: tabular-nums;
}

.heatmap-day {
  display: flex;
  flex-direction: column;
  color: var(--u-text-color-main);
  font-size: 11px;
  line-height: 1.15;
}

.heatmap-day em {
  color: var(--u-text-color-assist);
  font-style: normal;
  font-size: 10px;
}

.heatmap-cell {
  display: block;
  height: 24px;
  border: 1px solid transparent;
  border-radius: 4px;
  transition: transform 0.15s ease, filter 0.15s ease;
}

.heatmap-cell:hover {
  transform: scale(1.12);
  filter: saturate(1.15);
}

.heatmap-legend {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 12px;
  color: var(--u-text-color-second);
  font-size: 10px;
}

.heatmap-legend i {
  display: block;
  width: 120px;
  height: 6px;
  border-radius: 999px;
}

.heatmap-legend-note {
  margin-left: auto;
  color: var(--u-text-color-assist);
}

/* ---------- 响应式 ---------- */

@media (max-width: 1280px) {
  .top-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .top-grid > .dash-card:first-child {
    grid-column: 1 / -1;
  }
}

@media (max-width: 1080px) {
  .charts-grid {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 760px) {
  .top-grid {
    grid-template-columns: 1fr;
  }

  .top-grid > .dash-card:first-child {
    grid-column: auto;
  }

  .kpi-strip,
  .kpi-strip--compact {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .rate-body {
    flex-direction: column;
  }

  .sparkline {
    flex: none;
  }

  .rank-row {
    grid-template-columns: minmax(0, 1fr) 76px 44px;
    gap: 10px;
  }

  .rank-bar {
    display: none;
  }
}

/* 嵌入 AI 右侧面板时按容器宽度收窄：视口可能很宽，media query 不反映面板实际宽度 */
@container (max-width: 900px) {
  .top-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .top-grid > .dash-card:first-child {
    grid-column: 1 / -1;
  }

  .charts-grid {
    grid-template-columns: 1fr;
  }
}

@container (max-width: 560px) {
  .top-grid {
    grid-template-columns: 1fr;
  }

  .top-grid > .dash-card:first-child {
    grid-column: auto;
  }

  .kpi-strip,
  .kpi-strip--compact {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .rate-body {
    flex-direction: column;
  }

  .sparkline {
    flex: none;
  }

  .rank-row {
    grid-template-columns: minmax(0, 1fr) 76px 44px;
    gap: 10px;
  }

  .rank-bar {
    display: none;
  }
}
</style>
