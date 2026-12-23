<!-- AI 读工具右侧面板：按工具名映射到复用的经典页面组件，交给 EmbeddedPage 统一页头与操作槽。
     延迟工具经 call_tool 调用时从参数解包真实工具名；面板聚焦切换或刷新按钮重建时按 toolCall.id 重新挂载页面，避免残留上一页状态。 -->
<script setup lang="ts">
import type { ChatToolCall } from '@veltra/ai'
import { computed } from 'vue'

import { aiPageTarget } from '../ai-page-map'
import EmbeddedPage from './EmbeddedPage.vue'

const props = defineProps<{
  toolCall: ChatToolCall
}>()

/** 取实际业务工具名：call_tool 元工具从 JSON 参数解包 name，流式未完整时暂不解析 */
function resolveToolName(call: ChatToolCall): string {
  if (call.name !== 'call_tool') return call.name
  try {
    const payload = JSON.parse(call.arguments) as { name?: unknown }
    return typeof payload.name === 'string' ? payload.name : call.name
  } catch {
    return call.name
  }
}

const target = computed(() => aiPageTarget(resolveToolName(props.toolCall)))
</script>

<template>
  <EmbeddedPage v-if="target" :title="target.title" :subtitle="target.subtitle">
    <component :is="target.component" :key="toolCall.id" v-bind="target.props" />
  </EmbeddedPage>
</template>
