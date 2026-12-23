<!-- 设置页「账号」页签：管理员修改密码（原密码校验 + 两次输入一致性） -->
<script setup lang="ts">
import {
  UButton,
  UCard,
  UCardContent,
  UCardHeader,
  UForm,
  UFormItem,
  UPasswordInput,
  USelect,
  message,
} from '@veltra/desktop'
import type { FormExposed } from '@veltra/desktop'
import { computed, reactive, shallowRef, useTemplateRef } from 'vue'

import { LOCALE_OPTIONS, locale, setLocale, t } from '../../i18n'
import type { Locale } from '../../i18n'
import { useAuthStore } from '../../stores/auth'

const auth = useAuthStore()
const languageOptions = computed(() => LOCALE_OPTIONS.map((item) => ({ label: item.label, value: item.code })))

const formRef = useTemplateRef<FormExposed>('formRef')
const saving = shallowRef(false)
const form = reactive({ oldPassword: '', newPassword: '', confirm: '' })

async function handleSave() {
  if (!(await formRef.value?.validate())) return
  saving.value = true
  try {
    await auth.doChangePassword(form.oldPassword, form.newPassword)
    message.success(t('密码已修改'))
    formRef.value?.reset()
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <u-card>
    <u-card-header>{{ t('管理员账号') }}</u-card-header>
    <u-card-content>
      <u-form ref="formRef" :model="form" :cols="2" label-width="96px" class="settings-form">
        <u-password-input
          :label="t('原密码')"
          field="oldPassword"
          :span="1"
          :placeholder="t('请输入原密码')"
          :tips="t('当前登录账号的密码，修改密码前需先验证身份')"
          :rules="{ required: t('请输入原密码') }"
        />
        <u-password-input
          :label="t('新密码')"
          field="newPassword"
          :span="1"
          :placeholder="t('至少 8 位')"
          :tips="t('新密码至少 8 位、最多 72 位；建议混合字母、数字与符号')"
          :rules="{ required: t('请输入新密码'), minLen: [8, t('密码至少 8 位')], maxLen: [72, t('密码最多 72 位')] }"
        />
        <u-password-input
          :label="t('确认新密码')"
          field="confirm"
          :span="1"
          :placeholder="t('再次输入新密码')"
          :tips="t('再次输入一遍新密码，两次不一致将无法保存')"
          :rules="{
            required: t('请再次输入新密码'),
            validator: (value: string) =>
              value === form.newPassword ? '' : t('两次输入的密码不一致'),
          }"
        />
      </u-form>
      <div class="card-actions">
        <u-button type="primary" :loading="saving" @click="handleSave">{{ t('保存密码') }}</u-button>
      </div>
    </u-card-content>
  </u-card>

  <u-card class="settings-card">
    <u-card-header>{{ t('界面语言') }}</u-card-header>
    <u-card-content>
      <u-form :cols="1" label-width="96px">
        <u-form-item :label="t('语言')" :tips="t('切换后立即生效并保存在本地浏览器。')">
          <u-select
            :model-value="locale"
            :options="languageOptions"
            :clearable="false"
            class="language-select"
            @update:model-value="(value: Locale) => setLocale(value)"
          />
        </u-form-item>
      </u-form>
    </u-card-content>
  </u-card>
</template>

<style scoped>
/* card-actions 为 App.vue 全局类 */

.settings-form {
  margin-bottom: 4px;
}

.language-select {
  width: 100%;
  max-width: 320px;
}
</style>
