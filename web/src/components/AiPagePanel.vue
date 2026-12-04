<!-- AI 读工具右侧面板：按工具名映射到复用的经典页面组件，交给 EmbeddedPage 统一页头与操作槽。
     面板聚焦切换或刷新按钮重建时按 toolCall.id 重新挂载页面，避免残留上一页状态。 -->
<script setup lang="ts">
import type { ChatToolCall } from '@veltra/ai'
import { computed } from 'vue'

import { aiPageTarget } from '../ai-page-map'
import EmbeddedPage from './EmbeddedPage.vue'

const props = defineProps<{
  toolCall: ChatToolCall
}>()

const target = computed(() => aiPageTarget(props.toolCall.name))
</script>

<template>
  <EmbeddedPage v-if="target" :title="target.title" :subtitle="target.subtitle">
    <component :is="target.component" :key="toolCall.id" v-bind="target.props" />
  </EmbeddedPage>
</template>
