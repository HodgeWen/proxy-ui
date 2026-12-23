<!-- Hysteria2 下行带宽一键测速：先固定客户端节点，点击后测浏览器当前线路并给出 Brutal 下行推荐；
     仅把推荐值写入表单 downMbps，不自动保存；关闭弹框或切换入站时由父级 v-if/:key 销毁并中止请求 -->
<script setup lang="ts">
import { UButton, UFormItem } from '@veltra/desktop'
import { onBeforeUnmount, ref, shallowRef, watch } from 'vue'

import { runSpeedTest } from '../brutal-speed'
import type { SpeedTestProgress, SpeedTestReport } from '../brutal-speed'
import { t } from '../i18n'

const downMbps = defineModel<number | undefined>('downMbps')
const props = defineProps<{
  ignoreClientBandwidth: boolean
  currentDownMbps?: number
}>()

const progress = shallowRef<SpeedTestProgress | null>(null)
const errorText = ref('')
const report = shallowRef<SpeedTestReport | null>(null)
const adopted = ref(false)
let controller: AbortController | null = null

function reset(): void {
  controller?.abort()
  controller = null
  progress.value = null
  errorText.value = ''
  report.value = null
  adopted.value = false
}

async function startTest(): Promise<void> {
  if (props.ignoreClientBandwidth || controller) return
  reset()
  const current = new AbortController()
  controller = current
  try {
    const result = await runSpeedTest({
      signal: current.signal,
      currentDownMbps: props.currentDownMbps,
      onProgress: (value) => {
        if (controller === current) progress.value = value
      },
    })
    if (controller === current) report.value = result
  } catch (error) {
    if (controller !== current) return
    errorText.value = error instanceof Error ? error.message : t('测速失败，请重试')
  } finally {
    if (controller === current) {
      controller = null
      progress.value = null
    }
  }
}

function adopt(): void {
  const result = report.value
  if (!result) return
  downMbps.value = result.recommendedMbps
  adopted.value = true
}

watch(() => props.ignoreClientBandwidth, reset)
watch(downMbps, (value) => {
  if (value !== report.value?.recommendedMbps) adopted.value = false
})
onBeforeUnmount(reset)
</script>

<template>
  <u-form-item :label="t('下行带宽测速')" span="full" class="brutal-item">
    <div class="brutal-tuner">
      <div v-if="ignoreClientBandwidth" class="brutal-notice brutal-notice--blocked">
        {{ t('请先关闭「忽略客户端带宽设置」，否则 Brutal 带宽不会生效。') }}
      </div>
      <template v-else>
        <p class="brutal-hint">
          {{ t('通过当前浏览器下载 Cloudflare 测速文件（约 19 MB），估算上面「下行带宽上限」的推荐值。测速前请先在本地代理客户端连上当前节点，并确保') }}
          <code>speed.cloudflare.com</code>
          {{ t('走该节点代理，否则测的不是此节点的速度。') }}
        </p>
        <template v-if="report">
          <div class="brutal-results">
            <div class="brutal-metric">
              <span>{{ t('实测下行') }}</span>
              <strong>{{ report.downloadMbps.toFixed(1) }} Mbps</strong>
            </div>
            <div class="brutal-metric">
              <span>{{ t('空闲延迟') }}</span>
              <strong>{{ report.idleMs.toFixed(1) }} ms</strong>
            </div>
            <div class="brutal-metric">
              <span>{{ t('负载延迟') }}</span>
              <strong>{{ report.loadedMs.toFixed(1) }} ms</strong>
            </div>
            <div class="brutal-metric brutal-metric--recommend">
              <span>{{ t('推荐下行') }}</span>
              <strong>{{ report.recommendedMbps }} Mbps</strong>
            </div>
          </div>
          <p class="brutal-reason">{{ report.reason }}</p>
          <div class="brutal-controls">
            <u-button type="primary" @click="adopt">{{ t('采用推荐值') }}</u-button>
            <u-button @click="startTest">{{ t('重新测速') }}</u-button>
            <span v-if="adopted" class="brutal-status--ok" role="status">{{ t('已填入下行带宽，保存后请刷新客户端订阅。') }}</span>
          </div>
        </template>
        <template v-else>
          <div
            v-if="progress"
            class="brutal-progress"
            role="progressbar"
            :aria-label="progress.phase"
            :aria-valuenow="progress.percent"
            aria-valuemin="0"
            aria-valuemax="100"
          >
            <div class="brutal-progress__bar" :style="{ width: `${progress.percent}%` }" />
          </div>
          <div v-if="errorText" role="alert" class="brutal-notice brutal-notice--error">{{ errorText }}</div>
          <div class="brutal-controls">
            <u-button v-if="progress" @click="reset">{{ t('取消测速') }}</u-button>
            <u-button v-else type="primary" @click="startTest">{{ errorText ? t('重试') : t('开始测速') }}</u-button>
            <span v-if="progress" role="status">{{ progress.phase }} {{ progress.percent }}%</span>
          </div>
        </template>
        <p v-if="report && !adopted" class="brutal-footnote">{{ t('点击「采用推荐值」只会填入上面的下行带宽，保存后会对该入站的所有用户生效。') }}</p>
      </template>
    </div>
  </u-form-item>
</template>

<style scoped>
.brutal-tuner {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
  width: 100%;
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
  line-height: 1.6;
}

.brutal-hint,
.brutal-footnote,
.brutal-reason {
  margin: 0;
}

.brutal-hint code {
  font-size: 0.95em;
}

.brutal-notice {
  padding: 8px 10px;
  border: 1px solid var(--u-border-color);
  border-radius: var(--u-radius-small);
  line-height: 1.6;
}

.brutal-notice--blocked {
  border-color: var(--u-color-warning);
  background: rgba(var(--u-color-warning-rgb), 0.08);
  color: var(--u-color-warning);
}

.brutal-notice--error {
  border-color: var(--u-color-danger);
  background: rgba(var(--u-color-danger-rgb), 0.08);
  color: var(--u-color-danger);
}

.brutal-controls {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.brutal-status--ok {
  color: var(--u-color-success);
}

.brutal-progress {
  height: 6px;
  overflow: hidden;
  border-radius: 999px;
  background: var(--u-bg-color-hover);
}

.brutal-progress__bar {
  height: 100%;
  border-radius: inherit;
  background: var(--u-color-primary);
  transition: width var(--u-transition-fast) var(--u-transition-ease-out);
}

.brutal-results {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(112px, 1fr));
  gap: 8px;
}

.brutal-metric {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
  padding: 8px 10px;
  border: 1px solid var(--u-border-color);
  border-radius: var(--u-radius-small);
  background: var(--u-bg-color-hover);
}

.brutal-metric strong {
  color: var(--u-text-color-main);
  font-size: var(--u-font-size-main-default);
}

.brutal-metric--recommend {
  border-color: var(--u-color-primary);
  background: rgba(var(--u-color-primary-rgb), 0.08);
}

.brutal-metric--recommend strong {
  color: var(--u-color-primary);
}

@media (max-width: 640px) {
  .brutal-item {
    flex-direction: column;
    align-items: stretch;
  }
  .brutal-item :deep(.u-form-item__label) {
    justify-content: flex-start;
  }
}
</style>
