<!-- 列表内容表面：表格自身即一层圆角玻璃表面，避免「卡片里再套表格卡片」的双层边框。
     可选工具条只在调用方提供 actions / meta 槽时出现；加载遮罩覆盖表格区域，空状态仍由各表 #empty 插槽提供。 -->
<script setup lang="ts">
import { vLoading } from '@veltra/desktop'

defineProps<{
  loading?: boolean
}>()
</script>

<template>
  <section class="list-surface">
    <div v-if="$slots.actions || $slots.meta" class="list-surface__bar">
      <div class="list-surface__meta">
        <slot name="meta" />
      </div>
      <div class="list-surface__actions">
        <slot name="actions" />
      </div>
    </div>

    <div v-loading="loading" class="list-surface__body" :class="{ 'is-loading': loading }">
      <slot />
    </div>

    <div v-if="$slots.footer" class="list-surface__footer">
      <slot name="footer" />
    </div>
  </section>
</template>

<style scoped>
/* 与仪表盘 UCard 同源的表面：玻璃底、大圆角、轻阴影，单层边界 */
.list-surface {
  border-radius: var(--u-radius-large);
  box-shadow: var(--u-shadow-sm);
  overflow: hidden;
  background-color: var(--u-bg-surface-top);
  -webkit-backdrop-filter: var(--u-bg-filter);
  backdrop-filter: var(--u-bg-filter);
}

@supports not ((backdrop-filter: blur(1px)) or (-webkit-backdrop-filter: blur(1px))) {
  .list-surface {
    background-color: var(--u-bg-color-top);
    -webkit-backdrop-filter: none;
    backdrop-filter: none;
  }
}

@media (prefers-reduced-transparency: reduce) {
  .list-surface {
    background-color: var(--u-bg-color-top);
    -webkit-backdrop-filter: none;
    backdrop-filter: none;
  }
}

/* 可选工具条：左侧说明 / 计数，右侧主操作；无槽位时表头直接贴顶 */
.list-surface__bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  min-height: 48px;
  padding: 6px 16px;
  border-bottom: 1px solid rgba(var(--u-border-color-rgb), 0.5);
}

.list-surface__meta {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  min-width: 0;
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
  line-height: 1.4;
}

.list-surface__actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

/* 给 v-loading 遮罩留出最小高度，避免首屏空数据时表面被压扁 */
.list-surface__body {
  position: relative;
  min-height: 120px;
}

.list-surface__footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  padding: 10px 16px;
  border-top: 1px solid rgba(var(--u-border-color-rgb), 0.5);
}

/* 库的 v-loading 只给了宽高没有定位偏移，默认会排在表格下方；这里拉回表面内。
   首屏无数据时库还会画默认「暂无数据」，加载期间一并藏掉，只留加载指示 */
.list-surface__body :deep(.u-loading) {
  inset: 0;
}

.list-surface__body.is-loading :deep(.u-empty) {
  visibility: hidden;
}

/* ---------- 表格即表面 ---------- */

/* 去掉 UTable 自带外框、圆角与底色；内部仅保留极淡的横向分隔 */
.list-surface__body :deep(.u-table) {
  --u-table-border-color: rgba(var(--u-border-color-rgb), 0.45);
  --u-table-stripe-bg: transparent;
  --u-table-header-bg: transparent;
  --u-table-hover-bg: rgba(var(--u-color-primary-rgb), 0.055);
  --u-table-fixed-hover-bg: color-mix(in srgb, var(--u-color-primary) 5.5%, var(--u-bg-color-top));
  border: 0;
  border-radius: 0;
  background-color: transparent;
}

/* 表头：小一号、去粗、极淡叠色，让内容行成为主角 */
.list-surface__body :deep(.u-table__head .u-table__cell) {
  padding: 10px 16px;
  background-color: rgba(var(--u-text-color-title-rgb), 0.025);
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
  font-weight: 600;
  line-height: 1.4;
  letter-spacing: 0.01em;
}

/* 行高统一到 16px 节奏；单元格透明，表面本身承担底色。
   word-break 从库默认的 break-all 改成按词优先，长串仍在必要时断行 */
.list-surface__body :deep(.u-table__body .u-table__cell) {
  padding: 12px 16px;
  background-color: transparent;
  line-height: 1.4;
  word-break: normal;
  overflow-wrap: anywhere;
}

/* UTable 默认 stripe=true：调用方漏传时也保证无斑马纹 */
.list-surface__body :deep(.u-table__row.is-stripe > .u-table__cell) {
  background-color: transparent;
}

/* 行 hover：主色低透明度，12 套明暗主题都成立 */
.list-surface__body :deep(.u-table__row:hover > .u-table__cell) {
  background-color: var(--u-table-hover-bg);
}

/* 操作 / 按钮列通常较窄：收紧左右内距并禁止按钮换行（长动作由 UActionGroup 收进「更多」） */
.list-surface__body :deep(.u-table__body .u-table__cell:has(.u-button)) {
  padding-inline: 8px;
  white-space: nowrap;
}

/* 固定列必须自带不透明表面色：否则横向滚动时下方单元格会直接透视。
   叠色一律预混进 background-color，不用 background-image 叠层——库给单元格的过渡只作用于
   background-color，走 background-image 会让固定列的高亮瞬间切换，与普通列的淡入不同步 */
.list-surface__body :deep(.u-table__cell.is-fixed-left),
.list-surface__body :deep(.u-table__cell.is-fixed-right) {
  background-color: var(--u-bg-color-top);
}

.list-surface__body :deep(.u-table__head .u-table__cell.is-fixed-left),
.list-surface__body :deep(.u-table__head .u-table__cell.is-fixed-right) {
  padding-inline: 8px;
  background-color: color-mix(in srgb, var(--u-text-color-title) 2.5%, var(--u-bg-color-top));
}

.list-surface__body :deep(.u-table__row:hover > .u-table__cell.is-fixed-left),
.list-surface__body :deep(.u-table__row:hover > .u-table__cell.is-fixed-right) {
  background-color: var(--u-table-fixed-hover-bg);
}
</style>
