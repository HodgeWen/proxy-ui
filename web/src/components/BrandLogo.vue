<!-- 品牌标识：深墨圆角方块 + 极光渐变 P 形转发路径，与 web/public/favicon.svg 同一造型。
     每个实例用 useId 派生渐变 id，避免页面上多处 logo 的 defs 互相覆盖；字标走 currentColor，适配明暗主题。 -->
<script setup lang="ts">
import { useId } from 'vue'

withDefaults(
  defineProps<{
    size?: number
    wordmark?: boolean
  }>(),
  { size: 32, wordmark: true },
)

const uid = useId()
const ids = {
  bg: `brand-bg-${uid}`,
  glow: `brand-glow-${uid}`,
  mark: `brand-mark-${uid}`,
} as const
</script>

<template>
  <span
    class="brand-logo"
    role="img"
    aria-label="proxy-ui"
    :style="{ '--brand-size': `${size}px` }"
  >
    <svg
      class="brand-logo__mark"
      :width="size"
      :height="size"
      viewBox="0 0 32 32"
      aria-hidden="true"
    >
      <defs>
        <linearGradient :id="ids.bg" x1="0" y1="0" x2="1" y2="1">
          <stop stop-color="#151d30" />
          <stop offset="1" stop-color="#070a11" />
        </linearGradient>
        <radialGradient :id="ids.glow" cx=".5" cy=".42" r=".62">
          <stop stop-color="#2dd4bf" stop-opacity=".18" />
          <stop offset=".55" stop-color="#38bdf8" stop-opacity=".07" />
          <stop offset="1" stop-color="#38bdf8" stop-opacity="0" />
        </radialGradient>
        <linearGradient
          :id="ids.mark"
          x1="5"
          y1="27"
          x2="27"
          y2="5"
          gradientUnits="userSpaceOnUse"
        >
          <stop stop-color="#4ae3b5" />
          <stop offset=".52" stop-color="#38bdf8" />
          <stop offset="1" stop-color="#8b8cf8" />
        </linearGradient>
      </defs>
      <rect width="32" height="32" rx="7.3" :fill="`url(#${ids.bg})`" />
      <rect width="32" height="32" rx="7.3" :fill="`url(#${ids.glow})`" />
      <rect
        x=".5"
        y=".5"
        width="31"
        height="31"
        rx="6.8"
        fill="none"
        stroke="#fff"
        stroke-opacity=".07"
      />
      <path
        d="M10 23.7V7.55h4.55a4.75 4.75 0 0 1 0 9.5h-.7"
        fill="none"
        :stroke="`url(#${ids.mark})`"
        stroke-width="3.05"
        stroke-linecap="round"
      />
      <path
        d="M13.85 17.05h7.2"
        fill="none"
        :stroke="`url(#${ids.mark})`"
        stroke-width="3.05"
        stroke-linecap="round"
      />
      <path
        d="M18.5 13.75 22.8 17.05 18.5 20.35"
        fill="none"
        :stroke="`url(#${ids.mark})`"
        stroke-width="2.95"
        stroke-linecap="round"
        stroke-linejoin="round"
      />
      <circle cx="10" cy="23.7" r="2.3" :fill="`url(#${ids.mark})`" />
    </svg>
    <span v-if="wordmark" class="brand-logo__wordmark" aria-hidden="true">proxy-ui</span>
  </span>
</template>

<style scoped>
.brand-logo {
  display: inline-flex;
  align-items: center;
  gap: calc(var(--brand-size) * 0.34);
  color: currentColor;
  line-height: 1;
  vertical-align: middle;
}

.brand-logo__mark {
  display: block;
  flex: none;
}

.brand-logo__wordmark {
  font-family:
    -apple-system, BlinkMacSystemFont, 'SF Pro Text', 'Segoe UI', 'PingFang SC', 'Microsoft YaHei',
    sans-serif;
  font-size: calc(var(--brand-size) * 0.55);
  font-weight: 600;
  letter-spacing: -0.015em;
  line-height: 1;
  white-space: nowrap;
}
</style>
