<!-- 弹窗 footer 的「取消 / 确认」按钮组合：只管按钮形态，取消与确认都抛事件，关弹窗由调用方决定 -->
<script setup lang="ts">
import { UButton } from '@veltra/desktop'

import { t } from '../i18n'

withDefaults(defineProps<{ loading?: boolean; disabled?: boolean; confirmText?: string }>(), {
  confirmText: undefined,
})
defineEmits<{ cancel: []; confirm: [] }>()
</script>

<template>
  <u-button text @click="$emit('cancel')">{{ t('取消') }}</u-button>
  <u-button type="primary" :loading="loading" :disabled="disabled" @click="$emit('confirm')">{{
    confirmText ?? t('保存')
  }}</u-button>
</template>
