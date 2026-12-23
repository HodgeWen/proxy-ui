import { describe, expect, test } from 'bun:test'

import { setLocale } from '../src/i18n'
import { median, recommendDownMbps, runSpeedTest, SPEED_TEST_ENDPOINT } from '../src/brutal-speed'
import type { SpeedTestFetch } from '../src/brutal-speed'

// 这些单测校验中文源文案口径；显式固定语言，避免随运行环境浏览器语言漂移
setLocale('zh-CN')

const WARMUP_BYTES = 64 * 1024
const PROBE_BYTES = 2 * 1024
const ROUND_BYTES = 6 * 1024 * 1024
const RETRY_MESSAGE = '测速失败，请确认客户端已连接待测节点后重试'

function requestBytes(url: string): number {
  return Number(new URL(url).searchParams.get('bytes'))
}

function responseWithBytes(bytes: number): Response {
  return new Response(new Uint8Array(bytes))
}

function downloadResponse(): Response {
  return new Response(new ReadableStream({
    start(controller) {
      controller.enqueue(new Uint8Array(ROUND_BYTES / 2))
      controller.enqueue(new Uint8Array(ROUND_BYTES / 2))
      controller.close()
    },
  }))
}

describe('median 与 recommendDownMbps', () => {
  test('中位数忽略异常值与非法样本', () => {
    expect(median([10, 12, 11])).toBe(11)
    expect(median([10, 12, 11, 500])).toBe(11.5)
    expect(median([5, Number.NaN, 1, 3, 100])).toBe(4)
    expect(() => median([])).toThrow('没有有效样本')
  })

  test('稳定低延迟接近实测，高延迟与波动更保守', () => {
    const stable = recommendDownMbps({ downloadMbps: 100, idleMs: 20, loadedMs: 23, loadedJitterMs: 1 })
    expect(stable.mbps).toBeGreaterThanOrEqual(85)
    expect(stable.mbps).toBeLessThanOrEqual(94)
    expect(stable.reason).toContain('预留约 ' + (100 - stable.mbps) + '%')
    const congested = recommendDownMbps({ downloadMbps: 100, idleMs: 60, loadedMs: 300, loadedJitterMs: 30 })
    expect(congested.mbps).toBeLessThan(stable.mbps)
    expect(congested.mbps).toBeLessThanOrEqual(70)
    const low = recommendDownMbps({ downloadMbps: 100, idleMs: 10, loadedMs: 30 })
    const high = recommendDownMbps({ downloadMbps: 100, idleMs: 100, loadedMs: 300 })
    expect(high.mbps).toBeLessThan(low.mbps)
  })

  test('已保存的限速仅在未严重拥塞时保留现值', () => {
    const capped = recommendDownMbps({
      downloadMbps: 96,
      idleMs: 20,
      loadedMs: 23,
      loadedJitterMs: 1,
      currentDownMbps: 100,
    })
    expect(capped.mbps).toBe(100)
    expect(capped.reason).toContain('限速')
    expect(capped.reason).not.toMatch(/\d/)

    const severe = recommendDownMbps({
      downloadMbps: 85,
      idleMs: 30,
      loadedMs: 450,
      loadedJitterMs: 10,
      currentDownMbps: 100,
    })
    expect(severe.mbps).toBeLessThan(85)
    expect(severe.reason).not.toContain('限速')

    const slower = recommendDownMbps({ downloadMbps: 20, idleMs: 20, loadedMs: 23, currentDownMbps: 100 })
    expect(slower.mbps).toBeLessThan(20)
  })

  test('无效样本与过慢线路给出失败提示', () => {
    expect(() => recommendDownMbps({ downloadMbps: 0, idleMs: 20, loadedMs: 23 })).toThrow('测速结果无效')
    expect(() => recommendDownMbps({ downloadMbps: 100, idleMs: Number.NaN, loadedMs: 23 })).toThrow('测速结果无效')
    expect(() => recommendDownMbps({ downloadMbps: 0.8, idleMs: 20, loadedMs: 23 })).toThrow('1 Mbps')
    const slow = recommendDownMbps({ downloadMbps: 1.2, idleMs: 20, loadedMs: 23 })
    expect(slow.mbps).toBeLessThanOrEqual(1)
  })
})

describe('runSpeedTest', () => {
  test('延迟首包不计入负载延迟，每轮首包后探测一次，按实际字节与总时间测速', async () => {
    let clock = 0
    const calls: { url: string; init: RequestInit }[] = []
    const events: string[] = []
    let downloading = false
    let headersPending = false
    const fetchImpl: SpeedTestFetch = async (url, init) => {
      calls.push({ url, init })
      const bytes = requestBytes(url)
      if (bytes !== ROUND_BYTES) {
        if (headersPending) events.push('过早探测')
        if (downloading) events.push('负载探测')
        clock += downloading ? 65 : 8
        return responseWithBytes(bytes)
      }
      headersPending = true
      return new Response(new ReadableStream({
        async start(controller) {
          await Bun.sleep(1)
          clock += 150
          headersPending = false
          downloading = true
          events.push('首包')
          controller.enqueue(new Uint8Array(bytes / 2))
          await Bun.sleep(1)
          clock += 285
          events.push('下载完成')
          downloading = false
          controller.enqueue(new Uint8Array(bytes / 2))
          controller.close()
        },
      }))
    }
    const result = await runSpeedTest({ fetchImpl, now: () => clock })
    expect(events).toEqual(Array(3).fill(['首包', '负载探测', '下载完成']).flat())
    expect(result.idleMs).toBe(8)
    expect(result.loadedMs).toBe(65)
    expect(result.loadedJitterMs).toBe(0)
    expect(result.downloadMbps).toBeCloseTo((ROUND_BYTES * 8) / 500_000)
    expect(Number.isInteger(result.recommendedMbps)).toBe(true)
    expect(calls).toHaveLength(10)
    expect(calls.reduce((sum, call) => sum + requestBytes(call.url), 0)).toBe(
      WARMUP_BYTES + 3 * ROUND_BYTES + 6 * PROBE_BYTES,
    )
    for (const { url, init } of calls) {
      expect(url.startsWith(SPEED_TEST_ENDPOINT + '?bytes=')).toBe(true)
      expect(init).toMatchObject({ cache: 'no-store', credentials: 'omit', redirect: 'error', referrerPolicy: 'no-referrer' })
      expect(init.headers).toBeUndefined()
      expect(init.signal).toBeInstanceOf(AbortSignal)
    }
  })

  for (const failures of [1, 2, 3]) {
    test('负载探测失败 ' + failures + ' 轮时，仅有两组以上有效配对才能推荐', async () => {
      let clock = 0
      let downloads = 0
      let probes = 0
      const fetchImpl: SpeedTestFetch = async (url) => {
        const bytes = requestBytes(url)
        if (bytes === ROUND_BYTES) {
          downloads++
          return downloadResponse()
        }
        if (downloads && ++probes <= failures) throw new Error('网络错误')
        return responseWithBytes(bytes)
      }
      const task = runSpeedTest({ fetchImpl, now: () => (clock += 20) })
      if (failures === 1) expect((await task).recommendedMbps).toBeGreaterThan(0)
      else await expect(task).rejects.toThrow(RETRY_MESSAGE)
      expect(downloads).toBe(3)
      expect(probes).toBe(3)
    })
  }

  test('响应过量时立即取消读取', async () => {
    let clock = 0
    let cancelled = false
    const fetchImpl: SpeedTestFetch = async () => new Response(new ReadableStream({
      start(controller) {
        controller.enqueue(new Uint8Array(WARMUP_BYTES + 1))
      },
      cancel() {
        cancelled = true
      },
    }))
    await expect(runSpeedTest({ fetchImpl, now: () => ++clock })).rejects.toThrow(RETRY_MESSAGE)
    expect(cancelled).toBe(true)
  })

  test('拒绝错误、空响应、过短和无法在传输中探测的单块响应', async () => {
    for (const invalid of [
      () => new Response('error', { status: 502 }),
      () => new Response(null),
      () => responseWithBytes(1024),
      () => new Response(new ReadableStream({
        start(controller) {
          controller.enqueue(new Uint8Array(ROUND_BYTES))
          controller.close()
        },
      })),
    ]) {
      let clock = 0
      const fetchImpl: SpeedTestFetch = async (url) => {
        const bytes = requestBytes(url)
        return bytes === ROUND_BYTES ? invalid() : responseWithBytes(bytes)
      }
      await expect(runSpeedTest({ fetchImpl, now: () => ++clock })).rejects.toThrow(RETRY_MESSAGE)
    }
  })

  test('取消时同时中止下载和负载探测', async () => {
    const controller = new AbortController()
    let clock = 0
    let downloading = false
    let aborted = 0
    const fetchImpl: SpeedTestFetch = async (url, init) => {
      const bytes = requestBytes(url)
      if (!downloading && bytes !== ROUND_BYTES) return responseWithBytes(bytes)
      downloading = true
      return new Response(new ReadableStream({
        start(stream) {
          init.signal?.addEventListener('abort', () => {
            aborted++
            stream.error(init.signal?.reason)
          })
          if (bytes === ROUND_BYTES) stream.enqueue(new Uint8Array(1024))
          else queueMicrotask(() => controller.abort())
        },
      }))
    }
    const task = runSpeedTest({ fetchImpl, now: () => ++clock, signal: controller.signal })
    await expect(task).rejects.toMatchObject({ name: 'AbortError' })
    expect(aborted).toBe(2)
  })
})
