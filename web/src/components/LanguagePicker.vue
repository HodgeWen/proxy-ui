<!-- 语言气泡面板：导航坞语言按钮就近弹出，列出四种界面语言，点选即时切换并持久化 -->
<script setup lang="ts">
import { UDropdown } from '@veltra/desktop'
import type { DropdownExposed } from '@veltra/desktop'
import { Check } from '@veltra/icons/normal'
import { useTemplateRef } from 'vue'

import { LOCALE_OPTIONS, locale, setLocale } from '../i18n'

const dropdown = useTemplateRef<DropdownExposed>('dropdown')

function choose(code: (typeof LOCALE_OPTIONS)[number]['code']): void {
  setLocale(code)
  dropdown.value?.close()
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
    width="200px"
    :content-style="{ borderRadius: '16px' }"
    @keydown="handleKeydown"
  >
    <template #trigger>
      <slot />
    </template>

    <template #content>
      <div class="language-pop">
        <button
          v-for="item in LOCALE_OPTIONS"
          :key="item.code"
          type="button"
          class="language-item"
          :class="{ 'is-active': locale === item.code }"
          :aria-pressed="locale === item.code"
          @click="choose(item.code)"
        >
          <span class="language-name">{{ item.label }}</span>
          <Check v-if="locale === item.code" class="language-check" />
        </button>
      </div>
    </template>
  </u-dropdown>
</template>

<style scoped>
.language-pop {
  display: grid;
  gap: 4px;
  padding: 8px;
}

.language-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
  padding: 9px 10px;
  font: inherit;
  color: var(--u-text-color-main);
  text-align: left;
  background: transparent;
  border: none;
  border-radius: var(--u-radius-small);
  cursor: pointer;
  transition: background-color var(--u-transition-fast) var(--u-transition-ease-out);
}

.language-item:hover {
  background-color: var(--u-bg-color-hover);
}

.language-item.is-active {
  color: var(--u-color-primary-text);
  font-weight: 600;
}

.language-check {
  width: 15px;
  height: 15px;
  color: var(--u-color-primary);
}
</style>
