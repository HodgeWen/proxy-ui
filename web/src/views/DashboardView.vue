<!-- 仪表盘：内核只读状态、实时速率与 60 秒曲线、用户统计、分时流量/热力图、入站趋势与连接健康度、按订阅用户累计流量 -->
<script setup lang="ts">
import {
  UAlert,
  UButton,
  UCard,
  UCardContent,
  UCardHeader,
  USegment,
  UTable,
  UTag,
  defineTableColumns,
  vLoading,
} from '@veltra/desktop'
import { ChartPie } from '@veltra/icons/normal'
import { computed, onBeforeUnmount, onMounted, shallowRef, watch } from 'vue'
import { useRouter } from 'vue-router'

import { fetchKernelStatus } from '../api/kernel'
import type { KernelStatus } from '../api/kernel'
import {
  browserTZOffset,
  fetchInboundHealth,
  fetchRealtimeStats,
  fetchTrafficSeries,
  fetchUserTraffic,
} from '../api/stats'
import type {
  InboundHealthResp,
  RealtimeStats,
  TrafficSeriesPoint,
  TrafficSeriesResp,
  UserTrafficNode,
  UserTrafficRow,
} from '../api/stats'
import ChartCanvas from '../components/ChartCanvas.vue'
import EmptyState from '../components/EmptyState.vue'
import KernelLogDialog from '../components/KernelLogDialog.vue'
import { protocolDef } from '../inbound-schema'
import type { ChartConfiguration, ChartDataset, TooltipItem } from '../utils/chart'
import { useChartPalette, withAlpha } from '../utils/chart-theme'
import type { ChartPalette } from '../utils/chart-theme'
import { formatBytes, formatDateTime, formatUptime } from '../utils/format'

const router = useRouter()
const palette = useChartPalette()

// ---------- 内核状态（只读） ----------

const status = shallowRef<KernelStatus | null>(null)
const logVisible = shallowRef(false)

async function refreshStatus() {
  try {
    status.value = await fetchKernelStatus()
  } catch {
    // 静默：下轮轮询重试
  }
}

// ---------- 实时速率 + 60 秒曲线 ----------

const REALTIME_SAMPLES = 60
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
          label: '上行',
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
          label: '下行',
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

// ---------- 按订阅用户累计流量 ----------

const trafficRows = shallowRef<UserTrafficRow[]>([])
const trafficLoading = shallowRef(true)
const trafficColumns = defineTableColumns([
  { key: 'name', name: '用户', minWidth: 220 },
  { key: 'status', name: '状态', width: 150 },
  { key: 'uploadBytes', name: '累计上传', width: 130, align: 'right' },
  { key: 'downloadBytes', name: '累计下载', width: 130, align: 'right' },
  { key: 'totalBytes', name: '合计', width: 130, align: 'right' },
  { key: 'nodeCount', name: '节点数', width: 90, align: 'center' },
])

async function refreshTraffic() {
  trafficLoading.value = true
  try {
    trafficRows.value = await fetchUserTraffic()
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    trafficLoading.value = false
  }
}

const userStats = computed(() => ({
  total: trafficRows.value.length,
  revoked: trafficRows.value.filter((row) => row.revoked).length,
  expired: trafficRows.value.filter((row) => row.expired && !row.revoked).length,
  overQuota: trafficRows.value.filter((row) => row.overQuota && !row.revoked && !row.expired).length,
}))

interface StatusTag {
  label: string
  type: 'success' | 'warning' | 'danger' | 'info'
}

function statusTags(row: Record<string, any>): StatusTag[] {
  const tags: StatusTag[] = []
  if (row.revoked) tags.push({ label: '已停用', type: 'danger' })
  if (row.expired) tags.push({ label: '已到期', type: 'warning' })
  if (row.overQuota) tags.push({ label: '超额', type: 'danger' })
  if (!tags.length) tags.push(row.nodeCount > 0 ? { label: '正常', type: 'success' } : { label: '无节点', type: 'info' })
  return tags
}

function nodeStatus(node: UserTrafficNode): StatusTag {
  if (node.suspended) return { label: '已暂停', type: 'warning' }
  if (!node.enabled) return { label: '未启用', type: 'info' }
  return { label: '正常', type: 'success' }
}

function formatExpiry(value: string | null): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return ''
  return date.toLocaleDateString('zh-CN', { year: 'numeric', month: '2-digit', day: '2-digit' })
}

// ---------- 流量时段分布（今天 / 近 7 天热力） ----------

type TrafficMode = 'today' | 'heatmap'
const trafficMode = shallowRef<TrafficMode>('today')
const trafficModeItems = [
  { label: '今天', value: 'today' },
  { label: '时段热力', value: 'heatmap' },
]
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
          label: '上行',
          data: points.map((point) => point.up),
          backgroundColor: withAlpha(p.up, 0.82),
          hoverBackgroundColor: p.up.solid,
          stack: 'traffic',
          borderRadius: 3,
          borderSkipped: false,
        },
        {
          label: '下行',
          data: points.map((point) => point.down),
          backgroundColor: withAlpha(p.down, 0.72),
          hoverBackgroundColor: p.down.solid,
          stack: 'traffic',
          borderRadius: 3,
          borderSkipped: false,
        },
      ],
    },
    options: barOptions(p, true, (ctx) => `${ctx.dataset.label ?? ''}：${formatBytes(Number(ctx.raw))}`),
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
    const day: HeatmapDay = {
      key: `${date.getFullYear()}-${date.getMonth()}-${date.getDate()}`,
      label: `周${'日一二三四五六'[date.getDay()]}`,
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
  return `${day.label} ${pad2(cell.hour)}:00–${pad2((cell.hour + 1) % 24)}:00 · ${formatBytes(cell.value)}`
}

const heatmapGradient = computed(() => {
  const p = palette.value
  return `linear-gradient(90deg, ${withAlpha(p.up, 0.06)}, ${withAlpha(p.up, 0.9)})`
})

// ---------- 入站流量趋势 ----------

type InboundRange = '24h' | '7d'
const inboundRange = shallowRef<InboundRange>('24h')
const inboundRangeItems = [
  { label: '24 小时', value: '24h' },
  { label: '近 7 天', value: '7d' },
]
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

const inboundKPI = computed(() => {
  const resp = inboundSeries.value
  if (!resp) return { total: 0, busiest: '—', count: 0 }
  const ranked = [...resp.series].sort((a, b) => b.up + b.down - (a.up + a.down))
  const busiest = ranked.length && ranked[0].up + ranked[0].down > 0 ? ranked[0].key : '—'
  return { total: resp.total.up + resp.total.down, busiest, count: resp.series.length }
})

const inboundColumns = defineTableColumns([
  { key: 'inbound', name: '入站', minWidth: 130 },
  { key: 'up', name: '上行', width: 100, align: 'right' },
  { key: 'down', name: '下行', width: 100, align: 'right' },
  { key: 'total', name: '合计', width: 100, align: 'right' },
])
const inboundRows = computed(() =>
  (inboundSeries.value?.series ?? []).map((series) => ({
    inbound: series.key,
    up: formatBytes(series.up),
    down: formatBytes(series.down),
    total: formatBytes(series.up + series.down),
  })),
)

type InboundChartDataset = ChartDataset<'bar'> & { up: number[]; down: number[] }

const inboundChartConfig = computed<ChartConfiguration<'bar'>>(() => {
  const p = palette.value
  const resp = inboundSeries.value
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
      return `${dataset.label}：上行 ${formatBytes(dataset.up[ctx.dataIndex] ?? 0)} · 下行 ${formatBytes(dataset.down[ctx.dataIndex] ?? 0)}`
    }),
  }
})

// ---------- 入站连接健康度 ----------

const inboundHealth = shallowRef<InboundHealthResp | null>(null)
const inboundHealthLoading = shallowRef(true)
const healthColumns = defineTableColumns([
  { key: 'inbound', name: '入站', minWidth: 130 },
  { key: 'connections', name: '连接数', width: 90, align: 'right' },
  { key: 'errors', name: '错误数', width: 80, align: 'right' },
  { key: 'errorRateText', name: '错误率', width: 90, align: 'right' },
  { key: 'lastErrorText', name: '最近错误', width: 170 },
])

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

const inboundHealthRows = computed(() =>
  (inboundHealth.value?.series ?? []).map((series) => ({
    inbound: series.inbound,
    connections: series.connections,
    errors: series.errors,
    errorRateText: series.connections > 0 ? `${(series.errorRate * 100).toFixed(2)}%` : '—',
    lastErrorText: series.lastErrorAt ? formatDateTime(series.lastErrorAt) : '—',
  })),
)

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
      (ctx) => `${ctx.dataset.label ?? ''}：${Number(ctx.raw)} 个错误`,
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

// ---------- 轮询（页面不可见时跳过，省请求与渲染） ----------

function whenVisible(fn: () => Promise<void>) {
  return () => {
    if (!document.hidden) void fn()
  }
}

const timers: ReturnType<typeof setInterval>[] = []

onMounted(() => {
  void refreshStatus()
  void refreshRealtime()
  void refreshTraffic()
  void refreshTrafficCharts()
  void refreshInbound()
  void refreshInboundHealth()
  timers.push(
    setInterval(whenVisible(refreshStatus), 2000),
    setInterval(whenVisible(refreshRealtime), 1000),
    setInterval(whenVisible(refreshTraffic), 15000),
    setInterval(whenVisible(refreshTrafficCharts), 60000),
    setInterval(whenVisible(refreshInbound), 60000),
    setInterval(whenVisible(refreshInboundHealth), 60000),
  )
})

watch(inboundRange, () => void refreshInbound())

onBeforeUnmount(() => timers.forEach(clearInterval))

// ---------- 格式化 ----------

function formatRate(n: number): string {
  return `${formatBytes(n)}/s`
}
</script>

<template>
  <div class="dashboard">
    <!-- pendingChanges：热应用失败后内核一直跑回滚配置，必须常驻提示（而非只在保存时弹一次） -->
    <u-alert v-if="status?.pendingChanges" type="warning" class="dash-alert">
      有配置未生效：内核热应用失败，正在回滚的旧配置上运行，重新保存相关配置可重试。
    </u-alert>

    <div class="dashboard-grid top-grid">
      <u-card class="dash-card">
        <u-card-header>实时速率</u-card-header>
        <u-card-content>
          <div class="rate-head">
            <div class="rate-metric">
              <span class="stat-label">上传速率</span>
              <span class="stat-value is-up">{{ realtime ? formatRate(realtime.up) : 'N/A' }}</span>
            </div>
            <div class="rate-metric">
              <span class="stat-label">下载速率</span>
              <span class="stat-value is-down">{{ realtime ? formatRate(realtime.down) : 'N/A' }}</span>
            </div>
          </div>
          <ChartCanvas :config="sparklineConfig" :height="64" class="sparkline" />
          <div class="hint">最近 60 秒采样</div>
        </u-card-content>
      </u-card>

      <u-card class="dash-card">
        <u-card-header>用户统计</u-card-header>
        <u-card-content>
          <div class="user-total">
            <strong>{{ userStats.total }}</strong>
            <span>位订阅用户</span>
          </div>
          <div class="mini-stats">
            <div class="mini-stat">
              <span>停用</span>
              <strong>{{ userStats.revoked }}</strong>
            </div>
            <div class="mini-stat">
              <span>到期</span>
              <strong>{{ userStats.expired }}</strong>
            </div>
            <div class="mini-stat">
              <span>超额</span>
              <strong>{{ userStats.overQuota }}</strong>
            </div>
          </div>
        </u-card-content>
      </u-card>

      <u-card class="dash-card">
        <u-card-header>
          <div class="card-header-row">
            <span>内核状态</span>
            <u-button size="small" @click="logVisible = true">查看日志</u-button>
          </div>
        </u-card-header>
        <u-card-content>
          <div class="kernel-head">
            <u-tag :type="status ? (status.running ? 'success' : 'info') : 'info'">
              {{ status ? (status.running ? '运行中' : '已停止') : '加载中…' }}
            </u-tag>
            <span class="kernel-version">v{{ status?.version || '-' }}</span>
          </div>
          <div class="kernel-meta-grid">
            <div>
              <span>运行时长</span>
              <strong>{{ formatUptime(status?.uptimeSeconds) }}</strong>
            </div>
            <div>
              <span>运行模式</span>
              <strong>内置内核</strong>
            </div>
          </div>
          <div
            v-if="status && !status.running && status.error"
            class="kernel-error"
            :title="`启动失败：${status.error}。修正配置后重新保存任一配置，内核会自动重建。`"
          >
            启动失败：{{ status.error }}
          </div>
        </u-card-content>
      </u-card>
    </div>

    <u-card class="dash-card">
      <u-card-header>
        <div class="card-header-row">
          <div class="card-title-group">
            <span>流量时段分布</span>
            <span class="title-note">分时数据从本次升级后开始累计，无法回填历史</span>
          </div>
          <u-segment v-model="trafficMode" :items="trafficModeItems" />
        </div>
      </u-card-header>
      <u-card-content>
        <div v-if="trafficMode === 'today'" v-loading="trafficChartLoading && !todaySeries" class="chart-block">
          <div class="kpi-strip">
            <div class="kpi-item">
              <span>今日总流量</span>
              <strong>{{ formatBytes(todayKPI.total) }}</strong>
            </div>
            <div class="kpi-item">
              <span>上行 / 下行</span>
              <strong>{{ formatBytes(todayKPI.up) }} / {{ formatBytes(todayKPI.down) }}</strong>
            </div>
            <div class="kpi-item">
              <span>高峰时段</span>
              <strong>{{ todayPeakLabel() }}</strong>
            </div>
            <div class="kpi-item">
              <span>高峰占比</span>
              <strong>{{ todayKPI.total > 0 ? `${(todayKPI.share * 100).toFixed(0)}%` : '—' }}</strong>
            </div>
          </div>
          <ChartCanvas :config="todayChartConfig" :height="260" />
        </div>

        <div v-else class="chart-block">
          <div class="kpi-strip">
            <div class="kpi-item">
              <span>近 7 天总流量</span>
              <strong>{{ formatBytes(heatmap.total) }}</strong>
            </div>
            <div class="kpi-item">
              <span>最忙时段</span>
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
            <span>低</span>
            <i :style="{ background: heatmapGradient }" />
            <span>高</span>
            <span class="heatmap-legend-note">格子越亮表示该时段流量越大</span>
          </div>
        </div>
      </u-card-content>
    </u-card>

    <div class="dashboard-grid charts-grid">
      <u-card class="dash-card">
        <u-card-header>
          <div class="card-header-row">
            <div class="card-title-group">
              <span>入站流量趋势</span>
              <span class="title-note">按入站拆分，柱高为上下行合计</span>
            </div>
            <u-segment v-model="inboundRange" :items="inboundRangeItems" />
          </div>
        </u-card-header>
        <u-card-content>
          <div class="kpi-strip kpi-strip--compact">
            <div class="kpi-item">
              <span>区间总量</span>
              <strong>{{ formatBytes(inboundKPI.total) }}</strong>
            </div>
            <div class="kpi-item">
              <span>最忙入站</span>
              <strong>{{ inboundKPI.busiest }}</strong>
            </div>
            <div class="kpi-item">
              <span>入站数</span>
              <strong>{{ inboundKPI.count }}</strong>
            </div>
          </div>
          <div v-loading="inboundLoading && !inboundSeries" class="chart-host">
            <ChartCanvas :config="inboundChartConfig" :height="320" />
          </div>
          <div class="table-wrap inbound-table">
            <u-table :columns="inboundColumns" :data="inboundRows" row-key="inbound" size="small" stripe />
          </div>
        </u-card-content>
      </u-card>

      <u-card class="dash-card">
        <u-card-header>
          <div class="card-header-row">
            <div class="card-title-group">
              <span>入站稳定性</span>
              <span class="title-note">连接错误率，不是网络层丢包率</span>
            </div>
          </div>
        </u-card-header>
        <u-card-content>
          <div class="kpi-strip kpi-strip--compact">
            <div class="kpi-item">
              <span>连接尝试</span>
              <strong>{{ inboundHealthKPI.connections }}</strong>
            </div>
            <div class="kpi-item">
              <span>错误日志</span>
              <strong>{{ inboundHealthKPI.errors }}</strong>
            </div>
            <div class="kpi-item">
              <span>错误率</span>
              <strong>{{ inboundHealthKPI.connections > 0 ? `${inboundHealthKPI.errorRate.toFixed(2)}%` : '—' }}</strong>
            </div>
          </div>
          <div v-loading="inboundHealthLoading && !inboundHealth" class="chart-host">
            <ChartCanvas :config="inboundHealthChartConfig" :height="250" />
          </div>
          <div class="table-wrap health-table">
            <u-table :columns="healthColumns" :data="inboundHealthRows" row-key="inbound" size="small" stripe />
          </div>
          <p class="hint">
            握手失败、认证失败、异常断开、公网端口扫描都会被计入错误，因此这里反映的是「连接健康度」，不是链路丢包。
          </p>
        </u-card-content>
      </u-card>
    </div>

    <u-card class="dash-card">
      <u-card-header>
        <div class="card-header-row">
          <div class="card-title-group">
            <span>按用户累计流量</span>
            <span class="title-note">订阅用户一行，点击行首箭头展开当前节点明细</span>
          </div>
          <u-button :loading="trafficLoading" @click="refreshTraffic">刷新</u-button>
        </div>
      </u-card-header>
      <u-card-content>
        <div v-loading="trafficLoading && !trafficRows.length" class="table-wrap">
          <u-table
            :columns="trafficColumns"
            :data="trafficRows"
            row-key="tokenId"
            stripe
            expandable
          >
            <template #column:name="{ rowData }">
              <div class="user-cell">
                <div class="user-line">
                  <span class="mono">{{ rowData.name || '未命名用户' }}</span>
                  <span v-if="rowData.removedBytes > 0" class="traffic-note">
                    另有 {{ formatBytes(rowData.removedBytes) }} 已移除节点历史流量
                  </span>
                </div>
                <div class="user-meta">
                  <span v-if="rowData.trafficLimitBytes > 0">配额 {{ formatBytes(rowData.trafficLimitBytes) }}</span>
                  <span v-if="rowData.expiresAt">到期 {{ formatExpiry(rowData.expiresAt) }}</span>
                  <span v-if="!rowData.trafficLimitBytes && !rowData.expiresAt">不限配额 · 永久有效</span>
                </div>
              </div>
            </template>
            <template #column:status="{ rowData }">
              <div class="tag-row">
                <u-tag v-for="tag in statusTags(rowData)" :key="tag.label" :type="tag.type">
                  {{ tag.label }}
                </u-tag>
              </div>
            </template>
            <template #column:uploadBytes="{ rowData }">
              {{ formatBytes(rowData.uploadBytes) }}
            </template>
            <template #column:downloadBytes="{ rowData }">
              {{ formatBytes(rowData.downloadBytes) }}
            </template>
            <template #column:totalBytes="{ rowData }">
              <strong>{{ formatBytes(rowData.totalBytes) }}</strong>
            </template>
            <template #column:nodeCount="{ rowData }">
              {{ rowData.nodeCount }}
            </template>
            <template #row:expand="{ rowData }">
              <div class="node-detail">
                <div v-if="!rowData.nodes.length" class="node-empty">该用户当前没有绑定入站节点</div>
                <div v-else class="node-table">
                  <div class="node-row node-head">
                    <span>入站</span>
                    <span>协议</span>
                    <span>节点状态</span>
                    <span class="is-right">上传</span>
                    <span class="is-right">下载</span>
                  </div>
                  <div v-for="node in rowData.nodes" :key="node.userId" class="node-row">
                    <span>{{ node.inboundName }}</span>
                    <span>{{ protocolDef(node.protocol)?.name ?? node.protocol }}</span>
                    <span>
                      <u-tag :type="nodeStatus(node).type">{{ nodeStatus(node).label }}</u-tag>
                    </span>
                    <span class="is-right">{{ formatBytes(node.uploadBytes) }}</span>
                    <span class="is-right">{{ formatBytes(node.downloadBytes) }}</span>
                  </div>
                </div>
              </div>
            </template>
            <template #empty>
              <EmptyState
                v-if="!trafficLoading"
                :icon="ChartPie"
                title="暂无订阅用户"
                description="创建订阅用户并勾选入站后，这里按用户累计上传与下载，节点明细可展开查看"
                cta-text="前往订阅用户页"
                cta-plain
                @cta="router.push({ name: 'subscription' })"
              />
            </template>
          </u-table>
        </div>
      </u-card-content>
    </u-card>

    <KernelLogDialog v-model:visible="logVisible" />
  </div>
</template>

<style scoped>
.dashboard {
  padding-bottom: 8px;
}

.dash-card {
  margin-bottom: 16px;
}

.dash-alert {
  margin-bottom: 16px;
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
  margin-bottom: 0;
  min-width: 0;
}

/* 布局取全局 card-header-row，这里只补本页的宽松间距与标题说明 */
.card-header-row {
  gap: var(--u-gap-large);
}

.card-title-group {
  display: flex;
  align-items: baseline;
  gap: 10px;
  min-width: 0;
  flex-wrap: wrap;
}

.title-note {
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
  font-weight: 400;
}

/* ---------- 顶部三卡 ---------- */

.rate-head {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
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

.stat-value {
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
  margin-top: 8px;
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

.mini-stats {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 8px;
  margin-top: 16px;
}

.mini-stat {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 8px 10px;
  border: 1px solid var(--u-border-color);
  border-radius: var(--u-radius-small);
  background: var(--u-bg-color-middle);
}

.mini-stat span {
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
}

.mini-stat strong {
  font-size: 18px;
  font-variant-numeric: tabular-nums;
}

.kernel-head {
  display: flex;
  align-items: center;
  gap: 10px;
}

.kernel-version {
  color: var(--u-text-color-second);
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: var(--u-font-size-main-small);
}

.kernel-meta-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
  margin-top: 16px;
}

.kernel-meta-grid > div {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 8px 10px;
  border: 1px solid var(--u-border-color);
  border-radius: var(--u-radius-small);
  background: var(--u-bg-color-middle);
}

.kernel-meta-grid span {
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
}

.kernel-meta-grid strong {
  font-size: 14px;
  font-variant-numeric: tabular-nums;
}

.kernel-error {
  margin-top: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--u-color-warning);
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

.chart-block {
  min-height: 300px;
}

.chart-host {
  position: relative;
  min-height: 210px;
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

/* ---------- 用户表 ---------- */

.table-wrap {
  position: relative;
  min-height: 120px;
}

.user-cell {
  display: inline-flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
  vertical-align: middle;
}

.user-line {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  flex-wrap: wrap;
}

.traffic-note {
  padding: 1px 6px;
  border-radius: 999px;
  background: rgba(var(--u-color-warning-rgb), 0.12);
  color: var(--u-color-warning);
  font-size: 10px;
  white-space: nowrap;
}

.user-meta {
  display: flex;
  gap: 10px;
  color: var(--u-text-color-assist);
  font-size: 10px;
}

.tag-row {
  display: flex;
  gap: 4px;
  flex-wrap: wrap;
}

.node-detail {
  padding: 8px 16px 12px;
  background: var(--u-bg-color-middle);
}

.node-empty {
  padding: 10px 0;
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
}

.node-table {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.node-row {
  display: grid;
  grid-template-columns: minmax(120px, 1.2fr) 120px 110px minmax(100px, 0.8fr) minmax(100px, 0.8fr);
  gap: 12px;
  align-items: center;
  padding: 6px 8px;
  border-radius: var(--u-radius-small);
  font-size: var(--u-font-size-main-small);
}

.node-row:nth-child(even) {
  background: rgba(var(--u-text-color-title-rgb), 0.025);
}

.node-head {
  color: var(--u-text-color-second);
  font-size: 10px;
  font-weight: 600;
}

.node-row .is-right {
  text-align: right;
  font-variant-numeric: tabular-nums;
}

.inbound-table,
.health-table {
  margin-top: 10px;
  max-height: 220px;
  overflow: auto;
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

  .rate-head {
    grid-template-columns: 1fr;
  }

  .node-row {
    grid-template-columns: 1fr 1fr;
  }

  .node-row .is-right {
    text-align: left;
  }
}
</style>
