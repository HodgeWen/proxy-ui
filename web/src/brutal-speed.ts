// Hysteria2 Brutal 下行带宽：浏览器端测速（固定 speed.cloudflare.com）与可解释推荐。
import { t } from './i18n'

export const SPEED_TEST_ENDPOINT = 'https://speed.cloudflare.com/__down'

const WARMUP_BYTES = 64 * 1024
const PROBE_BYTES = 2 * 1024
const ROUND_BYTES = 6 * 1024 * 1024
const ROUNDS = 3
const MIN_PARTIAL_BYTES = 32 * 1024
const DOWNLOAD_TIMEOUT = 7000
const PROBE_TIMEOUT = 4000

export type SpeedTestFetch = (url: string, init: RequestInit) => Promise<Response>

export interface SpeedTestProgress {
  phase: string
  percent: number
}

export interface SpeedTestOptions {
  signal?: AbortSignal
  currentDownMbps?: number
  fetchImpl?: SpeedTestFetch
  now?: () => number
  onProgress?: (progress: SpeedTestProgress) => void
}

export interface SpeedTestReport {
  downloadMbps: number
  idleMs: number
  loadedMs: number
  loadedJitterMs: number
  recommendedMbps: number
  reason: string
}

export interface RecommendDownMbpsInput {
  downloadMbps: number
  idleMs: number
  loadedMs: number
  loadedJitterMs?: number
  currentDownMbps?: number
}

/** 中位数（忽略非有限值），空样本抛错 */
export function median(values: readonly number[]): number {
  const sorted = values.filter(Number.isFinite).sort((a, b) => a - b)
  if (!sorted.length) throw new Error(t('没有有效样本'))
  const mid = Math.floor(sorted.length / 2)
  return sorted.length % 2 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value))
}

/** 由实测吞吐、空闲/负载延迟与波动给出正整数推荐；保存的已有限速仅在未严重拥塞时保留 */
export function recommendDownMbps(input: RecommendDownMbpsInput): { mbps: number; reason: string } {
  const { downloadMbps, idleMs, loadedMs, loadedJitterMs = 0, currentDownMbps = 0 } = input
  if (![downloadMbps, idleMs, loadedMs].every((v) => Number.isFinite(v) && v > 0)) {
    throw new Error(t('测速结果无效，请重试'))
  }
  if (downloadMbps < 1) {
    throw new Error(t('当前线路过慢，实测不足 1 Mbps，暂时无法给出可靠的 Brutal 推荐，请重试'))
  }
  // 从 6% 起预留带宽。优先考虑下载引入的排队时间和波动，长距离线路的基础延迟权重较低。
  const deltaRatio = Math.max(0, loadedMs - idleMs) / Math.max(idleMs, 20)
  const margin = clamp(
    0.06 +
      0.34 * (deltaRatio / (1 + deltaRatio)) +
      0.3 * clamp(loadedJitterMs / Math.max(loadedMs, 20), 0, 1) +
      0.12 * clamp((loadedMs - 120) / 480, 0, 1),
    0.06,
    0.5,
  )
  const mbps = clamp(Math.round(downloadMbps * (1 - margin)), 1, Math.floor(downloadMbps))
  const current = Math.round(currentDownMbps)
  if (margin < 0.25 && downloadMbps >= current * 0.7 && downloadMbps <= current * 1.1 && mbps < current) {
    return { mbps: current, reason: t('实测速度接近已保存的限速，建议保留现值，避免重复下调。') }
  }
  const reserve = Math.round(margin * 100)
  const reason = margin >= 0.3
    ? t('下载时延迟升高或波动较大，建议预留约 {reserve}% 的带宽。', { reserve })
    : t('根据下载时的延迟变化和波动，建议预留约 {reserve}% 的带宽。', { reserve })
  return { mbps, reason }
}

interface SampleOptions {
  bytes: number
  timeoutMs: number
  signal: AbortSignal
  fetchImpl: SpeedTestFetch
  now: () => number
  allowPartial?: boolean
  onFirstChunk?: () => void
}

interface Sample {
  bytes: number
  durationMs: number
}

async function fetchSample(options: SampleOptions): Promise<Sample> {
  const { bytes, timeoutMs, signal, fetchImpl, now, allowPartial, onFirstChunk } = options
  const controller = new AbortController()
  const timeoutSignal = AbortSignal.timeout(timeoutMs)
  const requestSignal = AbortSignal.any([signal, controller.signal, timeoutSignal])
  const start = now()
  let received = 0
  let reader: ReadableStreamDefaultReader<Uint8Array> | undefined
  try {
    const response = await fetchImpl(`${SPEED_TEST_ENDPOINT}?bytes=${bytes}`, {
      cache: 'no-store',
      credentials: 'omit',
      redirect: 'error',
      referrerPolicy: 'no-referrer',
      signal: requestSignal,
    })
    if (response.redirected || response.status !== 200 || !response.body) {
      controller.abort()
      throw new Error(t('测速响应无效'))
    }
    reader = response.body.getReader()
    let startedProbe = false
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      const length = value?.byteLength ?? 0
      if (!length) continue
      received += length
      if (received > bytes) {
        controller.abort()
        await reader.cancel().catch(() => {})
        throw new Error('response overflow')
      }
      if (onFirstChunk && !startedProbe && received < bytes) {
        startedProbe = true
        onFirstChunk()
      }
    }
    if (received !== bytes) throw new Error('short response')
    const durationMs = now() - start
    if (!(durationMs > 0)) throw new Error('invalid timer')
    return { bytes: received, durationMs }
  } catch (error) {
    signal.throwIfAborted()
    const timedOut = timeoutSignal.aborted && !controller.signal.aborted
    if (allowPartial && timedOut && received >= MIN_PARTIAL_BYTES && received <= bytes) {
      const durationMs = now() - start
      if (durationMs > 0) return { bytes: received, durationMs }
    }
    throw error
  } finally {
    reader?.releaseLock()
  }
}

export async function runSpeedTest(options: SpeedTestOptions = {}): Promise<SpeedTestReport> {
  const { currentDownMbps, fetchImpl = (url, init) => fetch(url, init), now = () => performance.now(), onProgress } = options
  const signal = options.signal ?? new AbortController().signal
  const base = { signal, fetchImpl, now }
  const idleSamples: number[] = []
  signal.throwIfAborted()
  try {
    onProgress?.({ phase: t('预热连接'), percent: 3 })
    await fetchSample({ ...base, bytes: WARMUP_BYTES, timeoutMs: PROBE_TIMEOUT })
    for (let i = 0; i < 3; i++) {
      signal.throwIfAborted()
      onProgress?.({ phase: t('测量空闲延迟 {current}/{total}', { current: i + 1, total: 3 }), percent: 10 + i * 6 })
      idleSamples.push((await fetchSample({ ...base, bytes: PROBE_BYTES, timeoutMs: PROBE_TIMEOUT })).durationMs)
    }
  } catch {
    signal.throwIfAborted()
    throw new Error(t('测速失败，请确认客户端已连接待测节点后重试'))
  }

  const pairs: { mbps: number; loadedMs: number }[] = []
  for (let round = 0; round < ROUNDS; round++) {
    signal.throwIfAborted()
    onProgress?.({ phase: t('下载测速 {current}/{total}', { current: round + 1, total: ROUNDS }), percent: 30 + round * 20 })
    // 首包之前还没有下载负载。探测和下载并行，每轮等两者都结束后才开始下一轮。
    let probe: Promise<Sample | null> | undefined
    const sample = await fetchSample({
      ...base,
      bytes: ROUND_BYTES,
      timeoutMs: DOWNLOAD_TIMEOUT,
      allowPartial: true,
      onFirstChunk: () => {
        probe = fetchSample({ ...base, bytes: PROBE_BYTES, timeoutMs: PROBE_TIMEOUT }).catch(() => null)
      },
    }).catch(() => null)
    const loaded = await probe
    signal.throwIfAborted()
    if (sample && loaded) {
      pairs.push({ mbps: (sample.bytes * 8) / sample.durationMs / 1000, loadedMs: loaded.durationMs })
    }
  }
  if (pairs.length < 2) throw new Error(t('测速失败，请确认客户端已连接待测节点后重试'))

  const downloadMbps = median(pairs.map((pair) => pair.mbps))
  const loadedSamples = pairs.map((pair) => pair.loadedMs)
  const idleMs = median(idleSamples)
  const loadedMs = median(loadedSamples)
  const loadedJitterMs = median(loadedSamples.map((value) => Math.abs(value - loadedMs)))
  const recommendation = recommendDownMbps({ downloadMbps, idleMs, loadedMs, loadedJitterMs, currentDownMbps })
  return {
    downloadMbps,
    idleMs,
    loadedMs,
    loadedJitterMs,
    recommendedMbps: recommendation.mbps,
    reason: recommendation.reason,
  }
}
