<!-- 首次设置向导：检测到面板未初始化时创建管理员，成功后自动登录进面板 -->
<script setup lang="ts">
import { message, UButton, UForm, UInput, UPasswordInput } from '@veltra/desktop'
import type { FormExposed } from '@veltra/desktop'
import { reactive, shallowRef, useTemplateRef } from 'vue'
import { useRouter } from 'vue-router'

import AuthShell from '../components/AuthShell.vue'
import { t } from '../i18n'
import { useAuthStore } from '../stores/auth'

const router = useRouter()
const auth = useAuthStore()

const formRef = useTemplateRef<FormExposed>('formRef')
const submitting = shallowRef(false)
const form = reactive({ setupCode: '', username: '', password: '', confirm: '' })

async function handleSubmit() {
  if (submitting.value || !(await formRef.value?.validate())) return
  submitting.value = true
  try {
    // setupCode 随载荷一并提交后端校验（CredentialsPayload 的扩展字段，请求层原样透传）
    const payload = { username: form.username, password: form.password, setupCode: form.setupCode.trim() }
    await auth.doSetup(payload)
    message.success(t('管理员创建成功，已登录'))
    router.push('/dashboard')
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div @keyup.enter="handleSubmit">
    <AuthShell
      :title="t('初始化面板')"
      :description="t('首次启动请用服务器日志中的一次性设置码创建管理员，面板没有默认账号口令。')"
    >
      <u-form ref="formRef" :model="form" :cols="1" label-position="top" size="large">
        <u-input
          :label="t('设置码')"
          field="setupCode"
          :placeholder="t('8 位设置码，见服务器启动日志')"
          :rules="{
            required: t('请输入设置码'),
            minLen: [8, t('设置码为 8 位')],
            maxLen: [8, t('设置码为 8 位')],
          }"
        />
        <u-input
          :label="t('用户名')"
          field="username"
          :placeholder="t('3-64 个字符')"
          :rules="{
            required: t('请输入用户名'),
            minLen: [3, t('用户名至少 3 个字符')],
            maxLen: [64, t('用户名最多 64 个字符')],
          }"
        />
        <u-password-input
          :label="t('密码')"
          field="password"
          :placeholder="t('至少 8 位')"
          :rules="{ required: t('请输入密码'), minLen: [8, t('密码至少 8 位')], maxLen: [72, t('密码最多 72 位')] }"
        />
        <u-password-input
          :label="t('确认密码')"
          field="confirm"
          :placeholder="t('再次输入密码')"
          :rules="{
            required: t('请再次输入密码'),
            validator: (value: string) =>
              value === form.password ? '' : t('两次输入的密码不一致'),
          }"
        />
      </u-form>
      <u-button
        type="primary"
        size="large"
        class="setup-submit"
        :loading="submitting"
        @click="handleSubmit"
      >
        {{ t('创建管理员并进入面板') }}
      </u-button>
    </AuthShell>
  </div>
</template>

<style scoped>
/* 顶部标签形态下输入框通栏，提交按钮同宽对齐 */
.setup-submit {
  width: 100%;
  margin-top: 2px;
  font-weight: 600;
}
</style>
