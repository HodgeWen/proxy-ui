<!-- 主题抽屉：顶部一张实时大预览（页头 + 卡片 + 底部导航坞，真实组件 + 当前预设的令牌变量），下方是纯文字预设列表。
     一次只渲染一张预览，避免 12 张缩略图糊成一墙；点选即时生效并持久化 -->
<script setup lang="ts">
import { UDrawer } from '@veltra/desktop'
import { Check } from '@veltra/icons/normal'
import { computed } from 'vue'

import ThemePreviewCard from './ThemePreviewCard.vue'
import { presetOptions, setPreset, useTheme } from '../theme'

const visible = defineModel<boolean>({ default: false })

const { presetId } = useTheme()

const groups = [
  { key: 'light', title: '浅色', items: presetOptions.filter((item) => item.series === 'light') },
  { key: 'dark', title: '深色', items: presetOptions.filter((item) => item.series === 'dark') },
]

const current = computed(() => presetOptions.find((item) => item.id === presetId.value) ?? presetOptions[0])
</script>

<template>
  <u-drawer v-model="visible" title="主题" :size="360" show-close>
    <div class="theme-drawer">
      <ThemePreviewCard :theme="current.themeObject" />

      <section v-for="group in groups" :key="group.key" class="theme-group">
        <div class="theme-group-title">{{ group.title }}</div>
        <div class="preset-list">
          <button
            v-for="item in group.items"
            :key="item.id"
            type="button"
            class="preset-row"
            :class="{ 'is-active': presetId === item.id }"
            :aria-pressed="presetId === item.id"
            @click="setPreset(item.id)"
          >
            <span class="preset-name">{{ item.label }}</span>
            <Check v-if="presetId === item.id" class="preset-check" />
          </button>
        </div>
      </section>
    </div>
  </u-drawer>
</template>

<style scoped>
.theme-drawer {
  display: grid;
  gap: 18px;
}

.theme-group {
  display: grid;
  gap: 2px;
}

.theme-group-title {
  padding: 0 8px 4px;
  font-size: var(--u-font-size-main-small);
  font-weight: 600;
  color: var(--u-text-color-second);
}

/* 纯文字列表：预览已由顶部大图承担，这里不再塞任何缩略图形 */
.preset-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  padding: 7px 10px;
  font: inherit;
  text-align: left;
  background: transparent;
  border: none;
  border-radius: var(--u-radius-default);
  cursor: pointer;
  transition: background-color var(--u-transition-fast) var(--u-transition-ease-out);
}

.preset-row:hover {
  background: var(--u-bg-color-hover);
}

.preset-row.is-active {
  background: var(--u-bg-color-option-selected);
}

.preset-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--u-font-size-main-default);
  color: var(--u-text-color-main);
}

.preset-row.is-active .preset-name {
  font-weight: 600;
  color: var(--u-color-primary-text);
}

.preset-check {
  width: 14px;
  height: 14px;
  flex-shrink: 0;
  color: var(--u-color-primary);
}
</style>
