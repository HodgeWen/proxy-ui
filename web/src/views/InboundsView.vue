<!-- 入站管理：协议分组新建入口（推荐组排前）与真实监听入站列表（端口/用户数/警示）；
     「证书管理」跳转独立证书页（/certs）。
     一个入站 = 一个监听端口；用户统一在「订阅用户」页管理（勾选入站即在该端口上生成独立凭据的节点），
     这里只展示各入站下的用户数。所有写操作落库后由后端直接热应用内核，因此页面没有「应用配置」入口。 -->
<script setup lang="ts">
import { deleteInbound, listInbounds, setInboundEnabled } from '../api/inbound'
import type { Inbound } from '../api/inbound'
import { listServers } from '../api/server'
import type { ServerInfo } from '../api/server'
import InboundForm from '../components/InboundForm.vue'
import {
  UAction,
  UActionGroup,
  UButton,
  UDialog,
  UPaginator,
  USelect,
  USwitch,
  UTable,
  UTag,
  defineTableColumns,
  message,
} from '@veltra/desktop'
import { computed, onMounted, shallowRef, useTemplateRef, watch } from 'vue'

import { useAppNavigate } from '../app-navigation'
import EmptyState from '../components/EmptyState.vue'
import ListSurface from '../components/ListSurface.vue'
import { useEnabledOverride } from '../composables/useEnabledOverride'
import { confirmAction } from '../confirm-action'
import { dialogStyle } from '../dialog-style'
import { usePageActionsTarget } from '../embedded-page'
import { t } from '../i18n'
import { getProtocolDefs, listenLabel, protocolDef } from '../inbound-schema'

const protocolDefs = computed(() => getProtocolDefs())
const recommended = computed(() => protocolDefs.value.filter((p) => p.recommended))
const classic = computed(() => protocolDefs.value.filter((p) => !p.recommended))

/** 嵌入 AI 右侧面板时把页级操作投进嵌入页头，经典模式仍投递 #page-actions */
const pageActionsTarget = usePageActionsTarget()
const appNavigate = useAppNavigate()

const inbounds = shallowRef<Inbound[]>([])
const servers = shallowRef<ServerInfo[]>([])
const loading = shallowRef(true)
const deletingId = shallowRef(0)
const pickerVisible = shallowRef(false)
const pageNumber = shallowRef(1)
const pageSize = shallowRef(20)
const total = shallowRef(0)
const enabledTotal = shallowRef(0)
const serverFilter = shallowRef(-1)
let reqSeq = 0

const serverFilterOptions = computed(() => [
  { label: t('全部服务器'), value: -1 },
  ...servers.value.map((server) => ({
    label: `${server.name}${server.online ? '' : t('（离线）')}`,
    value: server.id,
  })),
])

const serverById = computed(() => new Map(servers.value.map((server) => [server.id, server])))

/** 入站所属节点是否在线；本机恒在线 */
function serverOnline(serverId: number): boolean {
  return serverId === 0 || (serverById.value.get(serverId)?.online ?? false)
}

const inboundForm = useTemplateRef<InstanceType<typeof InboundForm>>('inboundForm')

const columns = computed(() =>
  defineTableColumns([
    { key: 'name', name: t('名称'), minWidth: 160 },
    { key: 'server', name: t('服务器'), width: 120 },
    { key: 'protocol', name: t('协议'), width: 150 },
    { key: 'listen', name: t('监听'), width: 170 },
    { key: 'users', name: t('用户数'), width: 90, align: 'center' },
    { key: 'warnings', name: t('警示'), width: 90, align: 'center' },
    { key: 'enabled', name: t('启用'), width: 80, align: 'center' },
    // 通用操作列固定在最右侧（两项操作单行内容约 130px + 单元格左右 padding 16px，再留少量余量）
    { key: 'actions', name: t('操作'), width: 160, align: 'center', fixed: 'right' },
  ]),
)

async function refresh(): Promise<void> {
  const seq = ++reqSeq
  loading.value = true
  try {
    const res = await listInbounds(
      { page: pageNumber.value, pageSize: pageSize.value },
      serverFilter.value >= 0 ? serverFilter.value : undefined,
    )
    if (seq !== reqSeq) return
    if (res.items.length === 0 && pageNumber.value > 1 && res.total > 0) {
      pageNumber.value = Math.max(1, Math.ceil(res.total / pageSize.value))
      return
    }
    inbounds.value = res.items
    total.value = res.total
    enabledTotal.value = res.enabledTotal ?? 0
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    if (seq === reqSeq) loading.value = false
  }
}

function startCreate(protocol: string): void {
  pickerVisible.value = false
  inboundForm.value?.openCreate(protocol)
}

const { rowEnabled, togglingId, toggle: handleToggle } = useEnabledOverride(
  inbounds,
  async (row, enabled) => {
    await setInboundEnabled(row.id, enabled)
    inbounds.value = inbounds.value.map((item) => (item.id === row.id ? { ...item, enabled } : item))
    enabledTotal.value = Math.max(0, enabledTotal.value + (enabled ? 1 : -1))
    message.success(enabled ? t('入站已启用并已生效') : t('入站已停用，其下全部用户已随之下线'))
  },
)

/** 危险操作：删除入站会连带删除其全部用户、流量记录与订阅绑定，二次确认 */
async function handleDelete(row: Inbound): Promise<void> {
  const extra = row.userCount
    ? t('，其下 {count} 个用户、累计流量记录以及这些用户在订阅里的绑定也会一起删除', {
        count: row.userCount,
      })
    : ''
  const ok = await confirmAction(
    t('删除入站'),
    t('确认删除「{name}」（{listen}）吗{extra}？删除后不可恢复。', {
      name: row.name,
      listen: listenLabel(row.listen, row.listenPort),
      extra,
    }),
    true,
    t('删除'),
  )
  if (!ok) return
  deletingId.value = row.id
  try {
    await deleteInbound(row.id)
    message.success(t('入站已删除'))
    await refresh()
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    deletingId.value = 0
  }
}

watch([pageNumber, pageSize], refresh)
watch(serverFilter, () => {
  pageNumber.value = 1
  void refresh()
})
onMounted(async () => {
  void refresh()
  try {
    servers.value = await listServers()
  } catch {
    // 静默：筛选下拉仅保留「全部服务器」
  }
})
</script>

<template>
  <Teleport defer :to="pageActionsTarget">
    <u-button @click="appNavigate('/certs')">{{ t('证书管理') }}</u-button>
    <!-- 列表为空时主入口由空状态 CTA 承担，保持每屏 primary ≤1 -->
    <u-button v-if="total > 0" type="primary" @click="pickerVisible = true">{{ t('新建入站') }}</u-button>
  </Teleport>

  <ListSurface :loading="loading">
    <template #meta>
      {{ t('共 {total} 个入站 · {enabled} 个已启用', { total, enabled: enabledTotal }) }}
    </template>
    <template #actions>
      <u-select v-model="serverFilter" :options="serverFilterOptions" />
    </template>

    <u-table :columns="columns" :data="inbounds" row-key="id" :stripe="false">
      <template #empty>
        <EmptyState
          v-if="!loading"
          :title="t('暂无入站')"
          :description="t('先创建一个入站（协议 + 监听地址/端口 + TLS 等），再到「订阅用户」页勾选它，为使用者生成节点')"
          :cta-text="t('新建入站')"
          @cta="pickerVisible = true"
        />
      </template>
      <template #column:server="{ rowData }">
        <u-tag :type="rowData.serverId ? (serverOnline(rowData.serverId) ? 'success' : 'danger') : 'info'">
          {{ rowData.serverName || t('本机') }}{{ rowData.serverId && !serverOnline(rowData.serverId) ? t(' · 离线') : '' }}
        </u-tag>
      </template>
      <template #column:protocol="{ rowData }">
        <u-tag :type="protocolDef(rowData.protocol)?.recommended ? 'success' : 'info'">
          {{ protocolDef(rowData.protocol)?.name ?? rowData.protocol }}
        </u-tag>
      </template>
      <template #column:listen="{ rowData }">
        <span class="mono">{{ listenLabel(rowData.listen, rowData.listenPort) }}</span>
      </template>
      <template #column:users="{ rowData }">
        <span :class="{ 'cell-dim': !rowData.userCount }">{{ t('{count} 个', { count: rowData.userCount }) }}</span>
      </template>
      <template #column:warnings="{ rowData }">
        <u-tag v-if="rowData.warnings?.length" type="warning" :title="rowData.warnings.join('\n')">
          ⚠ {{ rowData.warnings.length }}
        </u-tag>
        <span v-else class="cell-dim">—</span>
      </template>
      <template #column:enabled="{ rowData }">
        <u-switch
          size="small"
          :model-value="rowEnabled(rowData as Inbound)"
          :disabled="togglingId === rowData.id"
          @update:model-value="(v: boolean) => handleToggle(rowData as Inbound, v)"
        />
      </template>
      <template #column:actions="{ rowData }">
        <u-action-group :loading="deletingId === rowData.id">
          <u-action @run="inboundForm?.openEdit(rowData as Inbound)">{{ t('编辑') }}</u-action>
          <u-action type="danger" @run="handleDelete(rowData as Inbound)">{{ t('删除') }}</u-action>
        </u-action-group>
      </template>
    </u-table>

    <template v-if="total > 0" #footer>
      <u-paginator
        v-model:page-number="pageNumber"
        v-model:page-size="pageSize"
        :total="total"
        :page-size-options="[10, 20, 50, 100]"
      />
    </template>
  </ListSurface>

  <!-- 新建入口：推荐组排前分组展示 -->
  <u-dialog v-model="pickerVisible" :title="t('新建入站')" :style="dialogStyle(640)">
    <p class="picker-tip">{{ t('选择协议后填写监听地址、端口与连接层参数；端口留空会自动分配一个随机空闲端口。') }}</p>
    <div class="proto-group">
      <p class="proto-group-title">{{ t('推荐') }}</p>
      <div class="proto-grid">
        <button v-for="p in recommended" :key="p.protocol" class="proto-card" type="button" @click="startCreate(p.protocol)">
          <span class="proto-name">{{ p.name }}</span>
          <span class="proto-desc">{{ p.desc }}</span>
        </button>
      </div>
    </div>
    <div class="proto-group">
      <p class="proto-group-title">{{ t('经典') }}</p>
      <div class="proto-grid">
        <button v-for="p in classic" :key="p.protocol" class="proto-card" type="button" @click="startCreate(p.protocol)">
          <span class="proto-name">{{ p.name }}</span>
          <span class="proto-desc">{{ p.desc }}</span>
        </button>
      </div>
    </div>
  </u-dialog>

  <InboundForm ref="inboundForm" @saved="refresh" />
</template>

<style scoped>
/* cell-dim / mono 为 App.vue 全局类 */

.picker-tip {
  margin: 0 0 12px;
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
}

.proto-group {
  margin-bottom: 8px;
}

.proto-group-title {
  margin: 0 0 8px;
  font-size: var(--u-font-size-main-small);
  font-weight: 600;
  color: var(--u-text-color-second);
}

.proto-grid {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 10px;
}

.proto-card {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 4px;
  padding: 12px 14px;
  text-align: left;
  border: 1px solid var(--u-border-color);
  border-radius: var(--u-radius-default);
  background: var(--u-bg-color-top);
  cursor: pointer;
  transition: border-color var(--u-transition-fast) var(--u-transition-ease-out);
}

.proto-card:hover {
  border-color: var(--u-color-primary);
}

.proto-name {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: var(--u-font-size-main-default);
  font-weight: 600;
}

.proto-desc {
  font-size: var(--u-font-size-main-small);
  color: var(--u-text-color-second);
}
</style>
