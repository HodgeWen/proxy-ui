<!-- 主题预览：把某个预设的 --u-* 变量注入本容器，里面放真实组件（页头 / 指标卡 / 底部导航坞）。
      看到的就是「换上去之后界面长什么样」，而不是画出来的假骨架。变量取自 UITheme 本体 -->
<script setup lang="ts">
import { UButton } from '@veltra/desktop'
import type { UITheme } from '@veltra/styles/theme'
import { computed } from 'vue'

const props = defineProps<{
  theme: UITheme
}>()

/** 主题声明列表 → 内联样式对象；同名变量只覆盖本容器，不影响全局 */
const vars = computed(() => {
  const raw = props.theme.theme
  const decls = [...props.theme.themeToDeclarationList(raw), ...props.theme.navSidebarDecls(raw, 'light')]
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
    <div class="pv-page">
      <div class="pv-head">
        <div class="pv-heading">
          <span class="pv-index">01</span>
          <div class="pv-copy">
            <span class="pv-title">流量概览</span>
            <span class="pv-sub">实时速率与用户统计</span>
          </div>
        </div>
        <u-button size="small" type="primary">新建入站</u-button>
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
    </div>

    <!-- 迷你导航坞：预览的是真实表面的底色、毛玻璃边界与选中态 -->
    <div class="pv-dock">
      <span class="pv-item pv-item--active">仪表盘</span>
      <span class="pv-item">入站</span>
      <span class="pv-item">出站</span>
      <span class="pv-item">规则</span>
      <span class="pv-item">设置</span>
    </div>
  </div>
</template>

<style scoped>
.pv {
  display: flex;
  flex-direction: column;
  overflow: hidden;
  border: 1px solid var(--u-border-color);
  border-radius: var(--u-radius-default);
  background: var(--u-bg-color-bottom);
  color: var(--u-text-color-main);
}

.pv-page {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 10px;
  min-width: 0;
  padding: 12px 14px 14px;
}

.pv-head {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 8px;
}

.pv-heading {
  display: flex;
  align-items: flex-end;
  gap: 7px;
  min-width: 0;
}

.pv-index {
  padding-bottom: 1px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 8px;
  font-weight: 700;
  letter-spacing: 0.14em;
  color: var(--u-color-primary);
}

.pv-copy {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.pv-title {
  font-size: 15px;
  font-weight: 700;
  line-height: 1;
  letter-spacing: -0.03em;
  color: var(--u-text-color-title);
}

.pv-sub {
  font-size: 9px;
  line-height: 1.2;
  color: var(--u-text-color-second);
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
  font-size: 9px;
  color: var(--u-text-color-second);
}

.pv-metric {
  font-size: 13px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  color: var(--u-text-color-title);
}

.pv-dock {
  display: flex;
  align-items: center;
  align-self: center;
  gap: 2px;
  max-width: calc(100% - 20px);
  margin: 0 10px 10px;
  padding: 4px 5px;
  overflow: hidden;
  color: var(--u-nav-color);
  background-color: var(--u-nav-bg-surface);
  background-image: var(--u-nav-surface-overlay), var(--u-nav-bg-image, none);
  border: 1px solid var(--u-nav-surface-hairline);
  border-radius: 11px;
  box-shadow:
    0 12px 26px -16px rgba(var(--u-text-color-title-rgb), 0.5),
    inset 0 1px 0 rgba(255, 255, 255, 0.14);
}

.pv-item {
  padding: 3px 4px;
  border-radius: 5px;
  font-size: 8px;
  line-height: 1.4;
  white-space: nowrap;
}

.pv-item--active {
  color: var(--u-nav-active-color);
  background: var(--u-nav-active-bg);
  box-shadow: inset 0 0 0 1px rgba(var(--u-color-primary-rgb), 0.12);
  font-weight: 650;
}
</style>
