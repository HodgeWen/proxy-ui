<!-- 设置页「DNS」页签：基础设置 + 预设卡片 + 服务器与分流规则两张只读扫描表（弹框增改，统一保存热应用） -->
<script setup lang="ts">
import {
  UAction,
  UActionGroup,
  UAlert,
  UButton,
  UCard,
  UCardContent,
  UCardHeader,
  UIcon,
  USelect,
  USwitch,
  UTable,
  UTag,
  UTip,
  defineTableColumns,
  message,
  vLoading,
} from '@veltra/desktop'
import { copy } from '@cat-kit/core'
import { QuestionFilled } from '@veltra/icons/normal'
import { computed, onMounted, reactive, shallowRef } from 'vue'

import { getDNS, saveDNS } from '../../api/dns'
import type { DNSPreset, DNSRule, DNSServer, DNSSettings } from '../../api/dns'
import { listOutbounds } from '../../api/outbound'
import { listPolicyGroups } from '../../api/rule'
import { confirmAction } from '../../confirm-action'
import { t } from '../../i18n'
import DnsRuleDialog from './DnsRuleDialog.vue'
import DnsServerDialog from './DnsServerDialog.vue'

interface ServerRow extends DNSServer {
  index: number
}

interface RuleRow extends DNSRule {
  index: number
}

const dnsLoading = shallowRef(true)
const dnsSaving = shallowRef(false)
const dnsTypes = shallowRef<string[]>([])
const dnsStrategies = shallowRef<string[]>([])
const dnsPresets = shallowRef<DNSPreset[]>([])
/** 出站与策略组候选（供服务器弹框「经由出站」下拉使用） */
const detourTargets = shallowRef<{ kind: 'group' | 'outbound'; name: string }[]>([])
const detourOptions = computed(() => [
  { label: t('direct（显式直连）'), value: 'direct' },
  ...detourTargets.value.map((target) => ({
    label:
      target.kind === 'group'
        ? `${target.name}${t('（策略组）')}`
        : `${target.name}${t('（出站）')}`,
    value: target.name,
  })),
])
/** 已保存快照，用于感知未保存改动 */
const savedSnapshot = shallowRef('')

/** 本地编辑副本：进入页签时填充（组件保活，切走再回来不重新拉取），保存成功用后端返回回填 */
const dnsForm = reactive({
  enabled: true,
  strategy: '',
  servers: [] as DNSServer[],
  rules: [] as DNSRule[],
  final: '',
})

const tipStyle = { maxWidth: '360px', lineHeight: '1.6' }

function strategyMeta(strategy: string): { label: string; desc: string } | undefined {
  switch (strategy) {
    case '':
      return {
        label: t('不指定（内核默认）'),
        desc: t('不显式写入 strategy，由 sing-box 按系统网络偏好决定；Clash 订阅保持双栈开启。'),
      }
    case 'prefer_ipv4':
      return {
        label: t('prefer_ipv4（优先 IPv4）'),
        desc: t('sing-box 优先使用 IPv4，无 IPv4 时使用 IPv6。Mihomo 开启双栈。'),
      }
    case 'prefer_ipv6':
      return {
        label: t('prefer_ipv6（优先 IPv6）'),
        desc: t('sing-box 优先使用 IPv6，无 IPv6 时使用 IPv4。Mihomo 开启双栈。'),
      }
    case 'ipv4_only':
      return {
        label: t('ipv4_only（仅 IPv4）'),
        desc: t('只解析 IPv4 地址。若 IPv6 节点使用域名，订阅会保留 IPv6 解析，确保客户端能连接节点。'),
      }
    case 'ipv6_only':
      return {
        label: t('ipv6_only（仅 IPv6）'),
        desc: t('sing-box 只解析 IPv6 地址，无法解析仅有 IPv4 地址的域名。Mihomo 仍开启双栈。'),
      }
    default:
      return undefined
  }
}

const PROTOCOL_PORTS: Record<string, number> = { https: 443, tls: 853, h3: 443, udp: 53, tcp: 53, local: 0 }

function protocolLabel(type: string): string {
  switch (type) {
    case 'https':
      return 'DoH'
    case 'tls':
      return 'DoT'
    case 'h3':
      return 'DoH3'
    case 'udp':
      return 'UDP'
    case 'tcp':
      return 'TCP'
    case 'local':
      return t('本地')
    default:
      return type
  }
}

function protocolTagType(type: string): 'success' | 'warning' | 'info' {
  if (type === 'https' || type === 'tls' || type === 'h3') return 'success'
  if (type === 'udp' || type === 'tcp') return 'warning'
  return 'info'
}

const dnsScopeTip = computed(() =>
  t('保存后，服务端立即应用新配置。客户端需刷新订阅，使用 sing-box 的客户端请先将内核升级到 1.14 或更高版本。'),
)
const strategyTip = computed(
  () => t('解析策略决定查询域名时使用哪个版本的 IP 地址。Mihomo 只能开关 IPv6 解析，无法指定优先顺序。'),
)
const serverTip = computed(() =>
  t('加密类型（DoH / DoT / DoH3）可防止运营商劫持和 DNS 污染；留空「经由出站」时，国内知名 DoH 会自动直连，海外 DoH 在客户端自动走代理组。'),
)
const ruleTip = computed(
  () => t('sing-box 按列表顺序匹配规则。Mihomo 按域名匹配，重复的域名条件只保留第一条。'),
)

const strategyOptions = computed(() => [
  { label: strategyMeta('')!.label, value: '' },
  ...dnsStrategies.value.map((strategy) => ({
    label: strategyMeta(strategy)?.label ?? strategy,
    value: strategy,
  })),
])

const dnsTags = computed(() => dnsForm.servers.map((item) => item.tag.trim()).filter(Boolean))
const tagOptions = computed(() => dnsTags.value.map((tag) => ({ label: tag, value: tag })))
const effectiveFinal = computed(() => dnsForm.final || dnsTags.value[0] || '')

const serverRows = computed<ServerRow[]>(() =>
  dnsForm.servers.map((s, index) => ({ ...s, index })),
)
const ruleRows = computed<RuleRow[]>(() =>
  dnsForm.rules.map((r, index) => ({ ...r, index })),
)

/** 表格列定义 */
const serverColumns = computed(() =>
  defineTableColumns([
    { key: 'tag', name: t('名称'), width: 200 },
    { key: 'type', name: t('协议'), width: 92, align: 'center' },
    { key: 'endpoint', name: t('地址与端口'), minWidth: 260 },
    { key: 'detour', name: t('经由出站'), width: 150, align: 'center' },
    { key: 'actions', name: t('操作'), width: 216, align: 'center', fixed: 'right' },
  ]),
)

const ruleColumns = computed(() =>
  defineTableColumns([
    { key: 'sort', name: t('排序'), width: 120, align: 'center' },
    { key: 'match', name: t('匹配条件'), minWidth: 320 },
    { key: 'server', name: t('目标服务器'), width: 160, align: 'center' },
    { key: 'actions', name: t('操作'), width: 140, align: 'center', fixed: 'right' },
  ]),
)

/** 跨字段配置问题（有错时阻止提交并展示清晰提示） */
const dnsProblems = computed<string[]>(() => {
  if (dnsLoading.value || !dnsForm.enabled) return []
  const problems: string[] = []
  if (!dnsForm.servers.length) problems.push(t('启用 DNS 时至少需要一个 DNS 服务器。'))
  if (dnsForm.final && !dnsTags.value.includes(dnsForm.final)) {
    problems.push(t('默认服务器「{tag}」不在当前服务器列表中。', { tag: dnsForm.final }))
  }
  const invalidRuleServer = dnsForm.rules.find((r) => !r.server || !dnsTags.value.includes(r.server))
  if (invalidRuleServer) {
    problems.push(
      t('存在分流规则引用了不存在的服务器「{server}」。', {
        server: invalidRuleServer.server || t('空'),
      }),
    )
  }
  return problems
})

const isDirty = computed(() => {
  if (!savedSnapshot.value) return false
  return JSON.stringify(buildDNSPayload()) !== savedSnapshot.value
})

/** 格式化服务器端点（如 223.5.5.5:443/dns-query） */
function formatEndpoint(server: DNSServer): string {
  if (server.type === 'local') return t('系统本地解析')
  const host = server.server?.trim() || '—'
  const port = server.serverPort || PROTOCOL_PORTS[server.type]
  const isV6 = host.includes(':') && !host.startsWith('[')
  const hostPort = port ? `${isV6 ? `[${host}]` : host}:${port}` : host
  if (server.type === 'https' || server.type === 'h3') {
    return `${hostPort}${server.path?.trim() || '/dns-query'}`
  }
  return hostPort
}

/** 格式化规则匹配条件条目（供表格单元格清晰展示） */
function ruleConditionParts(rule: DNSRule): { kind: string; value: string }[] {
  const parts: { kind: string; value: string }[] = []
  if (rule.domainSuffix?.trim()) parts.push({ kind: t('后缀'), value: rule.domainSuffix.trim() })
  if (rule.domain?.trim()) parts.push({ kind: t('精确'), value: rule.domain.trim() })
  if (rule.domainKeyword?.trim()) parts.push({ kind: t('关键字'), value: rule.domainKeyword.trim() })
  return parts
}

function fillDNS(config: DNSSettings, recordSnapshot = false): void {
  const next = copy(config)
  Object.assign(dnsForm, {
    enabled: next.enabled,
    strategy: next.strategy ?? '',
    servers: next.servers ?? [],
    rules: next.rules ?? [],
    final: next.final ?? '',
  })
  if (recordSnapshot) {
    savedSnapshot.value = JSON.stringify(buildDNSPayload())
  }
}

async function loadDetourOptions(): Promise<void> {
  const targets: { kind: 'group' | 'outbound'; name: string }[] = []
  const [groupsRes, outboundsRes] = await Promise.allSettled([listPolicyGroups(), listOutbounds()])
  if (groupsRes.status === 'fulfilled') {
    for (const g of groupsRes.value) {
      if (g.enabled) targets.push({ kind: 'group', name: g.name })
    }
  }
  if (outboundsRes.status === 'fulfilled') {
    for (const ob of outboundsRes.value) {
      if (ob.enabled && ob.name !== 'direct') targets.push({ kind: 'outbound', name: ob.name })
    }
  }
  detourTargets.value = targets
}

async function loadDNS(): Promise<void> {
  dnsLoading.value = true
  try {
    const [data] = await Promise.all([getDNS(), loadDetourOptions()])
    dnsTypes.value = data.types
    dnsStrategies.value = data.strategies
    dnsPresets.value = data.presets
    fillDNS(data.config, true)
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    dnsLoading.value = false
  }
}

/** 点击预设卡片：确认后把预设填入当前编辑器（保留当前启用开关），需点「保存 DNS」才落库 */
async function handleApplyPreset(preset: DNSPreset): Promise<void> {
  const ok = await confirmAction(
    t('应用 DNS 预设'),
    t('将用「{name}」覆盖当前编辑中的策略、服务器与分流规则，未保存的改动会丢失。确认继续吗？', {
      name: preset.name,
    }),
    false,
    t('应用预设'),
  )
  if (!ok) return
  fillDNS({ ...preset.config, enabled: dnsForm.enabled })
  message.success(t('预设已填入编辑器，确认无误后点击「保存 DNS」生效'))
}

// ---------- 服务器增删改与设为默认 ----------

const serverDialogVisible = shallowRef(false)
const editingServerIndex = shallowRef(-1)
const editingServer = computed(() =>
  editingServerIndex.value >= 0 ? (dnsForm.servers[editingServerIndex.value] ?? null) : null,
)
const otherServerTags = computed(() =>
  dnsForm.servers
    .filter((_, idx) => idx !== editingServerIndex.value)
    .map((s) => s.tag.trim())
    .filter(Boolean),
)

function openServerCreate(): void {
  editingServerIndex.value = -1
  serverDialogVisible.value = true
}

function openServerEdit(index: number): void {
  editingServerIndex.value = index
  serverDialogVisible.value = true
}

function handleServerSubmit(next: DNSServer): void {
  if (editingServerIndex.value < 0) {
    dnsForm.servers.push(next)
    if (!dnsForm.final && dnsForm.servers.length === 1) {
      dnsForm.final = next.tag
    }
    return
  }
  const prevTag = dnsForm.servers[editingServerIndex.value]?.tag
  dnsForm.servers[editingServerIndex.value] = next
  // 改名时同步级联默认服务器与分流规则里的引用，避免悬空
  if (prevTag && prevTag !== next.tag) {
    if (dnsForm.final === prevTag) dnsForm.final = next.tag
    for (const rule of dnsForm.rules) {
      if (rule.server === prevTag) rule.server = next.tag
    }
  }
}

function handleSetDefaultServer(tag: string): void {
  dnsForm.final = tag
}

function handleServerDelete(index: number): void {
  const target = dnsForm.servers[index]
  if (!target) return
  const usedByRules = dnsForm.rules.filter((r) => r.server === target.tag).length
  if (usedByRules > 0) {
    message.warn(
      t('服务器「{tag}」正被 {count} 条分流规则引用，请先修改或删除对应规则', {
        tag: target.tag,
        count: usedByRules,
      }),
    )
    return
  }
  dnsForm.servers.splice(index, 1)
  if (dnsForm.final === target.tag) {
    dnsForm.final = dnsForm.servers[0]?.tag ?? ''
  }
}

// ---------- 分流规则增删改与排序 ----------

const ruleDialogVisible = shallowRef(false)
const editingRuleIndex = shallowRef(-1)
const editingRule = computed(() =>
  editingRuleIndex.value >= 0 ? (dnsForm.rules[editingRuleIndex.value] ?? null) : null,
)

function openRuleCreate(): void {
  editingRuleIndex.value = -1
  ruleDialogVisible.value = true
}

function openRuleEdit(index: number): void {
  editingRuleIndex.value = index
  ruleDialogVisible.value = true
}

function handleRuleSubmit(next: DNSRule): void {
  if (editingRuleIndex.value < 0) {
    dnsForm.rules.push(next)
  } else {
    dnsForm.rules[editingRuleIndex.value] = next
  }
}

function moveRule(index: number, delta: number): void {
  const target = index + delta
  if (index < 0 || target < 0 || target >= dnsForm.rules.length) return
  const list = [...dnsForm.rules]
  ;[list[index], list[target]] = [list[target]!, list[index]!]
  dnsForm.rules = list
}

function handleRuleDelete(index: number): void {
  dnsForm.rules.splice(index, 1)
}

// ---------- 保存提交 ----------

function buildDNSPayload(): DNSSettings {
  return {
    enabled: dnsForm.enabled,
    strategy: dnsForm.strategy || '',
    servers: dnsForm.servers.map((item) => {
      const type = item.type || dnsTypes.value[0] || 'udp'
      const server: DNSServer = { tag: item.tag.trim(), type }
      const address = item.server?.trim() ?? ''
      if (type !== 'local' && address) server.server = address
      if (type !== 'local' && item.serverPort) server.serverPort = item.serverPort
      if ((type === 'https' || type === 'h3') && item.path?.trim()) server.path = item.path.trim()
      if (item.detour?.trim()) server.detour = item.detour.trim()
      return server
    }),
    rules: dnsForm.rules.map((rule) => {
      const next: DNSRule = { server: rule.server.trim() }
      if (rule.domain?.trim()) next.domain = rule.domain.trim()
      if (rule.domainSuffix?.trim()) next.domainSuffix = rule.domainSuffix.trim()
      if (rule.domainKeyword?.trim()) next.domainKeyword = rule.domainKeyword.trim()
      return next
    }),
    final: dnsForm.final || '',
  }
}

async function handleSaveDNS(): Promise<void> {
  if (dnsProblems.value.length) {
    message.warn(dnsProblems.value[0]!)
    return
  }
  dnsSaving.value = true
  try {
    const saved = await saveDNS(buildDNSPayload())
    fillDNS(saved, true)
    message.success(t('DNS 配置已保存并已按新配置重建内核'))
  } catch {
    // 校验失败等错误已由请求封装统一提示
  } finally {
    dnsSaving.value = false
  }
}

// 首次进入页签才拉取；页签组件被 UTabs 保活，切走再回来不覆盖未保存的编辑，需要刷新请点「重新加载」
onMounted(loadDNS)
</script>

<template>
  <div v-loading="dnsLoading && !dnsTypes.length" class="dns-page">
    <!-- 卡片 1：基础开关、解析策略、默认服务器与快速预设 -->
    <u-card>
      <u-card-header>
        <div class="card-header-row">
          <span class="title-group">
            <span>{{ t('DNS 基础配置') }}</span>
            <u-tip :content="dnsScopeTip" direction="bottom" alignment="start" :style="tipStyle">
              <u-icon :size="14" class="tip-icon"><QuestionFilled /></u-icon>
            </u-tip>
            <u-tag size="small" :type="dnsForm.enabled ? 'success' : 'info'">
              {{ dnsForm.enabled ? t('已启用') : t('已关闭') }}
            </u-tag>
            <u-tag v-if="isDirty" size="small" type="warning">{{ t('未保存') }}</u-tag>
          </span>
          <div class="header-ops">
            <u-button size="small" :loading="dnsLoading" @click="loadDNS">{{ t('重新加载') }}</u-button>
            <u-button
              size="small"
              type="primary"
              :loading="dnsSaving"
              :disabled="dnsLoading || dnsProblems.length > 0"
              @click="handleSaveDNS"
            >
              {{ t('保存 DNS') }}
            </u-button>
          </div>
        </div>
      </u-card-header>
      <u-card-content>
        <div class="toggle-row">
          <div class="toggle-info">
            <div class="field-title">{{ t('启用自定义 DNS') }}</div>
            <p class="field-desc">{{ t('关闭后服务端配置与客户端订阅都不注入 DNS 段，域名解析交还内核默认行为。') }}</p>
          </div>
          <u-switch v-model="dnsForm.enabled" />
        </div>

        <u-alert
          v-if="!dnsForm.enabled"
          type="info"
          class="status-alert"
          :title="t('自定义 DNS 已关闭')"
          :description="t('保存后服务端与订阅均不再下发 DNS 配置；需要国内外分流或加密防污染时重新开启即可。')"
        />

        <template v-else>
          <div class="base-grid">
            <div class="base-item">
              <div class="field-title">
                <span>{{ t('解析策略') }}</span>
                <u-tip :content="strategyTip" direction="bottom" alignment="start" :style="tipStyle">
                  <u-icon :size="14" class="tip-icon"><QuestionFilled /></u-icon>
                </u-tip>
              </div>
              <u-select
                v-model="dnsForm.strategy"
                :options="strategyOptions"
                :clearable="false"
                class="base-select"
              />
              <p class="field-desc">
                {{
                  strategyMeta(dnsForm.strategy)?.desc ??
                  t('优先返回 IPv4 还是 IPv6；拿不准选「不指定」，由内核按系统偏好决定。')
                }}
              </p>
            </div>

            <div class="base-item">
              <div class="field-title">{{ t('默认服务器') }}</div>
              <u-select
                v-model="dnsForm.final"
                :options="tagOptions"
                :text="dnsForm.final || undefined"
                :placeholder="t('留空则使用第一台服务器')"
                clearable
                class="base-select"
              />
              <p class="field-desc">{{ t('sing-box 用它解析未命中规则的域名，留空时使用第一台服务器。预设可同时查询两台 DoH 服务器。') }}</p>
            </div>
          </div>

          <u-alert
            v-if="dnsForm.strategy === 'ipv4_only'"
            type="warning"
            class="status-alert"
            :title="t('Clash Verge Rev 2.6.0 可能覆盖「仅 IPv4」')"
            :description="t('同时启用 TUN 和 Fake-IP 时，客户端会将全局 IPv6 开关同步到 DNS，即使已关闭 DNS 覆写。刷新订阅后，请检查生效配置中的 dns.ipv6。')"
          />

          <div v-if="dnsPresets.length" class="preset-section">
            <div class="preset-head">
              <span class="field-title">{{ t('快速预设') }}</span>
              <span class="preset-hint">{{ t('点选模板填入下方编辑器，再点「保存 DNS」生效') }}</span>
            </div>
            <div class="preset-grid">
              <button
                v-for="preset in dnsPresets"
                :key="preset.id"
                type="button"
                class="preset-tile"
                @click="handleApplyPreset(preset)"
              >
                <span class="preset-name">{{ preset.name }}</span>
                <span class="preset-desc">{{ preset.description }}</span>
              </button>
            </div>
          </div>
        </template>
      </u-card-content>
    </u-card>

    <template v-if="dnsForm.enabled">
      <!-- 卡片 2：DNS 服务器列表 -->
      <u-card>
        <u-card-header>
          <div class="card-header-row">
            <span class="title-group">
              <span>{{ t('DNS 服务器') }}</span>
              <u-tip :content="serverTip" direction="bottom" alignment="start" :style="tipStyle">
                <u-icon :size="14" class="tip-icon"><QuestionFilled /></u-icon>
              </u-tip>
              <span class="count-meta">{{ t('共 {count} 台', { count: dnsForm.servers.length }) }}</span>
            </span>
            <u-button size="small" type="primary" plain @click="openServerCreate">{{ t('新增服务器') }}</u-button>
          </div>
        </u-card-header>
        <u-card-content>
          <u-table :columns="serverColumns" :data="serverRows" row-key="index" :stripe="false">
            <template #empty>
              <div class="table-empty">{{ t('还没有 DNS 服务器，点击右上角「新增服务器」或从上方快速预设一键填充。') }}</div>
            </template>
            <template #column:tag="{ rowData }">
              <div class="tag-cell">
                <span class="mono server-tag">{{ rowData.tag }}</span>
                <u-tag v-if="rowData.tag === effectiveFinal" size="small" type="primary">{{ t('默认') }}</u-tag>
              </div>
            </template>
            <template #column:type="{ rowData }">
              <u-tag size="small" :type="protocolTagType(rowData.type)">
                {{ protocolLabel(rowData.type) }}
              </u-tag>
            </template>
            <template #column:endpoint="{ rowData }">
              <span class="mono endpoint-text" :title="formatEndpoint(rowData as DNSServer)">
                {{ formatEndpoint(rowData as DNSServer) }}
              </span>
            </template>
            <template #column:detour="{ rowData }">
              <u-tag v-if="rowData.detour && rowData.detour !== 'direct'" size="small" type="primary">
                {{ rowData.detour }}
              </u-tag>
              <u-tag v-else-if="rowData.detour === 'direct'" size="small" type="success">{{ t('直连') }}</u-tag>
              <span v-else class="cell-dim">{{ t('自动') }}</span>
            </template>
            <template #column:actions="{ rowData }">
              <u-action-group :max="3">
                <u-action
                  v-if="rowData.tag !== effectiveFinal"
                  @run="handleSetDefaultServer(rowData.tag)"
                >
                  {{ t('设为默认') }}
                </u-action>
                <u-action @run="openServerEdit(rowData.index)">{{ t('编辑') }}</u-action>
                <u-action type="danger" need-confirm @run="handleServerDelete(rowData.index)">{{ t('删除') }}</u-action>
              </u-action-group>
            </template>
          </u-table>
        </u-card-content>
      </u-card>

      <!-- 卡片 3：DNS 分流规则 -->
      <u-card>
        <u-card-header>
          <div class="card-header-row">
            <span class="title-group">
              <span>{{ t('分流规则') }}</span>
              <u-tip :content="ruleTip" direction="bottom" alignment="start" :style="tipStyle">
                <u-icon :size="14" class="tip-icon"><QuestionFilled /></u-icon>
              </u-tip>
              <span class="count-meta">{{ t('共 {count} 条', { count: dnsForm.rules.length }) }}</span>
            </span>
            <u-button size="small" type="primary" plain :disabled="!dnsTags.length" @click="openRuleCreate">
              {{ t('新增规则') }}
            </u-button>
          </div>
        </u-card-header>
        <u-card-content>
          <p class="rule-lead">
            {{ t('使用国内外分流预设时，服务端和客户端会自动用国内 DNS 解析直连域名和设为直连的 geosite-cn 域名。需要单独指定 DNS 的域名可在此添加。') }}
          </p>
          <u-table :columns="ruleColumns" :data="ruleRows" row-key="index" :stripe="false">
            <template #empty>
              <div class="table-empty">{{ t('暂无自定义 DNS 分流规则，所有未命中内置分流的查询将交由默认服务器解析。') }}</div>
            </template>
            <template #column:sort="{ rowData }">
              <u-button text size="small" :disabled="rowData.index === 0" @click="moveRule(rowData.index, -1)">
                {{ t('上移') }}
              </u-button>
              <u-button
                text
                size="small"
                :disabled="rowData.index === dnsForm.rules.length - 1"
                @click="moveRule(rowData.index, 1)"
              >
                {{ t('下移') }}
              </u-button>
            </template>
            <template #column:match="{ rowData }">
              <div class="cond-list">
                <span
                  v-for="part in ruleConditionParts(rowData as DNSRule)"
                  :key="`${part.kind}-${part.value}`"
                  class="cond-chip"
                  :title="`${part.kind} · ${part.value}`"
                >
                  <span class="cond-kind">{{ part.kind }}</span>
                  <span class="mono cond-val">{{ part.value }}</span>
                </span>
                <span v-if="!ruleConditionParts(rowData as DNSRule).length" class="cell-dim">{{ t('未填写条件') }}</span>
              </div>
            </template>
            <template #column:server="{ rowData }">
              <u-tag size="small" :type="dnsTags.includes(rowData.server) ? 'success' : 'danger'">
                {{ rowData.server || t('未指定') }}
              </u-tag>
            </template>
            <template #column:actions="{ rowData }">
              <u-action-group :max="2">
                <u-action @run="openRuleEdit(rowData.index)">{{ t('编辑') }}</u-action>
                <u-action type="danger" need-confirm @run="handleRuleDelete(rowData.index)">{{ t('删除') }}</u-action>
              </u-action-group>
            </template>
          </u-table>
        </u-card-content>
      </u-card>

      <u-alert
        v-if="dnsProblems.length"
        type="warning"
        :title="t('保存前请先修复以下问题')"
        :description="dnsProblems.join(' ')"
      />
    </template>

    <!-- 底部操作栏：与设置页其它页签保持一致 -->
    <div class="dns-footer">
      <span class="dns-footer-hint">{{ t('保存后立即按新配置重建内核；起不来时自动回到上一份可用配置并提示失败原因。') }}</span>
      <u-button
        type="primary"
        :loading="dnsSaving"
        :disabled="dnsLoading || dnsProblems.length > 0"
        @click="handleSaveDNS"
      >
        {{ t('保存 DNS') }}
      </u-button>
    </div>

    <DnsServerDialog
      v-model:visible="serverDialogVisible"
      :editing="editingServer"
      :types="dnsTypes"
      :existing-tags="otherServerTags"
      :detour-options="detourOptions"
      @submit="handleServerSubmit"
    />

    <DnsRuleDialog
      v-model:visible="ruleDialogVisible"
      :editing="editingRule"
      :server-tags="dnsTags"
      @submit="handleRuleSubmit"
    />
  </div>
</template>

<style scoped>
/* card-header-row / mono / cell-dim 为 App.vue 全局类 */

.dns-page {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.title-group {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.header-ops {
  display: flex;
  align-items: center;
  gap: 8px;
}

.tip-icon {
  color: var(--u-text-color-second);
  cursor: help;
  flex-shrink: 0;
}

.count-meta {
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
  font-weight: 400;
}

/* 顶部开关行 */
.toggle-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}

.toggle-info {
  min-width: 0;
}

.field-title {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-weight: 600;
  color: var(--u-text-color-title);
}

.field-desc {
  margin: 4px 0 0;
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
  line-height: 1.6;
}

.status-alert {
  margin-top: 14px;
}

/* 解析策略与默认服务器双列布局 */
.base-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(260px, 1fr));
  gap: 16px 24px;
  margin-top: 18px;
  padding-top: 18px;
  border-top: 1px solid var(--u-border-color);
}

.base-item {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
}

.base-select {
  width: 100%;
  max-width: 420px;
}

/* 快速预设卡片网格 */
.preset-section {
  margin-top: 18px;
  padding-top: 18px;
  border-top: 1px solid var(--u-border-color);
}

.preset-head {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 10px;
}

.preset-hint {
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
}

.preset-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  gap: 10px;
}

.preset-tile {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 4px;
  padding: 10px 12px;
  border: 1px solid var(--u-border-color);
  border-radius: var(--u-radius-default);
  background: transparent;
  text-align: left;
  cursor: pointer;
  transition:
    border-color var(--u-transition-fast) var(--u-transition-ease-out),
    background-color var(--u-transition-fast) var(--u-transition-ease-out);
}

.preset-tile:hover {
  border-color: rgba(var(--u-color-primary-rgb), 0.55);
  background: rgba(var(--u-color-primary-rgb), 0.05);
}

.preset-name {
  font-weight: 600;
  font-size: var(--u-font-size-main-default);
  color: var(--u-text-color-title);
}

.preset-desc {
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
  line-height: 1.5;
}

/* 表格内部样式 */
.rule-lead {
  margin: 0 0 12px;
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
  line-height: 1.6;
}

.table-empty {
  padding: 20px 12px;
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
  text-align: center;
}

.tag-cell {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.server-tag {
  font-weight: 600;
  color: var(--u-text-color-title);
}

.endpoint-text {
  color: var(--u-text-color-main);
  word-break: break-all;
}

.cond-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.cond-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  padding: 2px 8px;
  border-radius: var(--u-radius-small);
  background: var(--u-bg-color-middle);
  font-size: var(--u-font-size-main-small);
}

.cond-kind {
  color: var(--u-text-color-second);
  flex-shrink: 0;
}

.cond-val {
  color: var(--u-text-color-main);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* 底部保存条 */
.dns-footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: 12px;
  padding: 4px 2px 8px;
}

.dns-footer-hint {
  margin-right: auto;
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
}
</style>
