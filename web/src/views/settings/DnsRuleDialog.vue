<!-- DNS 分流规则新增 / 编辑弹框：域名条件（后缀 / 精确 / 关键字，至少填一项）→ 目标服务器 -->
<script setup lang="ts">
import { UDialog, UForm, UFormItem, UInput, USelect } from '@veltra/desktop'
import type { FormExposed } from '@veltra/desktop'
import { computed, nextTick, reactive, useTemplateRef, watch } from 'vue'

import type { DNSRule } from '../../api/dns'
import DialogFooter from '../../components/DialogFooter.vue'
import { dialogStyle } from '../../dialog-style'
import { t } from '../../i18n'

const visible = defineModel<boolean>('visible', { default: false })
const props = defineProps<{
  /** 正在编辑的规则；null 为新增 */
  editing: DNSRule | null
  /** 当前可用的 DNS 服务器 tag 列表 */
  serverTags: string[]
}>()
const emit = defineEmits<{
  submit: [rule: DNSRule]
}>()

const formRef = useTemplateRef<FormExposed>('formRef')
const form = reactive({
  server: '',
  domainSuffix: '',
  domain: '',
  domainKeyword: '',
})

const serverOptions = computed(() => props.serverTags.map((tag) => ({ label: tag, value: tag })))

function splitValues(raw: string): string[] {
  return raw
    .split(',')
    .map((v) => v.trim())
    .filter(Boolean)
}

function hasAnyCondition(): boolean {
  return (
    splitValues(form.domainSuffix).length > 0 ||
    splitValues(form.domain).length > 0 ||
    splitValues(form.domainKeyword).length > 0
  )
}

const previewText = computed(() => {
  const parts: string[] = []
  const suffix = splitValues(form.domainSuffix)
  const exact = splitValues(form.domain)
  const keyword = splitValues(form.domainKeyword)
  if (suffix.length) parts.push(t('后缀 {values}', { values: suffix.join(t('、')) }))
  if (exact.length) parts.push(t('精确 {values}', { values: exact.join(t('、')) }))
  if (keyword.length) parts.push(t('关键字 {values}', { values: keyword.join(t('、')) }))
  const target = form.server || t('指定服务器')
  if (!parts.length) return t('填写至少一项域名条件后：命中的查询 → 交给 {target} 解析', { target })
  return t('命中 {conditions} 的域名查询 → 交给 {target} 解析', {
    conditions: parts.join(t(' 或 ')),
    target,
  })
})

watch(visible, (open) => {
  if (!open) return
  const src = props.editing
  Object.assign(form, {
    server: src?.server || props.serverTags[0] || '',
    domainSuffix: src?.domainSuffix ?? '',
    domain: src?.domain ?? '',
    domainKeyword: src?.domainKeyword ?? '',
  })
  void nextTick(() => formRef.value?.clearValidate())
})

async function handleConfirm(): Promise<void> {
  if (!(await formRef.value?.validate())) return
  const next: DNSRule = { server: form.server.trim() }
  if (form.domain.trim()) next.domain = form.domain.trim()
  if (form.domainSuffix.trim()) next.domainSuffix = form.domainSuffix.trim()
  if (form.domainKeyword.trim()) next.domainKeyword = form.domainKeyword.trim()
  emit('submit', next)
  visible.value = false
}
</script>

<template>
  <u-dialog
    v-model="visible"
    :title="editing ? t('编辑 DNS 分流规则') : t('新增 DNS 分流规则')"
    :style="dialogStyle(560)"
  >
    <u-form ref="formRef" :model="form" :cols="1" label-width="96px">
      <u-form-item
        :label="t('目标服务器')"
        field="server"
        :rules="{
          required: t('请选择目标 DNS 服务器'),
          validator: (value: string) =>
            value && !serverTags.includes(value) ? t('目标服务器不在当前服务器列表中') : '',
        }"
        :tips="t('命中条件的域名查询将交给该服务器解析')"
      >
        <u-select
          v-model="form.server"
          :options="serverOptions"
          :text="form.server || undefined"
          :clearable="false"
          :placeholder="t('选择 DNS 服务器')"
          filterable
        />
      </u-form-item>

      <u-form-item
        :label="t('域名后缀')"
        field="domainSuffix"
        :rules="{
          validator: () => (hasAnyCondition() ? '' : t('域名后缀、精确域名、域名关键字至少填写一项')),
        }"
        :tips="t('匹配该后缀及其所有子域；多个值用英文逗号分隔，如 cn, szyzh.cc')"
      >
        <u-input v-model="form.domainSuffix" :placeholder="t('如 cn, szyzh.cc（多个用英文逗号分隔）')" clearable />
      </u-form-item>

      <u-form-item :label="t('精确域名')" field="domain" :tips="t('只匹配填写的完整域名本身，不含子域；多个值用英文逗号分隔')">
        <u-input v-model="form.domain" :placeholder="t('如 www.qq.com')" clearable />
      </u-form-item>

      <u-form-item
        :label="t('域名关键字')"
        field="domainKeyword"
        :tips="t('域名包含该词即命中（Clash nameserver-policy 仅支持含点域名片段，纯关键字仅 sing-box 生效）')"
      >
        <u-input v-model="form.domainKeyword" :placeholder="t('如 taobao')" clearable />
      </u-form-item>
    </u-form>

    <div class="preview">{{ previewText }}</div>

    <template #footer="{ close }">
      <DialogFooter :confirm-text="t('确定')" @cancel="close" @confirm="handleConfirm" />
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
  font-size: var(--u-font-size-main-small);
}
</style>
