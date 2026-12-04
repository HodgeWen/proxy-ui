<!-- Chart.js 画布包装：ResizeObserver 自适应、配置更新与卸载销毁，主题换色由调用方重建配置。 -->
<script setup lang="ts">
import { onBeforeUnmount, onMounted, useTemplateRef, watch } from 'vue'

import { Chart } from '../utils/chart'
import type { ChartConfiguration } from '../utils/chart'

const props = withDefaults(
  defineProps<{
    config: ChartConfiguration
    height?: number
    /** 撑满父级 flex 容器剩余高度（height 作为最小高度兜底） */
    fill?: boolean
  }>(),
  { height: 240, fill: false },
)

const canvas = useTemplateRef<HTMLCanvasElement>('canvas')
let chart: Chart | null = null
let observer: ResizeObserver | null = null

function createChart(): void {
  if (!canvas.value) return
  chart?.destroy()
  chart = new Chart(canvas.value, props.config)
}

onMounted(() => {
  createChart()
  if (!canvas.value) return
  observer = new ResizeObserver(() => chart?.resize())
  observer.observe(canvas.value.parentElement ?? canvas.value)
})

watch(
  () => props.config,
  (config) => {
    if (!chart) return
    chart.data = config.data
    chart.options = config.options ?? {}
    chart.update('none')
  },
  { deep: true },
)

onBeforeUnmount(() => {
  observer?.disconnect()
  observer = null
  chart?.destroy()
  chart = null
})
</script>

<template>
  <div
    class="chart-canvas"
    :class="{ 'is-fill': fill }"
    :style="fill ? { minHeight: `${height}px` } : { height: `${height}px` }"
  >
    <canvas ref="canvas" />
  </div>
</template>

<style scoped>
.chart-canvas {
  position: relative;
  width: 100%;
  min-width: 0;
}

.chart-canvas.is-fill {
  flex: 1;
  height: 100%;
}

.chart-canvas canvas {
  display: block;
  width: 100% !important;
  height: 100% !important;
}
</style>
