<!-- 主题气泡面板：触发按钮（导航坞里的主题按钮）就近向上弹出，13 套预设各画一张迷你界面缩略图，
     颜色取自该预设自己的令牌，点选即时热切换并持久化。面板不随点选关闭，方便连续比较；
     点外部、再点按钮或按 Esc 收起 -->
<script setup lang="ts">
import { UDropdown } from '@veltra/desktop'
import type { DropdownExposed } from '@veltra/desktop'
import { Check } from '@veltra/icons/normal'
import type { UITheme } from '@veltra/styles/theme'
import { computed, useTemplateRef } from 'vue'

import { t } from '../i18n'
import { getPresetOptions, setPreset, useTheme } from '../theme'

const dropdown = useTemplateRef<DropdownExposed>('dropdown')
const { presetId } = useTheme()

const groups = computed(() => {
  const options = getPresetOptions()
  return [
    { key: 'light', title: t('浅色'), items: options.filter((item) => item.series === 'light') },
    { key: 'dark', title: t('深色'), items: options.filter((item) => item.series === 'dark') },
  ]
})

/** 缩略图只注入自己的 --tile-* 变量：既不污染面板本身的主题，也不受当前主题影响 */
function tileVars(theme: UITheme): Record<string, string> {
  const raw = theme.theme
  return {
    '--tile-bg': raw.bg.color.bottom,
    '--tile-surface': raw.bg.color.top,
    '--tile-border': raw.border.color,
    '--tile-primary': raw.color.primary,
    '--tile-success': raw.color.success,
    '--tile-title': raw['text-color'].title,
    '--tile-second': raw['text-color'].second,
    '--tile-radius': `${raw.radius.default}px`,
    '--tile-border-width': `${raw.border.width}px`,
    '--tile-outer-radius': `${raw.radius.default > 0 ? raw.radius.default + 4 : 0}px`,
  }
}

function handleKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') dropdown.value?.close()
}
</script>

<template>
  <u-dropdown
    ref="dropdown"
    trigger="click"
    direction="top"
    alignment="center"
    width="min(440px, calc(100vw - 24px))"
    :content-style="{ borderRadius: '18px' }"
    @keydown="handleKeydown"
  >
    <template #trigger>
      <slot />
    </template>

    <template #content>
      <div class="theme-pop">
        <section v-for="group in groups" :key="group.key" class="theme-group">
          <div class="theme-group-title">{{ group.title }}</div>
          <div class="theme-grid">
            <button
              v-for="item in group.items"
              :key="item.id"
              type="button"
              class="theme-tile"
              :class="{ 'is-active': presetId === item.id }"
              :aria-pressed="presetId === item.id"
              @click="setPreset(item.id)"
            >
              <span class="theme-thumb" :style="tileVars(item.themeObject)" aria-hidden="true">
                <span class="thumb-head">
                  <span class="thumb-title" />
                  <span class="thumb-action" />
                </span>
                <span class="thumb-cards">
                  <span class="thumb-card">
                    <span class="thumb-line thumb-line--primary" />
                    <span class="thumb-line" />
                  </span>
                  <span class="thumb-card">
                    <span class="thumb-line thumb-line--success" />
                    <span class="thumb-line" />
                  </span>
                </span>
                <span class="thumb-dock">
                  <span class="thumb-pill is-active" />
                  <span class="thumb-pill" />
                  <span class="thumb-pill" />
                </span>
                <Check v-if="presetId === item.id" class="theme-check" />
              </span>
              <span class="theme-name">{{ item.label }}</span>
            </button>
          </div>
        </section>
      </div>
    </template>
  </u-dropdown>
</template>

<style scoped>
.theme-pop {
  display: grid;
  gap: 14px;
  max-height: min(70vh, 480px);
  padding: 14px;
  overflow-y: auto;
}

.theme-group {
  display: grid;
  gap: 8px;
}

.theme-group-title {
  font-size: var(--u-font-size-assist-default);
  font-weight: 600;
  letter-spacing: 0.06em;
  color: var(--u-text-color-second);
}

.theme-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px 10px;
}

.theme-tile {
  display: grid;
  gap: 6px;
  min-width: 0;
  padding: 0;
  font: inherit;
  text-align: left;
  background: transparent;
  border: none;
  cursor: pointer;
}

/* 迷你界面：页头 + 两张指标卡 + 底部导航坞，全部用该预设自己的令牌上色 */
.theme-thumb {
  position: relative;
  display: grid;
  gap: 7px;
  padding: 9px;
  background-color: var(--tile-bg);
  border: var(--tile-border-width) solid var(--tile-border);
  border-radius: var(--tile-outer-radius);
  transition:
    transform var(--u-transition-fast) var(--u-transition-ease-out),
    box-shadow var(--u-transition-fast) var(--u-transition-ease-out);
}

.theme-tile:hover .theme-thumb {
  transform: translateY(-2px);
  box-shadow: 0 10px 22px -14px rgba(var(--u-text-color-title-rgb), 0.55);
}

.theme-tile.is-active .theme-thumb {
  box-shadow:
    0 0 0 2px var(--u-bg-surface-top),
    0 0 0 4px var(--u-color-primary);
}

.theme-tile:focus-visible {
  outline: none;
}

.theme-tile:focus-visible .theme-thumb {
  outline: 2px solid var(--u-color-primary);
  outline-offset: 3px;
}

.thumb-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}

.thumb-title {
  width: 44%;
  height: 6px;
  background-color: var(--tile-title);
  border-radius: 3px;
}

.thumb-action {
  width: 24%;
  height: 11px;
  background-color: var(--tile-primary);
  border-radius: 6px;
}

.thumb-cards {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 6px;
}

.thumb-card {
  display: grid;
  gap: 4px;
  padding: 6px;
  background-color: var(--tile-surface);
  border: var(--tile-border-width) solid var(--tile-border);
  border-radius: var(--tile-radius);
}

.thumb-line {
  height: 4px;
  background-color: var(--tile-second);
  border-radius: 2px;
  opacity: 0.4;
}

.thumb-line--primary {
  width: 72%;
  background-color: var(--tile-primary);
  opacity: 1;
}

.thumb-line--success {
  width: 56%;
  background-color: var(--tile-success);
  opacity: 1;
}

.thumb-dock {
  display: flex;
  justify-content: center;
  gap: 4px;
}

.thumb-pill {
  width: 18%;
  height: 5px;
  background-color: var(--tile-second);
  border-radius: 3px;
  opacity: 0.35;
}

.thumb-pill.is-active {
  background-color: var(--tile-primary);
  opacity: 1;
}

.theme-check {
  position: absolute;
  top: -7px;
  right: -7px;
  box-sizing: border-box;
  width: 18px;
  height: 18px;
  padding: 3px;
  color: var(--u-color-on-primary);
  background-color: var(--u-color-primary);
  border-radius: 50%;
  box-shadow: 0 2px 8px rgba(var(--u-text-color-title-rgb), 0.35);
}

.theme-name {
  padding: 0 2px;
  overflow: hidden;
  font-size: var(--u-font-size-assist-default);
  line-height: 1.3;
  color: var(--u-text-color-second);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.theme-tile.is-active .theme-name {
  font-weight: 600;
  color: var(--u-color-primary-text);
}

@media (prefers-reduced-motion: reduce) {
  .theme-thumb {
    transition: none;
  }

  .theme-tile:hover .theme-thumb {
    transform: none;
  }
}
</style>
