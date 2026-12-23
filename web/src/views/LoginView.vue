<!-- 登录页：账号密码登录，成功后跳回来源页或仪表盘 -->
<script setup lang="ts">
import { UButton, UForm, UInput, UPasswordInput } from '@veltra/desktop'
import type { FormExposed } from '@veltra/desktop'
import { reactive, shallowRef, useTemplateRef } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import AuthShell from '../components/AuthShell.vue'
import { t } from '../i18n'
import { useAuthStore } from '../stores/auth'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const formRef = useTemplateRef<FormExposed>('formRef')
const submitting = shallowRef(false)
const form = reactive({ username: '', password: '' })

async function handleSubmit() {
  if (submitting.value || !(await formRef.value?.validate())) return
  submitting.value = true
  try {
    await auth.doLogin({ ...form })
    const redirect = typeof route.query.redirect === 'string' ? route.query.redirect : '/dashboard'
    router.push(redirect)
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div @keyup.enter="handleSubmit">
    <AuthShell :title="t('登录控制台')" :description="t('输入管理员账号，继续管理你的代理网络。')">
      <u-form ref="formRef" :model="form" :cols="1" label-position="top" size="large">
        <u-input
          :label="t('用户名')"
          field="username"
          :placeholder="t('请输入用户名')"
          :rules="{ required: t('请输入用户名') }"
        />
        <u-password-input
          :label="t('密码')"
          field="password"
          :placeholder="t('请输入密码')"
          :rules="{ required: t('请输入密码') }"
        />
      </u-form>
      <u-button
        type="primary"
        size="large"
        class="login-submit"
        :loading="submitting"
        @click="handleSubmit"
      >
        {{ t('登录') }}
      </u-button>
    </AuthShell>
  </div>
</template>

<style scoped>
/* 顶部标签形态下输入框通栏，提交按钮同宽对齐 */
.login-submit {
  width: 100%;
  margin-top: 2px;
  font-weight: 600;
}
</style>
