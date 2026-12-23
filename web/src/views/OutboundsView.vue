<!-- 出站管理：direct 出站说明与添加、出站列表增删改启停（编辑弹窗拆至 OutboundEditorDialog）；改动保存即热应用内核 -->
<script setup lang="ts">
import { createOutbound, deleteOutbound, listOutbounds, setOutboundEnabled } from '../api/outbound'
import type { Outbound } from '../api/outbound'
import {
  UAction,
  UActionGroup,
  UAlert,
  UButton,
  USwitch,
  UTable,
  UTag,
  defineTableColumns,
  message,
} from '@veltra/desktop'
import { computed, onMounted, shallowRef } from 'vue'

import EmptyState from '../components/EmptyState.vue'
import ListSurface from '../components/ListSurface.vue'
import OutboundEditorDialog from '../components/OutboundEditorDialog.vue'
import { useEnabledOverride } from '../composables/useEnabledOverride'
import { confirmAction } from '../confirm-action'
import { usePageActionsTarget } from '../embedded-page'
import { t } from '../i18n'

const pageActionsTarget = usePageActionsTarget()

const outbounds = shallowRef<Outbound[]>([])
const loading = shallowRef(true)
const addingDirect = shallowRef(false)
const deletingId = shallowRef(0)
const formVisible = shallowRef(false)
const editing = shallowRef<Outbound | null>(null)

const columns = computed(() =>
  defineTableColumns([
    { key: 'name', name: t('名称'), minWidth: 140 },
    { key: 'type', name: t('类型'), width: 130, align: 'center' },
    { key: 'endpoint', name: t('服务器'), minWidth: 200 },
    { key: 'enabled', name: t('启用'), width: 80, align: 'center' },
    { key: 'actions', name: t('操作'), width: 130, align: 'center' },
  ]),
)

const hasDirect = computed(() => outbounds.value.some((o) => o.type === 'direct'))

async function refresh(): Promise<void> {
  loading.value = true
  try {
    outbounds.value = await listOutbounds()
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    loading.value = false
  }
}

function openCreate(): void {
  editing.value = null
  formVisible.value = true
}

function openEdit(row: Outbound): void {
  editing.value = row
  formVisible.value = true
}

async function addDirect(): Promise<void> {
  addingDirect.value = true
  try {
    await createOutbound({ name: 'direct', type: 'direct', config: {} })
    message.success(t('direct 出站已添加'))
    await refresh()
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    addingDirect.value = false
  }
}

const { rowEnabled, togglingId, toggle: handleToggle } = useEnabledOverride(
  outbounds,
  async (row, enabled) => {
    await setOutboundEnabled(row.id, enabled)
    outbounds.value = outbounds.value.map((o) => (o.id === row.id ? { ...o, enabled } : o))
  },
)

async function handleDelete(row: Outbound): Promise<void> {
  const ok = await confirmAction(
    t('删除出站'),
    t('确认删除出站「{name}」吗？被路由规则、策略组成员、兜底出站或 DNS 服务器 detour 引用时无法删除，会提示先改掉这些引用。', {
      name: row.name,
    }),
    true,
    t('删除'),
  )
  if (!ok) return
  deletingId.value = row.id
  try {
    await deleteOutbound(row.id)
    message.success(t('出站已删除'))
    await refresh()
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    deletingId.value = 0
  }
}

function endpointOf(row: Outbound): string {
  const cfg = (row.config ?? {}) as Record<string, unknown>
  if (row.type === 'direct') return t('内置直连出站')
  if (typeof cfg.server === 'string' && cfg.server) {
    const port = typeof cfg.server_port === 'number' ? cfg.server_port : 0
    if (!port) return cfg.server
    const host = cfg.server.includes(':') && !cfg.server.startsWith('[') ? `[${cfg.server}]` : cfg.server
    return `${host}:${port}`
  }
  return '—'
}

onMounted(refresh)
</script>

<template>
  <Teleport defer :to="pageActionsTarget">
    <!-- 列表为空时主入口由空状态 CTA 承担，保持每屏 primary ≤1 -->
    <u-button v-if="outbounds.length" type="primary" @click="openCreate">{{ t('新建自定义出站') }}</u-button>
  </Teleport>

  <!-- 缺 direct 时给出添加入口；按钮 small + plain，主操作留给「新建自定义出站」 -->
  <u-alert v-if="!hasDirect && !loading" class="direct-alert" type="info" show-icon>
    <template #title>
      <div class="direct-title">
        <span>{{ t('还没有 direct 出站') }}</span>
        <u-button size="small" type="primary" plain :loading="addingDirect" @click="addDirect">{{ t('添加 direct 出站') }}</u-button>
      </div>
    </template>
    {{ t('作为未命中规则的默认出口，建议添加并保持启用。') }}
  </u-alert>

  <ListSurface :loading="loading">
    <template #meta>
      {{ t('共 {total} 个出站 · {enabled} 个已启用', { total: outbounds.length, enabled: outbounds.filter((item) => item.enabled).length }) }}
    </template>

    <u-table :columns="columns" :data="outbounds" row-key="id" :stripe="false">
      <template #empty>
        <EmptyState
          v-if="!loading"
          :title="t('暂无出站')"
          :description="t('可先添加 direct 内置直连出站作为兜底，再按需新建自定义出站')"
          :cta-text="t('新建自定义出站')"
          @cta="openCreate"
        />
      </template>
      <template #column:type="{ rowData }">
        <u-tag :type="rowData.type === 'direct' ? 'success' : 'info'">{{ rowData.type }}</u-tag>
      </template>
      <template #column:endpoint="{ rowData }">
        {{ endpointOf(rowData as Outbound) }}
      </template>
      <template #column:enabled="{ rowData }">
        <u-switch
          size="small"
          :model-value="rowEnabled(rowData as Outbound)"
          :disabled="togglingId === rowData.id"
          @update:model-value="(v: boolean) => handleToggle(rowData as Outbound, v)"
        />
      </template>
      <template #column:actions="{ rowData }">
        <u-action-group :loading="deletingId === rowData.id">
          <!-- direct 出站不可编辑，只能删除 -->
          <u-action v-if="rowData.type !== 'direct'" @run="openEdit(rowData as Outbound)">{{ t('编辑') }}</u-action>
          <u-action type="danger" @run="handleDelete(rowData as Outbound)">{{ t('删除') }}</u-action>
        </u-action-group>
      </template>
    </u-table>
  </ListSurface>

  <OutboundEditorDialog v-model:visible="formVisible" :editing="editing" @saved="refresh" />
</template>

<style scoped>
/* 本页局部样式 */
.direct-alert {
  margin-bottom: 16px;
}

.direct-title {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 12px;
}
</style>
