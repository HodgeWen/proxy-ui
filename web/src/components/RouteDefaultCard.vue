<!-- 「兜底与默认」页签内容：默认内置规则说明与重置默认（保留自定义规则与规则集）+ 兜底出站选择与保存 -->
<script setup lang="ts">
import { resetDefaultRules, setRouteFinal } from '../api/rule'
import {
  UButton,
  UCard,
  UCardContent,
  UCardHeader,
  USelect,
  message,
} from '@veltra/desktop'
import { computed, shallowRef } from 'vue'

import { confirmAction } from '../confirm-action'
import { t } from '../i18n'

const props = defineProps<{
  /** 出站候选（direct/拦截/自定义出站/启用中的策略组）；兜底在此基础上再排除拦截 */
  outboundOptions: { label: string; value: string }[]
}>()
const emit = defineEmits<{ refresh: [] }>()
/** 兜底出站：初值由页面拉取（getRouteFinal），保存与重置后在此更新并同步回页面 */
const finalOutbound = defineModel<string | undefined>('final', { required: true })

const resetting = shallowRef(false)
const finalSaving = shallowRef(false)

async function handleResetDefault(): Promise<void> {
  const ok = await confirmAction(
    t('重置默认规则'),
    t('将恢复内置默认分流规则（国内直连 + 海外代理 + 广告拦截）、内置规则集默认源、默认 proxy 策略组与兜底出站；自行新增的规则、自定义规则集与其它策略组会保留，确认重置吗？'),
    false,
    t('重置默认'),
  )
  if (!ok) return
  resetting.value = true
  try {
    const res = await resetDefaultRules()
    message.success(
      t('已恢复默认分流：{rules} 条内置规则、{ruleSets} 个内置规则集（自定义规则与规则集已保留）', {
        rules: res.rules,
        ruleSets: res.ruleSets,
      }),
    )
    finalOutbound.value = res.final
    emit('refresh')
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    resetting.value = false
  }
}

// ---------- 兜底出站 ----------

/**
 * 兜底出站候选：在出站候选基础上再去掉 block。
 * 与规则不同，兜底是「未命中时的默认去向」，没有可拦截的对象。
 */
const finalOptions = computed(() => props.outboundOptions.filter((o) => o.value !== 'block'))

/** 已保存的兜底出站不在候选里（出站/策略组被删除）时提示，避免保存了却不知道指向何处 */
const finalDangling = computed(
  () => !!finalOutbound.value && !finalOptions.value.some((o) => o.value === finalOutbound.value),
)

async function handleSaveFinal(): Promise<void> {
  finalSaving.value = true
  try {
    // 下拉可清除，清除即「内核默认」，显式传空串而不是 undefined
    const res = await setRouteFinal(finalOutbound.value ?? '')
    finalOutbound.value = res.final
    message.success(t('兜底出站已保存'))
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    finalSaving.value = false
  }
}
</script>

<template>
  <u-card>
    <u-card-header>{{ t('默认分流规则') }}</u-card-header>
    <u-card-content>
      <div class="default-row">
        <div class="default-info">
          <div class="default-title">{{ t('国内直连 + 海外代理 + 广告拦截') }}</div>
          <div class="section-desc">
            {{ t('默认内置规则：anti-AD 拦截广告、国内域名与 IP 直连、海外常见域名及兜底流量走「proxy」策略组（自动选择）。内置规则集与默认路由规则支持自由编辑和启停，但不可删除；点击重置仅恢复内置默认项，自行新增的额外规则与规则集不会被覆盖。') }}
          </div>
        </div>
        <u-button type="primary" plain :loading="resetting" @click="handleResetDefault">{{ t('重置默认') }}</u-button>
      </div>
    </u-card-content>
  </u-card>

  <u-card>
    <u-card-header>{{ t('兜底出站') }}</u-card-header>
    <u-card-content>
      <div class="final-row">
        <div class="final-body">
          <u-select
            v-model="finalOutbound"
            :options="finalOptions"
            :text="finalOutbound || undefined"
            :placeholder="t('内核默认（首个出站）')"
            clearable
            filterable
            class="final-input"
          />
          <div class="section-desc">
            {{ t('可选直连、自定义出站或「策略组」页签里的策略组；策略组只服务客户端，服务端按 direct 处理，不确定时保持 direct 即可。广告拦截由内置规则集 anti-ad 承担，可在「规则集」页签的「维护内容项」里切换其下载来源。') }}
          </div>
          <div v-if="finalDangling" class="final-warn">
            {{ t('当前兜底出站「{name}」已不在出站或策略组列表中，保存后内核将无法重建，请重新选择后保存。', { name: finalOutbound ?? '' }) }}
          </div>
        </div>
        <u-button type="primary" :loading="finalSaving" @click="handleSaveFinal">{{ t('保存') }}</u-button>
      </div>
    </u-card-content>
  </u-card>
</template>

<style scoped>
.section-desc {
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
}

.default-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}

.default-info {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.default-title {
  font-weight: 600;
}

/* 兜底出站：下拉占主宽度，说明在下，保存按钮与表单同高对齐 */
.final-row {
  display: flex;
  align-items: flex-start;
  gap: 12px;
}

.final-body {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.final-input {
  width: 100%;
  max-width: 420px;
}

.final-warn {
  color: var(--u-color-warning);
  font-size: var(--u-font-size-main-small);
}
</style>
