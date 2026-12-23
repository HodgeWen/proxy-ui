<!-- 设置页：UTabs 容器 + 4 个平级页签组件（./settings/）。keep-alive 让各页签组件切走保活，
      保留 DNS 未保存编辑等页签内状态；页签自身的加载 / 轮询清理见各组件内生命周期钩子。
      主题配置不在此页：外观已收进底部导航坞的「主题」抽屉，全局随时可调 -->
<script setup lang="ts">
import { UTabs } from '@veltra/desktop'
import type { TabItem } from '@veltra/desktop'
import { computed, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import { t } from '../i18n'
import AccountTab from './settings/AccountTab.vue'
import AiTab from './settings/AiTab.vue'
import DnsTab from './settings/DnsTab.vue'
import PanelUpdateTab from './settings/PanelUpdateTab.vue'

const route = useRoute()
const router = useRouter()

const { embedded = false, initialTab } = defineProps<{
  /** AI 面板嵌入：不再读写路由 query，页签状态只留在组件内 */
  embedded?: boolean
  /** 嵌入时的初始页签 */
  initialTab?: string
}>()

const tabs = computed<TabItem[]>(() => [
  { key: 'account', name: t('账号') },
  { key: 'update', name: t('面板更新') },
  { key: 'ai', name: t('AI 供应商') },
  { key: 'dns', name: 'DNS' },
])
const tabKeys = new Set(['account', 'update', 'ai', 'dns'])

/** 支持从其它入口带 ?tab=update 等直达对应页签；非法值回落到账号 */
function normalizeTab(tab: unknown): string {
  return typeof tab === 'string' && tabKeys.has(tab) ? tab : 'account'
}

const active = shallowRef(embedded ? normalizeTab(initialTab) : normalizeTab(route.query.tab))

watch(
  () => route.query.tab,
  () => {
    if (!embedded) active.value = normalizeTab(route.query.tab)
  },
)

// 页签切换同步回地址栏，刷新或分享链接后仍停在当前页签
watch(active, (key) => {
  if (embedded) return
  const current = typeof route.query.tab === 'string' ? route.query.tab : 'account'
  if (current === key) return
  const query = { ...route.query }
  if (key === 'account') delete query.tab
  else query.tab = key
  void router.replace({ query })
})
</script>

<template>
  <u-tabs v-model="active" :items="tabs" keep-alive>
    <template #account>
      <AccountTab />
    </template>

    <template #update>
      <PanelUpdateTab />
    </template>

    <!-- 插槽书写顺序与页签显示顺序无关（显示顺序由 tabs 数组决定）；放在 #ai 之前是为了规避类型检查器对末尾插槽的类型推断问题 -->
    <template #dns>
      <DnsTab />
    </template>

    <template #ai>
      <AiTab />
    </template>
  </u-tabs>
</template>
