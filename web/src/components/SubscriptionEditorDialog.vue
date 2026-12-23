<!-- 订阅用户新建 / 编辑弹窗：名称、流量配额（数值 + 单位换算）、到期时间（永久 / 日期 + 时刻）、勾选入站；
     打开时按 token 回填并拉取入站列表，保存走创建 / 更新，成功后 emit saved 由父页刷新列表 -->
<script setup lang="ts">
import { date } from '@cat-kit/core'
import {
  UDatePicker,
  UDialog,
  UForm,
  UFormItem,
  UInput,
  UMultiSelect,
  UNumberInput,
  USelect,
  USwitch,
  UTimePicker,
} from '@veltra/desktop'
import type { FormExposed } from '@veltra/desktop'
import { computed, nextTick, reactive, shallowRef, useTemplateRef, watch } from 'vue'

import { listAllInbounds } from '../api/inbound'
import type { Inbound } from '../api/inbound'
import { listServers } from '../api/server'
import type { ServerInfo } from '../api/server'
import { createSubscriptionToken, updateSubscriptionToken } from '../api/subscription'
import type { SubscriptionPayload, SubscriptionToken } from '../api/subscription'
import { dialogStyle } from '../dialog-style'
import { t } from '../i18n'
import { protocolDef } from '../inbound-schema'
import DialogFooter from './DialogFooter.vue'

const visible = defineModel<boolean>('visible', { default: false })
const { token } = defineProps<{ token: SubscriptionToken | null }>()
const emit = defineEmits<{ saved: [editing: boolean] }>()

/** 配额单位；'none' 表示不限 */
type QuotaUnit = 'none' | 'MB' | 'GB' | 'TB'

const quotaUnits = computed<{ label: string; value: QuotaUnit }[]>(() => [
  { label: t('不限'), value: 'none' },
  { label: 'MB', value: 'MB' },
  { label: 'GB', value: 'GB' },
  { label: 'TB', value: 'TB' },
])

const UNIT_BYTES: Record<Exclude<QuotaUnit, 'none'>, number> = {
  MB: 1024 ** 2,
  GB: 1024 ** 3,
  TB: 1024 ** 4,
}

const saving = shallowRef(false)
const inboundsLoading = shallowRef(false)
const formRef = useTemplateRef<FormExposed>('formRef')
const inbounds = shallowRef<Inbound[]>([])
const servers = shallowRef<ServerInfo[]>([])
let loadSeq = 0

const form = reactive({
  name: '',
  quotaUnit: 'none' as QuotaUnit,
  quotaValue: undefined as number | undefined,
  /** 永久有效（关闭时用 expiry 拼到期时刻） */
  permanent: true,
  expiry: { date: undefined as string | undefined, time: undefined as string | undefined },
  nodeInbounds: [] as number[],
})

/** 可勾选的入站：UMultiSelect 不支持逐项禁用，停用的入站不进选项；
     但该用户已勾选的（编辑回显）仍列出并标注「已停用」，否则管理员取消不掉这个节点 */
const inboundOptions = computed(() => {
  const serverName = new Map(
    servers.value.map((server) => [server.id, server.local ? t('本机') : server.name]),
  )
  return [...inbounds.value]
    .sort((a, b) => (a.serverId ?? 0) - (b.serverId ?? 0) || a.id - b.id)
    .filter((inbound) => inbound.enabled || form.nodeInbounds.includes(inbound.id))
    .map((inbound) => ({
      label: t('{server} · {name}（{protocol}，端口 {port}）{disabled}', {
        server: serverName.get(inbound.serverId ?? 0) || inbound.serverName || t('本机'),
        name: inbound.name,
        protocol: protocolDef(inbound.protocol)?.name ?? inbound.protocol,
        port: inbound.listenPort,
        disabled: inbound.enabled ? '' : t(' · 已停用'),
      }),
      value: inbound.id,
    }))
})
/** 未勾选且已停用的入站：不可勾选，列出来让管理员知道为什么没有它 */
const stoppedInbounds = computed(() =>
  inbounds.value.filter((inbound) => !inbound.enabled && !form.nodeInbounds.includes(inbound.id)),
)
const hasEnabledInbound = computed(() => inbounds.value.some((t) => t.enabled))

/** 切到「不限」时清掉数值，避免残留数字被误读成仍在限制用量 */
function handleQuotaUnitChange(unit: QuotaUnit): void {
  if (unit === 'none') form.quotaValue = undefined
}

const quotaRules = {
  validator: (value: number | undefined) =>
    form.quotaUnit !== 'none' && !value ? t('请输入配额数值，或把单位切回「不限」') : '',
}

const expiryRules = {
  validator: (value: string | undefined) =>
    form.permanent || value ? '' : t('请选择到期日期，或切换为「永久有效」'),
}

/** 字节数拆回「数值 + 单位」，便于编辑回显 */
function splitQuota(bytes: number): { value: number | undefined; unit: QuotaUnit } {
  if (!bytes) return { value: undefined, unit: 'none' }
  if (bytes % UNIT_BYTES.TB === 0) return { value: bytes / UNIT_BYTES.TB, unit: 'TB' }
  if (bytes % UNIT_BYTES.GB === 0) return { value: bytes / UNIT_BYTES.GB, unit: 'GB' }
  // 不足 1 GB 的零头按 MB 回显；不足 1 MB 时保留两位小数，避免回显成 0 后校验不过
  return { value: Math.max(0.01, Math.round((bytes / UNIT_BYTES.MB) * 100) / 100), unit: 'MB' }
}

/** 表单到期时刻拆成日期 + 时间（本地时区） */
function splitDateTime(iso: string): { date: string; time: string } {
  const d = date(iso)
  return {
    date: d.format('yyyy-MM-dd'),
    time: d.format('HH:mm:ss'),
  }
}

function quotaBytes(): number {
  if (form.quotaUnit === 'none') return 0
  return Math.round((form.quotaValue ?? 0) * UNIT_BYTES[form.quotaUnit])
}

/** UDatePicker / UTimePicker 默认 dataType 为 string，事件类型仍为联合类型，这里收窄为字符串 */
function setExpiryDate(value?: string | number | Date): void {
  form.expiry.date = typeof value === 'string' ? value : undefined
}

function setExpiryTime(value?: string | number | Date): void {
  form.expiry.time = typeof value === 'string' ? value : undefined
}

/** 到期时刻转 RFC3339；未选日期时为 null */
function expiryISO(): string | null {
  const { date, time } = form.expiry
  return date ? new Date(`${date}T${time || '00:00:00'}`).toISOString() : null
}

// 打开即回填（新建给默认值），随后异步拉取入站列表供勾选
watch(visible, async (open) => {
  if (!open) {
    loadSeq++
    return
  }
  const seq = ++loadSeq
  const quota = splitQuota(token?.trafficLimitBytes ?? 0)
  const expiry = token?.expiresAt ? splitDateTime(token.expiresAt) : undefined
  form.name = token?.name ?? ''
  form.quotaUnit = quota.unit
  form.quotaValue = quota.value
  form.permanent = !expiry
  form.expiry = { date: expiry?.date, time: expiry?.time }
  // 已勾选的入站按节点的 inboundId 回显
  form.nodeInbounds = token ? token.nodes.map((n) => n.inboundId) : []
  void nextTick(() => formRef.value?.clearValidate())
  inboundsLoading.value = true
  try {
    const [list, serverList] = await Promise.all([listAllInbounds(), listServers()])
    if (seq === loadSeq) {
      inbounds.value = list
      servers.value = serverList
    }
  } catch {
    // 错误已由请求封装统一提示，入站列表为空时弹窗内会提示先去创建
  } finally {
    if (seq === loadSeq) inboundsLoading.value = false
  }
})

async function handleSave(): Promise<void> {
  if (!(await formRef.value?.validate())) return
  saving.value = true
  try {
    const payload: SubscriptionPayload = {
      name: form.name.trim(),
      trafficLimitBytes: quotaBytes(),
      expiresAt: form.permanent ? null : expiryISO(),
      // 永久有效时显式清空到期时间（后端按 clearExpiry 优先处理）
      clearExpiry: form.permanent,
      nodeInbounds: form.nodeInbounds,
    }
    const editing = !!token
    if (token) await updateSubscriptionToken(token.id, payload)
    else await createSubscriptionToken(payload)
    visible.value = false
    emit('saved', editing)
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <!-- 新建 / 编辑：名称、配额、到期、勾选的入站 -->
  <u-dialog
    v-model="visible"
    :title="token ? t('编辑订阅用户') : t('新建订阅用户')"
    :style="dialogStyle(620)"
  >
    <u-form ref="formRef" :model="form" :cols="1" label-width="88px">
      <u-input
        :label="t('名称')"
        field="name"
        :placeholder="t('如：我的手机')"
        :tips="t('用于辨识设备或使用者；入站里的用户名由「名称-入站名」生成')"
        :rules="{ required: t('请输入名称') }"
      />
      <u-form-item
        :label="t('流量配额')"
        field="quotaValue"
        :rules="quotaRules"
        :tips="t('上+下行累计用量达到配额后，该用户全部节点自动暂停；清零流量后恢复')"
      >
        <!-- USelect / UDatePicker / UTimePicker 是多根组件，scoped class 落不到根元素上，
             控制宽度的 class 必须放在原生包裹 div 上，否则弹窗里会被下拉框挤变形 -->
        <div class="field-row">
          <div class="field-grow">
            <u-number-input
              v-model="form.quotaValue"
              :min="0"
              :step="1"
              :disabled="form.quotaUnit === 'none'"
              :placeholder="t('不限')"
            />
          </div>
          <div class="field-unit">
            <u-select v-model="form.quotaUnit" :options="quotaUnits" @update:model-value="handleQuotaUnitChange" />
          </div>
        </div>
      </u-form-item>
      <u-form-item
        :label="t('到期时间')"
        field="expiry.date"
        :rules="expiryRules"
        :tips="t('到达该时刻后该用户全部节点自动暂停，续期改这里即可恢复；默认「永久有效」不限制')"
      >
        <div class="field-row">
          <u-switch v-model="form.permanent" :active-text="t('永久有效')" />
          <template v-if="!form.permanent">
            <div class="field-grow">
              <u-date-picker
                :model-value="form.expiry.date"
                data-type="string"
                :placeholder="t('到期日期')"
                @update:model-value="setExpiryDate"
              />
            </div>
            <div class="field-time">
              <u-time-picker
                :model-value="form.expiry.time"
                data-type="string"
                :placeholder="t('时刻')"
                @update:model-value="setExpiryTime"
              />
            </div>
          </template>
        </div>
      </u-form-item>
      <u-multi-select
        :label="t('勾选入站')"
        field="nodeInbounds"
        :options="inboundOptions"
        :placeholder="inboundsLoading ? t('正在加载入站列表…') : t('选择该用户可用的入站')"
        :tips="t('勾选的每个入站都会为该用户生成一个节点（独立凭据、共用入站端口），订阅里只有这些节点；默认不勾，保存后可随时补勾')"
        filterable
      />
      <p class="form-hint">
        {{ t('勾选或取消入站，会在对应入站里创建 / 删除该用户的身份，节点随之增减；保存即生效，内核自动按新配置重建，无需任何额外操作。') }}
        {{ t('只改配额或到期时间同样保存即生效，只暂停 / 恢复节点，不影响链接与端口。') }}
      </p>
      <p v-if="!inboundsLoading && !hasEnabledInbound" class="form-hint is-warning">
        {{ t('暂无启用的入站，请先到「入站」页创建并启用入站，再回来为该用户勾选节点。') }}
      </p>
      <p v-if="stoppedInbounds.length" class="form-hint">
        {{ t('已停用、不可勾选的入站：{names}', { names: stoppedInbounds.map((inbound) => inbound.name).join(t('、')) }) }}
      </p>
    </u-form>

    <template #footer="{ close }">
      <DialogFooter :loading="saving" @cancel="close" @confirm="handleSave" />
    </template>
  </u-dialog>
</template>

<style scoped>
.field-row {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
}

.field-grow {
  flex: 1;
  min-width: 0;
}

.field-unit {
  width: 96px;
  flex-shrink: 0;
}

.field-time {
  width: 120px;
  flex-shrink: 0;
}

.form-hint {
  margin: 0 0 8px;
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
  line-height: 1.7;
}

.form-hint.is-warning {
  color: var(--u-color-warning);
}
</style>
