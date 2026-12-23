<!-- 服务器页：本机（id=0）固定第一行 + 远程节点模式服务器。
     本机只编辑节点直连地址与 IPv6 入口（只影响订阅）；远程节点可查看在线/版本/内核/pending/延迟、日志、接入命令、测速、更新与重置密钥。 -->
<script setup lang="ts">
import {
  UAction,
  UActionGroup,
  UButton,
  UDialog,
  UForm,
  UInput,
  UNumberInput,
  UTable,
  UTag,
  UTextarea,
  defineTableColumns,
  message,
} from '@veltra/desktop'
import type { FormExposed } from '@veltra/desktop'
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, shallowRef, useTemplateRef, watch } from 'vue'

import {
  createServer,
  deleteServer,
  fetchServerInstall,
  listServers,
  pingServer,
  resetServerKey,
  updateServer,
  updateServerNode,
} from '../api/server'
import type { ServerInfo } from '../api/server'
import DialogFooter from '../components/DialogFooter.vue'
import EmptyState from '../components/EmptyState.vue'
import KernelLogDialog from '../components/KernelLogDialog.vue'
import ListSurface from '../components/ListSurface.vue'
import { confirmAction } from '../confirm-action'
import { dialogStyle } from '../dialog-style'
import { usePageActionsTarget } from '../embedded-page'
import { t } from '../i18n'
import { copyText } from '../utils/clipboard'
import { formatUptime } from '../utils/format'

const pageActionsTarget = usePageActionsTarget()

const servers = shallowRef<ServerInfo[]>([])
const loading = shallowRef(true)
const actingId = shallowRef<number | null>(null)
const testing = shallowRef(false)
const latencies = shallowRef<Record<number, number | string>>({})
const localServer = computed(() => servers.value.find((server) => server.local) ?? null)
const masterVersion = computed(() => localServer.value?.version ?? '')

const columns = computed(() =>
  defineTableColumns([
    { key: 'name', name: t('名称'), minWidth: 140 },
    { key: 'host', name: t('地址'), minWidth: 230 },
    { key: 'status', name: t('状态'), width: 120, align: 'center' },
    { key: 'version', name: t('版本'), width: 170, align: 'center' },
    { key: 'kernel', name: t('内核'), minWidth: 150 },
    { key: 'latency', name: t('延迟'), width: 100, align: 'center' },
    { key: 'actions', name: t('操作'), width: 180, align: 'center', fixed: 'right' },
  ]),
)

let reqSeq = 0
async function refresh(): Promise<void> {
  const seq = ++reqSeq
  try {
    const list = await listServers()
    if (seq !== reqSeq) return
    servers.value = list
    latencies.value = {}
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    if (seq === reqSeq) loading.value = false
  }
}

function hostText(row: ServerInfo): string {
  if (row.local) return row.host || t('跟随请求地址')
  const host = row.host.includes(':') ? `[${row.host}]` : row.host
  return row.agentPort ? `${host}:${row.agentPort}` : host
}

function versionMismatch(row: ServerInfo): boolean {
  return !row.local && !!row.version && !!masterVersion.value && row.version !== masterVersion.value
}

// ---------- 节点测速 ----------

function latencyText(row: ServerInfo): string {
  if (row.local) return t('本机')
  const value = latencies.value[row.id]
  if (value === undefined) return '—'
  return typeof value === 'number' ? `${value} ms` : t('失败')
}

function latencyTitle(row: ServerInfo): string | undefined {
  const value = latencies.value[row.id]
  return typeof value === 'string' ? value : undefined
}

async function handleSpeedTest(): Promise<void> {
  const targets = servers.value.filter((row) => !row.local)
  if (!targets.length) {
    message.info(t('暂无远程节点可检测'))
    return
  }
  testing.value = true
  try {
    const results = await Promise.allSettled(
      targets.map(async (row) => {
        try {
          const { latencyMs } = await pingServer(row.id)
          latencies.value = { ...latencies.value, [row.id]: latencyMs }
        } catch (err) {
          latencies.value = {
            ...latencies.value,
            [row.id]: err instanceof Error ? err.message : t('检测失败'),
          }
          throw err
        }
      }),
    )
    const failed = results.filter((result) => result.status === 'rejected').length
    if (failed) {
      message.warn(
        t('{ok} 个节点响应正常，{failed} 个检测失败', {
          ok: targets.length - failed,
          failed,
        }),
      )
    } else {
      message.success(t('已完成 {count} 个节点测速', { count: targets.length }))
    }
  } finally {
    testing.value = false
  }
}

// ---------- 新建 / 编辑 / 接入命令 ----------

type DialogStep = 'form' | 'install'

const dialogVisible = shallowRef(false)
const step = shallowRef<DialogStep>('form')
const editing = shallowRef<ServerInfo | null>(null)
const saving = shallowRef(false)
const formRef = useTemplateRef<FormExposed>('formRef')
const installInfo = shallowRef<ServerInfo | null>(null)
const onlineInfo = shallowRef<ServerInfo | null>(null)
const form = reactive({
  name: '',
  host: '',
  agentPort: 2096 as number | undefined,
  ipv6: '',
})

const isLocalEdit = computed(() => editing.value?.local === true)
const detectedIPv6s = computed(() => editing.value?.detectedIpv6s ?? [])
const dialogTitle = computed(() => {
  if (step.value === 'install') return t('节点接入命令')
  if (isLocalEdit.value) return t('本机节点入口')
  return editing.value ? t('编辑服务器') : t('新建服务器')
})
const confirmText = computed(() =>
  isLocalEdit.value || editing.value ? t('保存') : t('创建并获取接入命令'),
)

function openCreate(): void {
  editing.value = null
  step.value = 'form'
  installInfo.value = null
  onlineInfo.value = null
  stopWatchingInstall()
  Object.assign(form, { name: '', host: '', agentPort: 2096, ipv6: '' })
  dialogVisible.value = true
  void nextTick(() => formRef.value?.clearValidate())
}

function openEdit(row: ServerInfo): void {
  editing.value = row
  step.value = 'form'
  installInfo.value = null
  onlineInfo.value = null
  stopWatchingInstall()
  Object.assign(form, {
    name: row.name,
    host: row.host,
    agentPort: row.agentPort || 2096,
    ipv6: row.ipv6,
  })
  dialogVisible.value = true
  void nextTick(() => formRef.value?.clearValidate())
}

async function handleSave(): Promise<void> {
  if (!(await formRef.value?.validate())) return
  saving.value = true
  try {
    if (isLocalEdit.value) {
      await updateServer(0, { host: form.host.trim(), ipv6: form.ipv6.trim() })
      message.success(t('本机节点入口已保存，订阅将使用新地址'))
      dialogVisible.value = false
    } else if (editing.value) {
      await updateServer(editing.value.id, {
        name: form.name.trim(),
        host: form.host.trim(),
        agentPort: form.agentPort,
        ipv6: form.ipv6.trim(),
      })
      message.success(t('服务器已保存，主控正在向节点推送配置'))
      dialogVisible.value = false
    } else {
      const created = await createServer({
        name: form.name.trim(),
        host: form.host.trim(),
        agentPort: form.agentPort,
        ipv6: form.ipv6.trim(),
      })
      message.success(t('服务器已创建，复制接入命令到节点执行'))
      showInstall(created)
    }
    await refresh()
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    saving.value = false
  }
}

function showInstall(info: ServerInfo): void {
  installInfo.value = info
  onlineInfo.value = null
  step.value = 'install'
  dialogVisible.value = true
  startWatchingInstall(info.id)
}

// 接入命令打开期间轮询该节点，上线后展示版本/内核信息，避免用户反复退出重进页面
let watchTimer: ReturnType<typeof setInterval> | undefined

function stopWatchingInstall(): void {
  if (!watchTimer) return
  clearInterval(watchTimer)
  watchTimer = undefined
}

function startWatchingInstall(id: number): void {
  stopWatchingInstall()
  onlineInfo.value = servers.value.find((server) => server.id === id && server.online) ?? null
  const tick = async () => {
    try {
      const list = await listServers()
      servers.value = list
      const found = list.find((server) => server.id === id)
      if (found?.online) {
        onlineInfo.value = found
        stopWatchingInstall()
      }
    } catch {
      // 静默：下轮重试
    }
  }
  void tick()
  watchTimer = setInterval(tick, 3000)
}

watch(dialogVisible, (visible) => {
  if (visible) return
  stopWatchingInstall()
  onlineInfo.value = null
  void refresh()
})

onBeforeUnmount(stopWatchingInstall)

async function openInstall(row: ServerInfo): Promise<void> {
  actingId.value = row.id
  try {
    showInstall(await fetchServerInstall(row.id))
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    actingId.value = null
  }
}

async function handleCopyInstall(): Promise<void> {
  if (!installInfo.value?.installCommand) return
  await copyText(installInfo.value.installCommand)
}

async function handleResetKey(row: ServerInfo): Promise<void> {
  const ok = await confirmAction(
    t('重置接入密钥'),
    t('重置后旧节点会立即失联，需要在节点服务器上重新执行新的接入命令。确认继续？'),
    true,
    t('重置'),
  )
  if (!ok) return
  actingId.value = row.id
  try {
    showInstall(await resetServerKey(row.id))
    message.success(t('密钥已重置，请重新安装节点'))
    await refresh()
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    actingId.value = null
  }
}

async function handleUpdateNode(row: ServerInfo): Promise<void> {
  const ok = await confirmAction(
    t('更新节点'),
    t('将把节点更新到主控版本 {version} 并重启 agent，期间节点会短暂离线。确认继续？', {
      version: masterVersion.value || t('（当前版本）'),
    }),
    false,
    t('更新'),
  )
  if (!ok) return
  actingId.value = row.id
  try {
    await updateServerNode(row.id)
    message.success(t('更新已开始，节点将下载并重启；完成后重新进入本页即可查看状态'))
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    actingId.value = null
  }
}

async function handleDelete(row: ServerInfo): Promise<void> {
  const ok = await confirmAction(
    t('删除服务器'),
    t('确认删除「{name}」吗？该服务器下仍有入站时会被拒绝；删除后节点需要重新接入才能恢复。', {
      name: row.name,
    }),
    true,
    t('删除'),
  )
  if (!ok) return
  actingId.value = row.id
  try {
    await deleteServer(row.id)
    message.success(t('服务器已删除'))
    await refresh()
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    actingId.value = null
  }
}

// ---------- 日志 ----------

const logVisible = shallowRef(false)
const logServer = shallowRef<ServerInfo | null>(null)

function openLogs(row: ServerInfo): void {
  logServer.value = row
  logVisible.value = true
}

// ---------- 生命周期 ----------

onMounted(() => {
  void refresh()
})
</script>

<template>
  <Teleport defer :to="pageActionsTarget">
    <u-button :loading="testing" @click="handleSpeedTest">{{ t('检测速度') }}</u-button>
    <u-button type="primary" @click="openCreate">{{ t('新建服务器') }}</u-button>
  </Teleport>

  <ListSurface :loading="loading">
    <template #meta>
      {{ t('共 {total} 台服务器 · {online} 在线', { total: servers.length, online: servers.filter((s) => s.online).length }) }}
    </template>

    <u-table :columns="columns" :data="servers" row-key="id" :stripe="false">
      <template #empty>
        <EmptyState
          v-if="!loading"
          :title="t('暂无服务器')"
          :description="t('新建远程服务器并复制接入命令，在节点机器上执行后即可统一管理其入站与流量')"
          :cta-text="t('新建服务器')"
          @cta="openCreate"
        />
      </template>

      <template #column:name="{ rowData }">
        <div class="name-cell">
          <strong>{{ rowData.name }}</strong>
          <u-tag v-if="rowData.local" type="info">{{ t('本机') }}</u-tag>
        </div>
      </template>

      <template #column:host="{ rowData }">
        <span class="mono cell-line" :title="hostText(rowData as ServerInfo)">{{ hostText(rowData as ServerInfo) }}</span>
        <div v-if="rowData.ipv6" class="cell-sub mono cell-line" :title="rowData.ipv6">IPv6 · {{ rowData.ipv6 }}</div>
      </template>

      <template #column:status="{ rowData }">
        <div class="tag-stack">
          <u-tag :type="rowData.local || rowData.online ? 'success' : 'danger'">
            {{ rowData.local ? t('本机') : rowData.online ? t('在线') : t('离线') }}
          </u-tag>
          <u-tag v-if="rowData.pending" type="warning">{{ t('待应用') }}</u-tag>
          <u-tag v-if="versionMismatch(rowData as ServerInfo)" type="warning">{{ t('版本不一致') }}</u-tag>
        </div>
        <div v-if="rowData.lastError" class="cell-sub is-warn cell-line" :title="rowData.lastError">
          {{ rowData.lastError }}
        </div>
      </template>

      <template #column:version="{ rowData }">
        <span class="cell-line" :class="{ 'is-warn': versionMismatch(rowData as ServerInfo) }" :title="rowData.version || undefined">
          {{ rowData.version || '—' }}
        </span>
      </template>

      <template #column:kernel="{ rowData }">
        <u-tag :type="rowData.kernelStatus.running ? 'success' : 'info'">
          {{ rowData.kernelStatus.running ? t('运行中') : t('已停止') }}
        </u-tag>
        <div
          v-if="rowData.kernelStatus.running"
          class="cell-sub cell-line"
          :title="rowData.kernelStatus.uptimeSeconds ? formatUptime(rowData.kernelStatus.uptimeSeconds) : undefined"
        >
          {{ rowData.kernelStatus.uptimeSeconds ? formatUptime(rowData.kernelStatus.uptimeSeconds) : '—' }}
        </div>
        <div v-else-if="rowData.kernelStatus.error" class="cell-sub is-warn cell-line" :title="rowData.kernelStatus.error">
          {{ rowData.kernelStatus.error }}
        </div>
      </template>

      <template #column:latency="{ rowData }">
        <span class="mono" :title="latencyTitle(rowData as ServerInfo)">{{ latencyText(rowData as ServerInfo) }}</span>
      </template>

      <template #column:actions="{ rowData }">
        <u-action-group :loading="actingId === rowData.id">
          <u-action @run="openEdit(rowData as ServerInfo)">{{ t('编辑') }}</u-action>
          <u-action @run="openLogs(rowData as ServerInfo)">{{ t('日志') }}</u-action>
          <template v-if="!rowData.local">
            <u-action @run="openInstall(rowData as ServerInfo)">{{ t('接入命令') }}</u-action>
            <u-action @run="handleUpdateNode(rowData as ServerInfo)">{{ t('更新') }}</u-action>
            <u-action @run="handleResetKey(rowData as ServerInfo)">{{ t('重置密钥') }}</u-action>
            <u-action type="danger" @run="handleDelete(rowData as ServerInfo)">{{ t('删除') }}</u-action>
          </template>
        </u-action-group>
      </template>
    </u-table>
  </ListSurface>

  <!-- 新建 / 编辑 / 接入命令：创建后在同一弹框切到接入命令，避免保存后再弹一个框 -->
  <u-dialog v-model="dialogVisible" :title="dialogTitle" :style="dialogStyle(step === 'install' ? 760 : 620)">
    <template v-if="step === 'form'">
      <u-form ref="formRef" :model="form" :cols="1" label-width="96px">
        <template v-if="!isLocalEdit">
          <u-input
            :label="t('名称')"
            field="name"
            :placeholder="t('如：香港-1')"
            :rules="{ required: t('请输入名称') }"
            :tips="t('仅用于面板展示，改名不会影响已有入站与订阅')"
          />
          <u-input
            :label="t('节点地址')"
            field="host"
            :placeholder="t('节点域名或公网 IP')"
            :rules="{ required: t('请输入节点地址') }"
            :tips="t('客户端连接与主控连接 agent 共用。填域名或 IP，不要带协议头、路径或端口；经 CDN 访问面板时请填节点直连地址')"
          />
          <u-number-input
            label="Agent"
            field="agentPort"
            :min="1"
            :max="65535"
            :tips="t('节点 agent 的 HTTPS 端口，默认 2096；请只在防火墙中对该端口放行主控 IP')"
          />
        </template>
        <u-input
          v-if="isLocalEdit"
          :label="t('节点直连地址')"
          field="host"
          :placeholder="t('留空则跟随订阅请求 Host')"
          :tips="t('本机入站订阅里使用的地址。面板套 CDN 时填未开橙云的直连域名或源站 IP；留空沿用请求 Host')"
        />
        <u-input
          :label="t('IPv6 入口')"
          field="ipv6"
          :placeholder="t('留空关闭')"
          :tips="t('可选的纯 IPv6 地址或纯 AAAA 域名；只为监听 :: 的双栈入站生成 -ipv6 节点')"
        />
        <p v-if="isLocalEdit && detectedIPv6s.length" class="ipv6-hint">
          {{ t('本机公网 IPv6：') }}
          <u-button
            v-for="addr in detectedIPv6s"
            :key="addr"
            text
            type="primary"
            size="small"
            @click="form.ipv6 = addr"
          >
            {{ addr }}
          </u-button>
        </p>
        <p class="form-hint">
          {{
            isLocalEdit
              ? t('只影响订阅导出的节点地址，不重建内核。')
              : t('保存后主控会立即向该节点推送完整配置；节点离线时配置会记为待应用，恢复连接后自动补推。')
          }}
        </p>
      </u-form>
    </template>

    <template v-else>
      <div class="install-status">
        <template v-if="onlineInfo">
          <u-tag type="success">{{ t('节点已接入') }}</u-tag>
          <span>
            {{ onlineInfo.host }}:{{ onlineInfo.agentPort }} · {{ t('版本') }} {{ onlineInfo.version || '—' }} ·
            {{ onlineInfo.kernelStatus.running ? t('内核运行中') : t('内核已停止') }}
          </span>
        </template>
        <template v-else>
          <u-tag type="info">{{ t('等待节点接入…') }}</u-tag>
          <span>{{ t('节点执行命令后，这里会自动显示版本与内核状态，无需退出页面') }}</span>
        </template>
      </div>
      <p class="install-note">
        {{ t('在节点服务器上以 root 执行以下命令。agent 只监听 HTTPS，请务必在防火墙 / 云安全组中只对主控服务器 IP 放行 {port} 端口。', { port: installInfo?.agentPort || 2096 }) }}
      </p>
      <u-textarea :model-value="installInfo?.installCommand ?? ''" readonly :rows="4" />
      <p class="install-warn">
        {{ t('接入命令包含密钥，请勿公开分享；重置密钥后旧节点会立即失联，需要重新执行新命令。') }}
      </p>
    </template>

    <template #footer="{ close }">
      <template v-if="step === 'form'">
        <DialogFooter :loading="saving" :confirm-text="confirmText" @cancel="close" @confirm="handleSave" />
      </template>
      <template v-else>
        <u-button @click="close">{{ t('关闭') }}</u-button>
        <u-button type="primary" @click="handleCopyInstall">{{ t('复制命令') }}</u-button>
      </template>
    </template>
  </u-dialog>

  <KernelLogDialog
    v-model:visible="logVisible"
    :server-id="logServer?.id ?? 0"
    :server-name="logServer?.name"
  />
</template>

<style scoped>
.name-cell {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.name-cell strong {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.name-cell .u-tag {
  flex: none;
}

.cell-line {
  display: block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tag-stack {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 4px;
}

.cell-sub {
  margin-top: 2px;
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
}

.cell-sub.is-warn,
.is-warn {
  color: var(--u-color-warning);
}

.ipv6-hint {
  margin: 0 0 8px;
  font-size: var(--u-font-size-main-small);
  color: var(--u-text-color-second);
}

.install-status {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-bottom: 12px;
  padding: 10px 12px;
  border-radius: var(--u-radius-small);
  background: var(--u-bg-color-middle);
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
}

.form-hint,
.install-note,
.install-warn {
  margin: 0 0 8px;
  font-size: var(--u-font-size-main-small);
  line-height: 1.7;
  color: var(--u-text-color-second);
}

.install-warn {
  color: var(--u-color-warning);
}
</style>
