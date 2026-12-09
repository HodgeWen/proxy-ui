<!-- DNS 服务器新增 / 编辑弹框：类型驱动条件字段，经由出站从面板出站与策略组直接选取 -->
<script setup lang="ts">
import { UDialog, UForm, UFormItem, UInput, UNumberInput, USelect } from '@veltra/desktop'
import type { FormExposed } from '@veltra/desktop'
import { computed, nextTick, reactive, useTemplateRef, watch } from 'vue'

import type { DNSServer } from '../../api/dns'
import DialogFooter from '../../components/DialogFooter.vue'
import { dialogStyle } from '../../dialog-style'

const visible = defineModel<boolean>('visible', { default: false })
const props = defineProps<{
  /** 正在编辑的服务器；null 为新增 */
  editing: DNSServer | null
  /** 支持的 DNS 服务器类型 */
  types: string[]
  /** 其它已存在服务器的 tag（用于唯一性校验） */
  existingTags: string[]
  /** 可选的经由出站（含留空直连、direct、启用中的策略组与自定义出站） */
  detourOptions: { label: string; value: string }[]
}>()
const emit = defineEmits<{
  submit: [server: DNSServer]
}>()

const TYPE_META: Record<string, { label: string; defaultPort: number }> = {
  https: { label: 'DoH (https) · 加密推荐', defaultPort: 443 },
  tls: { label: 'DoT (tls) · 加密', defaultPort: 853 },
  h3: { label: 'DoH3 (h3) · 加密', defaultPort: 443 },
  udp: { label: 'UDP (udp) · 明文', defaultPort: 53 },
  tcp: { label: 'TCP (tcp) · 明文', defaultPort: 53 },
  local: { label: '本地解析 (local)', defaultPort: 0 },
}

const formRef = useTemplateRef<FormExposed>('formRef')
const form = reactive<{
  tag: string
  type: string
  server: string
  serverPort?: number
  path: string
  detour: string
}>({
  tag: '',
  type: 'https',
  server: '',
  serverPort: undefined,
  path: '/dns-query',
  detour: '',
})

const typeOptions = computed(() =>
  props.types.map((t) => ({ label: TYPE_META[t]?.label ?? t, value: t })),
)

const isLocal = computed(() => form.type === 'local')
const hasPath = computed(() => form.type === 'https' || form.type === 'h3')
const defaultPortHint = computed(() => {
  const port = TYPE_META[form.type]?.defaultPort
  return port ? `留空默认 ${port}` : '默认'
})

/** 预览端点文本 */
const previewText = computed(() => {
  const tag = form.tag.trim() || '未命名'
  if (isLocal.value) return `${tag}：使用系统本地 DNS 解析`
  const host = form.server.trim() || '<地址>'
  const port = form.serverPort || TYPE_META[form.type]?.defaultPort
  const path = hasPath.value ? form.path.trim() || '/dns-query' : ''
  const detour = form.detour.trim()
  const routeText = detour === 'direct' ? '显式直连' : detour ? `经由 ${detour}` : '默认路由'
  return `${tag}：${form.type}://${host}${port ? `:${port}` : ''}${path}（${routeText}）`
})

watch(visible, (open) => {
  if (!open) return
  const src = props.editing
  const defaultType = props.types.includes('https') ? 'https' : (props.types[0] ?? 'udp')
  Object.assign(form, {
    tag: src?.tag ?? '',
    type: src?.type || defaultType,
    server: src?.server ?? '',
    serverPort: src?.serverPort || undefined,
    path: src?.path ?? (src ? '' : '/dns-query'),
    detour: src?.detour ?? '',
  })
  void nextTick(() => formRef.value?.clearValidate())
})

function handleTypeChange(nextType?: string): void {
  if (!nextType) return
  form.type = nextType
  if ((nextType === 'https' || nextType === 'h3') && !form.path) {
    form.path = '/dns-query'
  }
}

async function handleConfirm(): Promise<void> {
  if (!(await formRef.value?.validate())) return
  const next: DNSServer = {
    tag: form.tag.trim(),
    type: form.type,
  }
  if (!isLocal.value) {
    const addr = form.server.trim()
    if (addr) next.server = addr
    if (form.serverPort) next.serverPort = form.serverPort
  }
  if (hasPath.value && form.path.trim()) {
    next.path = form.path.trim()
  }
  if (form.detour.trim()) {
    next.detour = form.detour.trim()
  }
  emit('submit', next)
  visible.value = false
}
</script>

<template>
  <u-dialog v-model="visible" :title="editing ? `编辑 DNS 服务器 · ${editing.tag}` : '新增 DNS 服务器'" :style="dialogStyle(560)">
    <u-form ref="formRef" :model="form" :cols="1" label-width="96px">
      <u-form-item
        label="名称 (tag)"
        field="tag"
        :rules="{
          required: '请输入服务器名称（tag）',
          validator: (value: string) => {
            const tag = String(value ?? '').trim()
            if (!tag) return '请输入服务器名称（tag）'
            return existingTags.includes(tag) ? `名称「${tag}」与其它服务器重复` : ''
          },
        }"
        tips="规则与默认服务器通过该名称引用，必须唯一，如 ali-doh、cf-doh"
      >
        <u-input v-model="form.tag" placeholder="如 ali-doh、cf-doh" clearable />
      </u-form-item>

      <u-form-item
        label="协议类型"
        field="type"
        :rules="{ required: '请选择协议类型' }"
        tips="DoH / DoT / DoH3 为加密查询（推荐，防运营商劫持与污染）；UDP / TCP 为明文；local 使用系统默认 DNS"
      >
        <u-select
          :model-value="form.type"
          :options="typeOptions"
          :clearable="false"
          @update:model-value="handleTypeChange"
        />
      </u-form-item>

      <template v-if="!isLocal">
        <u-form-item
          label="服务器地址"
          field="server"
          :rules="{
            validator: (value: string) => (String(value ?? '').trim() ? '' : '请输入服务器地址（IP 或域名）'),
          }"
          tips="推荐直接填纯 IP（避免二次解析）：国内如 223.5.5.5 / 1.12.12.12，海外如 1.1.1.1 / 8.8.8.8"
        >
          <u-input v-model="form.server" placeholder="如 223.5.5.5 或 1.1.1.1" clearable />
        </u-form-item>

        <u-form-item label="端口" field="serverPort" tips="留空按协议取标准端口：UDP/TCP 53、DoT 853、DoH/DoH3 443">
          <u-number-input v-model="form.serverPort" :min="1" :max="65535" :placeholder="defaultPortHint" />
        </u-form-item>

        <u-form-item
          v-if="hasPath"
          label="DoH 路径"
          field="path"
          :rules="{
            validator: (value: string) => {
              const p = String(value ?? '').trim()
              return p && !p.startsWith('/') ? 'DoH 路径须以 / 开头' : ''
            },
          }"
          tips="绝大多数 DoH 服务商使用 /dns-query 即可"
        >
          <u-input v-model="form.path" placeholder="/dns-query" clearable />
        </u-form-item>
      </template>

      <u-form-item
        label="经由出站"
        field="detour"
        tips="留空自动处理（国内知名 DoH 直连、海外 DoH 在客户端自动走代理组）；选 direct 强制直连；选策略组或出站则显式经其转发"
      >
        <u-select
          v-model="form.detour"
          :options="detourOptions"
          :text="form.detour || undefined"
          placeholder="默认（留空自动）"
          clearable
          filterable
        />
      </u-form-item>
    </u-form>

    <div class="preview">{{ previewText }}</div>

    <template #footer="{ close }">
      <DialogFooter confirm-text="确定" @cancel="close" @confirm="handleConfirm" />
    </template>
  </u-dialog>
</template>

<style scoped>
.preview {
  margin-top: 4px;
  padding: 8px 12px;
  border-radius: var(--u-radius-small);
  background: var(--u-bg-color-hover);
  color: var(--u-text-color-main);
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: var(--u-font-size-main-small);
  word-break: break-all;
}
</style>
