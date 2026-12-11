<!-- 嵌入页面基础容器：页头标题 / 副标题 + 唯一操作槽 + 内容区。
     滚动由外层 UAiSidePanel 的 UScroll 承担，这里不引入第二层纵向滚动。 -->
<script setup lang="ts">
import { provide, useId } from 'vue'

import { EMBEDDED_PAGE_KEY } from '../embedded-page'

defineProps<{
  title: string
  subtitle: string
}>()

const actionsId = `embedded-page-actions-${useId()}`
provide(EMBEDDED_PAGE_KEY, { actionsTarget: `#${actionsId}` })
</script>

<template>
  <section class="embedded-page">
    <header class="embedded-page-head">
      <div class="embedded-page-copy">
        <h2 class="embedded-page-title">{{ title }}</h2>
        <p class="embedded-page-subtitle">{{ subtitle }}</p>
      </div>
      <div :id="actionsId" class="embedded-page-actions" />
    </header>

    <div class="embedded-page-body">
      <slot />
    </div>
  </section>
</template>

<style scoped>
.embedded-page {
  container-type: inline-size;
  display: flex;
  flex-direction: column;
  gap: 14px;
  width: 100%;
  min-width: 0;
  box-sizing: border-box;
  padding: 0 var(--u-gap-default) var(--u-gap-default);
}

.embedded-page-head {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 16px;
  min-width: 0;
}

.embedded-page-copy {
  min-width: 0;
}

.embedded-page-title {
  margin: 0;
  font-size: 20px;
  font-weight: var(--u-font-weight-title, 700);
  line-height: 1.2;
  letter-spacing: -0.02em;
  color: var(--u-text-color-title);
}

.embedded-page-subtitle {
  margin: 5px 0 0;
  font-size: var(--u-font-size-main-small);
  line-height: 1.5;
  color: var(--u-text-color-second);
}

.embedded-page-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  min-width: 0;
}

.embedded-page-body {
  min-width: 0;
}
</style>
