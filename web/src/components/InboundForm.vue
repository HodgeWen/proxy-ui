<!-- 入站声明式表单引擎：按协议 schema 渲染分组卡片（基础 / TLS 证书 / 高级），
     UFormItem tips 直出 schema description，弱配置警示内联展示并支持一键跳转 TLS 区块。
     入站是真实监听：协议 + 监听地址/端口 + 连接层参数；用户凭据由后端为入站内每个用户生成 -->
<script setup lang="ts">
import type { Certificate } from '../api/cert'
import { listAllCerts } from '../api/cert'
import { checkInboundPort, createInbound, fetchInboundTemplate, updateInbound } from '../api/inbound'
import type { Inbound, InboundPayload, ListenAddress } from '../api/inbound'
import { listServers } from '../api/server'
import type { ServerInfo } from '../api/server'
import {
  UButton,
  UDialog,
  UForm,
  UFormItem,
  UInput,
  UMultiSelect,
  UNumberInput,
  UPasswordInput,
  USelect,
  USwitch,
  UTextarea,
  message,
  vLoading,
} from '@veltra/desktop'
import type { FormExposed } from '@veltra/desktop'
import type { Component, PropType } from 'vue'
import { copy, o } from '@cat-kit/core'
import { computed, defineComponent, h, nextTick, onBeforeUnmount, reactive, ref, shallowRef, useTemplateRef } from 'vue'

import BrutalTuner from './BrutalTuner.vue'
import DialogFooter from './DialogFooter.vue'
import FormGroupCard from './FormGroupCard.vue'
import { useAppNavigate } from '../app-navigation'
import { dialogStyle } from '../dialog-style'
import { t } from '../i18n'
import {
  getListenOptions,
  getProtocolDefs,
  getTlsAdvancedFields,
  getTlsFields,
  certOptions,
  getCdnFields,
  computeInboundWarnings,
  normalizeTransportConfig,
  protocolDef,
  protocolNotes,
  transportSupported,
} from '../inbound-schema'
import type { FieldDef, FieldType } from '../inbound-schema'

const emit = defineEmits<{ saved: [inbound: Inbound] }>()
const appNavigate = useAppNavigate()

/** 控件类型映射 */
const CONTROLS: Record<FieldType, Component> = {
  input: UInput,
  password: UPasswordInput,
  number: UNumberInput,
  select: USelect,
  multiselect: UMultiSelect,
  switch: USwitch,
  textarea: UTextarea,
}

/** 声明式字段渲染：UFormItem 包裹控件（description → tips、span → 栅格占位），经 o() 按点号路径读写表单模型 */
const SchemaField = defineComponent({
  name: 'SchemaField',
  props: {
    def: { type: Object as PropType<FieldDef>, required: true },
    model: { type: Object as PropType<Record<string, unknown>>, required: true },
    certs: { type: Array as PropType<Certificate[]>, default: () => [] },
  },
  setup(props) {
    return () => {
      const d = props.def
      if (d.when && !d.when(props.model)) return null
      const current = o(props.model).get(d.field)
      const controlProps: Record<string, unknown> = {
        modelValue: d.type === 'multiselect' ? current ?? [] : current,
        'onUpdate:modelValue': (value: unknown) => {
          o(props.model).set(d.field, value)
          // 选定面板证书后自动带出服务器名称：SNI 需与具体域名匹配，通配符证书跳过（避免下发 *.domain 非法 SNI）
          if (d.field === 'tls.certId' && value) {
            const cert = props.certs.find((c) => c.id === value)
            const domain = cert?.commonName || cert?.domains?.[0]
            if (domain && !domain.includes('*')) o(props.model).set('tls.serverName', domain)
          }
        },
      }
      if (d.placeholder) controlProps.placeholder = d.placeholder
      if (d.type === 'select' || d.type === 'multiselect') {
        // tls.certId 的选项按面板证书列表动态生成
        controlProps.options = d.field === 'tls.certId' ? certOptions(props.certs) : d.options
        if (d.field === 'tls.certId') controlProps.clearable = true
      }
      if (d.type === 'number') {
        if (d.min !== undefined) controlProps.min = d.min
        if (d.max !== undefined) controlProps.max = d.max
      }
      if (d.type === 'textarea') controlProps.rows = 3
      return h(
        UFormItem,
        { label: d.label, tips: d.description, span: d.span },
        { default: () => [h(CONTROLS[d.type], controlProps)] },
      )
    }
  },
})

const visible = shallowRef(false)
const protocol = shallowRef('vless')
const def = computed(() => protocolDef(protocol.value) ?? getProtocolDefs()[0])
const listenOptions = computed(() => getListenOptions())
const cdnFields = computed(() => getCdnFields())
const tlsFields = computed(() => {
  const fields = getTlsFields()
  return def.value.tlsRequired ? fields.filter((f) => f.field !== 'tls.enabled') : fields
})
const editing = shallowRef<Inbound | null>(null)
const form = reactive<
  Record<string, unknown> & { name?: string; listenPort?: number; serverId?: number; downMbps?: number }
>({})
const formRef = useTemplateRef<FormExposed>('formRef')
const certs = shallowRef<Certificate[]>([])
const servers = shallowRef<ServerInfo[]>([])
const certsLoading = shallowRef(false)
const templateLoading = shallowRef(false)
const saving = shallowRef(false)
let loadSeq = 0
/** TLS 分组默认展开（证书选择是关键配置），高级与 CDN 分组默认折叠 */
const tlsCollapsed = ref(false)
const advancedCollapsed = ref(true)
const cdnCollapsed = ref(true)
/** TLS 卡高亮脉冲：跳转后无条件可见的反馈（视口无滚动余量时滚动/展开均为 no-op） */
const tlsHighlighted = ref(false)
let tlsHighlightTimer: ReturnType<typeof setTimeout> | undefined
const tlsCard = useTemplateRef<InstanceType<typeof FormGroupCard>>('tlsCard')

const dialogTitle = computed(() =>
  editing.value
    ? t('编辑入站 · {name}', { name: editing.value.name })
    : t('新建{protocol} 入站', { protocol: def.value.name }),
)
/** 保存前实时计算的弱配置警示 */
const warnings = computed(() => computeInboundWarnings(def.value.protocol, form))
const notes = computed(() => protocolNotes(def.value.protocol))
const serverOptions = computed(() => {
  if (!servers.value.length) return [{ label: t('本机'), value: 0 }]
  return servers.value.map((server) => ({
    label: server.local ? t('本机') : `${server.name}${server.online ? '' : t('（离线）')}`,
    value: server.id,
  }))
})
const isRemote = computed(() => (form.serverId ?? 0) !== 0)
/** 远程服务器入站不能引用主控本机路径证书：证书下拉过滤掉 path 模式 */
const availableCerts = computed(() =>
  isRemote.value ? certs.value.filter((cert) => cert.mode !== 'path') : certs.value,
)
const advancedFields = computed(() => [
  ...def.value.advanced,
  ...(def.value.tls ? getTlsAdvancedFields() : []),
])
/** 测速触顶判断用已保存的下行上限，不受表单未保存修改影响 */
const savedDownMbps = computed(() => {
  const cfg = editing.value?.config
  return !cfg?.ignoreClientBandwidth && typeof cfg?.downMbps === 'number' ? cfg.downMbps : undefined
})


function resetForm(): void {
  Object.keys(form).forEach((key) => delete form[key])
  tlsCollapsed.value = false
  advancedCollapsed.value = true
  cdnCollapsed.value = true
  formRef.value?.clearValidate()
}

/** 后端模板经 omitempty 省略零值字段：补回零值外壳，select/switch 控件才能落在默认档
    （如 TUIC 心跳的「内核默认」、Shadowsocks 网络的「TCP + UDP」）；默认值本身仍来自后端模板 */
function templateShells(tpl: Record<string, unknown>): Record<string, unknown> {
  const shells: Record<string, unknown> = {
    tcpFastOpen: false,
    multiplex: { enabled: false, padding: false },
    heartbeat: '',
    network: '',
    ...tpl,
  }
  if ('masquerade' in tpl) {
    const rawMasq = tpl.masquerade && typeof tpl.masquerade === 'object' ? (tpl.masquerade as Record<string, unknown>) : {}
    shells.masquerade = { type: '', ...rawMasq }
  }
  return shells
}

/** 新建：立即打开弹框并给基础默认壳，后端协议模板（含预生成 Reality 密钥）与证书列表并发异步回填。 */
function openCreate(selectedProtocol: string): void {
  const target = protocolDef(selectedProtocol)
  if (!target) return
  const seq = ++loadSeq
  protocol.value = target.protocol
  editing.value = null
  resetForm()
  Object.assign(form, { name: '', listen: '::', listenPort: undefined, serverId: 0 }, templateShells({}))
  normalizeTransportConfig(selectedProtocol, form)
  templateLoading.value = true
  visible.value = true
  const certTask = target.tls ? reloadCerts(seq) : Promise.resolve()
  const serverTask = reloadServers(seq)
  const tplTask = fetchInboundTemplate(selectedProtocol)
    .then((tpl) => {
      if (seq !== loadSeq || !visible.value) return
      Object.assign(form, templateShells(tpl))
      normalizeTransportConfig(selectedProtocol, form)
    })
    .catch(() => {
      // 兜底：模板拉不到也可用空壳填写，缺省字段由后端保存时补齐
      if (seq === loadSeq && visible.value) normalizeTransportConfig(selectedProtocol, form)
    })
    .finally(() => {
      if (seq === loadSeq) templateLoading.value = false
    })
  void Promise.all([tplTask, certTask, serverTask])
}

/** 编辑：立即打开并回填现有监听与配置，证书列表并发异步刷新 */
function openEdit(row: Inbound): void {
  const target = protocolDef(row.protocol)
  if (!target) return
  const seq = ++loadSeq
  templateLoading.value = false
  protocol.value = target.protocol
  editing.value = row
  resetForm()
  // row.config 是表格行里的响应式 Proxy，structuredClone 会抛 DataCloneError，用 copy 深拷贝
  const cfg = copy(row.config ?? {})
  const rawTls = cfg.tls && typeof cfg.tls === 'object' ? (cfg.tls as Record<string, unknown>) : null
  if (target.tls && !rawTls) cfg.tls = { enabled: false }
  // 协议要求必须 TLS 的旧记录（历史数据可能关着）：编辑时直接修正为开启
  if (target.tlsRequired) {
    cfg.tls = { ...(rawTls ?? {}), enabled: true }
  }
  // 旧记录缺少新字段的嵌套结构：只补「功能关闭」的空壳，不套用新建默认值
  // （Hysteria2 混淆默认开只作用于新建，编辑已有入站必须保持原值）
  if (!cfg.multiplex) cfg.multiplex = { enabled: false, padding: false }
  const currentTls = cfg.tls && typeof cfg.tls === 'object' ? (cfg.tls as Record<string, unknown>) : null
  if (currentTls && !currentTls.ech) currentTls.ech = { enabled: false }
  if (row.protocol === 'hysteria2' && !cfg.masquerade) cfg.masquerade = { type: '' }
  normalizeTransportConfig(row.protocol, cfg)
  Object.assign(form, { name: row.name, listen: row.listen, listenPort: row.listenPort, serverId: row.serverId ?? 0 }, cfg)
  if (target.tls) void reloadCerts(seq)
  void reloadServers(seq)
  visible.value = true
}

async function reloadCerts(seq = loadSeq): Promise<void> {
  certsLoading.value = true
  try {
    const list = await listAllCerts()
    if (seq === loadSeq) certs.value = list
  } catch {
    // 静默：证书列表加载失败时选择区为空，表单内已有引导提示
  } finally {
    if (seq === loadSeq) certsLoading.value = false
  }
}

/** 拉取服务器下拉选项（本机固定 id=0）；失败时下拉仍保留本机 */
async function reloadServers(seq = loadSeq): Promise<void> {
  try {
    const list = await listServers()
    if (seq === loadSeq) servers.value = list
  } catch {
    // 静默：服务器列表失败时只提供本机
  }
}

/** 切到远程服务器时清理主控本机 path 证书引用（远程入站只能内联 managed 证书或手填节点路径） */
function handleServerChange(): void {
  if (!isRemote.value) return
  const tls = form.tls && typeof form.tls === 'object' ? (form.tls as Record<string, unknown>) : null
  const certID = typeof tls?.certId === 'number' ? tls.certId : 0
  if (!tls || !certID) return
  const cert = certs.value.find((item) => item.id === certID)
  if (cert?.mode !== 'path') return
  tls.certId = undefined
  message.warn(t('该入站已切到远程服务器，不能引用主控本机路径证书；请改选面板存储证书，或在入站 TLS 中直接填写节点上的路径'))
}

/** TLS 前置依赖快捷跳转：展开分组卡、滚动到位并高亮脉冲（无滚动余量的视口下高亮是唯一可见反馈） */
async function jumpToTls(): Promise<void> {
  tlsCollapsed.value = false
  tlsHighlighted.value = true
  clearTimeout(tlsHighlightTimer)
  tlsHighlightTimer = setTimeout(() => (tlsHighlighted.value = false), 1600)
  await nextTick()
  const el = tlsCard.value?.$el as HTMLElement | undefined
  el?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  el?.querySelector<HTMLElement>('.form-group-card__header')?.focus({ preventScroll: true })
}

// 高亮脉冲是一次性定时器，组件卸载时一并清掉
onBeforeUnmount(() => clearTimeout(tlsHighlightTimer))

/** 前往证书页：关闭当前弹框并跳转（证书上传 / 一键自签都在证书页完成） */
function goCerts(): void {
  visible.value = false
  appNavigate('/certs')
}

async function handleSave(): Promise<void> {
  if (!(await formRef.value?.validate())) return
  saving.value = true
  try {
    const { name, listen, listenPort, serverId, ...config } = copy(form)
    if (typeof config.overridePort !== 'number' || config.overridePort <= 0) delete config.overridePort
    // 协议要求必须 TLS：开关不可关闭，保存口径也强制为开启（双保险）
    if (def.value.tlsRequired) {
      const prevTls =
        config.tls && typeof config.tls === 'object' ? (config.tls as Record<string, unknown>) : {}
      config.tls = { ...prevTls, enabled: true }
    }
    const payload: InboundPayload = {
      serverId: typeof serverId === 'number' ? serverId : 0,
      name: typeof name === 'string' ? name : '',
      protocol: def.value.protocol,
      listen: (typeof listen === 'string' && listen ? listen : '::') as ListenAddress,
      // 端口留空（undefined）时后端分配随机空闲端口
      listenPort: typeof listenPort === 'number' && listenPort ? listenPort : undefined,
      config,
    }
    const isEdit = editing.value !== null
    const saved = editing.value ? await updateInbound(editing.value.id, payload) : await createInbound(payload)
    visible.value = false
    // 保存前后端口径一致的弱配置警示：保存时明确提示但不阻断
    if (saved.warnings?.length) message.warn(saved.warnings.join(t('；')))
    else {
      message.success(
        editing.value
          ? t('入站已更新')
          : t('入站已创建，监听 {port} 端口', { port: saved.listenPort }),
      )
    }
    // 远程入站保存后从主控探测端口：TCP 不通通常是节点防火墙/云安全组未放行，直接提示省去排障
    if (saved.serverId) {
      void checkInboundPort(saved.id)
        .then((check) => {
          if (check.checked) {
            if (!check.reachable) message.warn(check.message)
          } else if (!isEdit) {
            // UDP 专有协议无法探测，新建时提示手动确认防火墙
            message.info(check.message)
          }
        })
        .catch(() => {
          // 预检失败不打断保存流程
        })
    }
    emit('saved', saved)
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    saving.value = false
  }
}

defineExpose({ openCreate, openEdit })
</script>

<template>
  <u-dialog v-model="visible" :title="dialogTitle" :style="dialogStyle(1120)">
    <!-- 语义说明：解释这里配的是什么 -->
    <div class="form-intro">
      {{ t('这里配置一个') }}<b>{{ t('真实监听') }}</b>{{ t('：协议、监听地址与端口，以及连接层参数（TLS / Reality / 混淆 / 拥塞算法）。') }}
      {{ t('该端口由本入站下的所有用户共享；用户在「订阅用户」页勾选本入站时自动生成独立凭据，用户名即客户端订阅里的节点名。') }}
    </div>

    <div v-loading="templateLoading">
      <u-form ref="formRef" :model="form" :cols="1" label-width="112px" :disabled="templateLoading">
      <FormGroupCard :title="t('基础配置')">
        <u-form-item
          :label="t('名称')"
          field="name"
          :tips="t('入站备注名，展示于列表与订阅页；留空自动按 协议-序号 生成。用户默认以此名拼接作为节点名')"
        >
          <u-input v-model="form.name" :placeholder="t('留空自动按 协议-序号 生成')" clearable />
        </u-form-item>
        <u-form-item
          :label="t('服务器')"
          field="serverId"
          :tips="t('入站归属的服务器，默认本机。远程服务器的入站会随保存推送到对应节点；远程入站不能引用主控本机路径证书，可直接在 TLS 中填写节点上的路径')"
        >
          <u-select
            v-model="form.serverId"
            :options="serverOptions"
            @update:model-value="handleServerChange"
          />
        </u-form-item>
        <u-form-item
          :label="t('监听地址')"
          field="listen"
          :rules="{ required: t('请选择监听地址') }"
          :tips="t('入站对外监听的网卡地址。前置了 Nginx 等反向代理且只需要本机转发时选「仅本机」；QUIC 类协议（Hysteria2/TUIC）无法经普通反代转发，需选双栈或仅 IPv4 直连')"
        >
          <u-select v-model="form.listen" :options="listenOptions" />
        </u-form-item>
        <u-form-item
          :label="t('监听端口')"
          field="listenPort"
          :tips="t('本入站的监听端口，其下所有用户共用同一个端口。创建时留空由后端自动分配 10000-60000 之间的随机空闲端口；编辑时留空保持原端口')"
        >
          <u-number-input v-model="form.listenPort" :min="1" :max="65535" :placeholder="t('留空自动分配随机空闲端口')" />
        </u-form-item>
        <SchemaField v-for="d in def.basic" :key="d.field" :def="d" :model="form" :certs="availableCerts" />
      </FormGroupCard>

      <FormGroupCard
        v-if="def.tls"
        ref="tlsCard"
        v-model:collapsed="tlsCollapsed"
        :title="t('TLS / 证书')"
        :highlight="tlsHighlighted"
      >
        <!-- 证书引导：加载期间先不闪空状态；没有证书时给出完整引导；已有证书保留「没有合适的证书」跳转提示 -->
        <p v-if="!certsLoading && !certs.length" class="tls-empty">
          {{ t('暂无面板存储证书：可') }}
          <u-button text type="primary" @click="goCerts">{{ t('前往证书页') }}</u-button>
          {{ t('一键生成自签或上传/粘贴 PEM，也可把下方「证书引用」切换为服务器本地路径手动填写。') }}
        </p>
        <p v-else-if="certs.length" class="tls-empty">
          {{ t('没有合适的证书？可') }}
          <u-button text type="primary" @click="goCerts">{{ t('前往证书页') }}</u-button>
          {{ t('生成自签或上传；证书文件已在服务器上时，把「证书引用」切换为服务器本地路径即可。') }}
        </p>
        <!-- 协议要求必须 TLS：开关锁死为开启，不给「能关掉再报错」的错觉 -->
        <u-form-item
          v-if="def.tlsRequired"
          :label="t('启用 TLS')"
          :tips="t('该协议的传输层必须经 TLS 加密（协议要求，不可关闭）；选择面板证书后服务器名称自动带出')"
        >
          <u-switch :model-value="true" disabled />
        </u-form-item>
        <SchemaField v-for="d in tlsFields" :key="d.field" :def="d" :model="form" :certs="availableCerts" />
      </FormGroupCard>

      <FormGroupCard
        v-if="transportSupported(def.protocol)"
        v-model:collapsed="cdnCollapsed"
        :title="t('CDN / 中转设置（选填）')"
      >
        <p class="tls-empty">
          {{ t('适用于 Cloudflare 等 CDN 中转。填写优选 IP 后，订阅将直连该 IP，SNI 与 Host 仍保持为 TLS 域名。留空则使用订阅入口地址和入站监听端口。这里的地址和端口只影响订阅，不改变源站监听。') }}
        </p>
        <SchemaField v-for="d in cdnFields" :key="d.field" :def="d" :model="form" :certs="availableCerts" />
      </FormGroupCard>

      <FormGroupCard
        v-if="advancedFields.length"
        v-model:collapsed="advancedCollapsed"
        :title="t('高级选项')"
        :class="{ 'hy2-advanced': def.protocol === 'hysteria2' }"
      >
        <template v-for="d in advancedFields" :key="d.field">
          <SchemaField :def="d" :model="form" :certs="availableCerts" />
          <BrutalTuner
            v-if="visible && editing && def.protocol === 'hysteria2' && d.field === 'bbrProfile'"
            :key="editing.id"
            v-model:down-mbps="form.downMbps"
            :ignore-client-bandwidth="!!form.ignoreClientBandwidth"
            :current-down-mbps="savedDownMbps"
          />
        </template>
      </FormGroupCard>

      <div v-if="notes.length" class="form-notes">
        <div v-for="n in notes" :key="n" class="form-note">· {{ n }}</div>
      </div>
      </u-form>
    </div>

    <!-- 弱配置警示置于表单底部，加载期间先不渲染，避免模板未回来前闪现虚假告警 -->
    <div v-if="!templateLoading && warnings.length" class="form-warnings">
      <div v-for="w in warnings" :key="w.text" class="form-warning">
        <span class="form-warning-text">⚠ {{ w.text }}</span>
        <u-button v-if="w.jump === 'tls'" text type="primary" @click="jumpToTls">{{ t('去配置 TLS') }}</u-button>
      </div>
    </div>

    <template #footer="{ close }">
      <DialogFooter :loading="saving" :disabled="templateLoading" @cancel="close" @confirm="handleSave" />
    </template>
  </u-dialog>
</template>

<style scoped>
@media (max-width: 640px) {
  /* 双列栅格在手机上会把下行带宽的数值挤出输入框。 */
  .hy2-advanced :deep(.u-grid) {
    grid-template-columns: minmax(0, 1fr) !important;
  }
}

.form-intro {
  margin-bottom: 14px;
  padding: 10px 12px;
  border-radius: var(--u-radius-small);
  background: var(--u-bg-color-hover);
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
  line-height: 1.7;
}

.form-warnings {
  display: grid;
  gap: 6px;
  margin-top: 12px;
  padding: 10px 12px;
  border: 1px solid var(--u-color-warning);
  border-radius: var(--u-radius-small);
  background: rgba(var(--u-color-warning-rgb), 0.08);
}

.form-warning {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.form-warning-text {
  font-size: var(--u-font-size-main-small);
  line-height: 1.6;
  color: var(--u-color-warning);
}

.form-notes {
  margin-top: 4px;
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
  line-height: 1.7;
}

.tls-empty {
  grid-column: 1 / -1;
  margin: 0 0 10px;
  font-size: var(--u-font-size-main-small);
  color: var(--u-text-color-second);
}
</style>
