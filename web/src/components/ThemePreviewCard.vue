<!-- 主题预览：把某个预设的 --u-* 变量注入本容器，里面放真实组件（侧栏条目 / 标签 / 按钮 / 指标卡）。
     看到的就是「换上去之后界面长什么样」，而不是画出来的假骨架。变量取自 UITheme 本体 -->
<script setup lang="ts">
import { UButton, UTag } from '@veltra/desktop'
import type { UITheme } from '@veltra/styles/theme'
import { computed } from 'vue'

import type { NavVariant } from '../theme'

const props = defineProps<{
  theme: UITheme
  /** 侧栏变体：预览里的侧栏与抽屉当前的侧栏选择一致 */
  nav: NavVariant
}>()

/** 主题声明列表 → 内联样式对象；同名变量只覆盖本容器，不影响全局 */
const vars = computed(() => {
  const raw = props.theme.theme
  const decls = [...props.theme.themeToDeclarationList(raw), ...props.theme.navSidebarDecls(raw, props.nav)]
  const style: Record<string, string> = {}
  for (const decl of decls) {
    const index = decl.indexOf(':')
    if (index < 0) continue
    style[decl.slice(0, index).trim()] = decl.slice(index + 1).trim()
  }
  return style
})
</script>

<template>
  <div class="pv" :style="vars" aria-hidden="true">
    <div class="pv-nav">
      <span class="pv-brand"></span>
      <span class="pv-item pv-item--active">仪表盘</span>
      <span class="pv-item">入站</span>
      <span class="pv-item">出站</span>
      <span class="pv-item">规则</span>
      <span class="pv-item">设置</span>
    </div>

    <div class="pv-main">
      <div class="pv-head">
        <span class="pv-title">流量概览</span>
        <u-tag size="small" status="success">运行中</u-tag>
      </div>

      <div class="pv-cards">
        <div class="pv-card">
          <span class="pv-label">上传速率</span>
          <span class="pv-metric">1.24 MB/s</span>
        </div>
        <div class="pv-card">
          <span class="pv-label">下载速率</span>
          <span class="pv-metric">8.06 MB/s</span>
        </div>
      </div>

      <div class="pv-foot">
        <span class="pv-dot"></span>
        <span class="pv-foot-text">内核运行中</span>
        <u-button size="small" type="primary">查看日志</u-button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.pv {
  display: flex;
  border: 1px solid var(--u-border-color);
  border-radius: var(--u-radius-default);
  overflow: hidden;
  background: var(--u-bg-color-bottom);
  color: var(--u-text-color-main);
}

.pv-nav {
  display: flex;
  flex-direction: column;
  gap: 2px;
  width: 96px;
  flex-shrink: 0;
  padding: 10px 7px;
  background: var(--u-nav-bg-color);
  color: var(--u-nav-color);
}

.pv-brand {
  width: 14px;
  height: 14px;
  margin: 0 0 6px 5px;
  border-radius: 4px;
  background: var(--u-color-primary);
}

.pv-item {
  padding: 3px 6px;
  border-radius: 5px;
  font-size: 11px;
  line-height: 1.6;
  white-space: nowrap;
}

.pv-item--active {
  background: var(--u-nav-active-bg);
  color: var(--u-nav-active-color);
  font-weight: 600;
}

.pv-main {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 10px;
  min-width: 0;
  padding: 12px 14px;
}

.pv-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.pv-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--u-text-color-title);
}

.pv-cards {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 8px;
}

.pv-card {
  display: grid;
  gap: 3px;
  padding: 8px 10px;
  background: var(--u-bg-color-top);
  border: 1px solid var(--u-border-color);
  border-radius: var(--u-radius-small);
}

.pv-label {
  font-size: 10px;
  color: var(--u-text-color-second);
}

.pv-metric {
  font-size: 13px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  color: var(--u-text-color-title);
}

.pv-foot {
  display: flex;
  align-items: center;
  gap: 6px;
}

.pv-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--u-color-success);
}

.pv-foot-text {
  flex: 1;
  font-size: 11px;
  color: var(--u-text-color-second);
}
</style>
