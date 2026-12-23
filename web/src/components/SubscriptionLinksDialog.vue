<!-- 订阅链接弹窗：按格式分 tab（自动适配 / sing-box / clash·mihomo），每个 tab 展示该格式的
     链接、复制按钮与对应二维码；停用/到期/超额时在顶部提示链接当前不可用 -->
<script setup lang="ts">
import { qrcode } from 'etiket/qr'
import { UAlert, UButton, UDialog, UTabsHorizontal } from '@veltra/desktop'
import type { TabItem } from '@veltra/desktop'
import { computed, shallowRef, watch } from 'vue'

import { subscriptionLink } from '../api/subscription'
import type { SubscriptionToken } from '../api/subscription'
import { dialogStyle } from '../dialog-style'
import { t } from '../i18n'
import { copyText } from '../utils/clipboard'

const visible = defineModel<boolean>('visible', { default: false })
const { token } = defineProps<{ token: SubscriptionToken | null }>()

/** 三种客户端格式的链接与说明 */
const formats = computed(() => {
  const raw = token?.token
  if (!raw) return []
  return [
    {
      key: 'auto',
      label: t('自动适配'),
      link: subscriptionLink(raw),
      tip: t('扫码导入时自动识别客户端。使用 sing-box 时，请先将内核升级到 1.14 或更高版本。'),
    },
    {
      key: 'singbox',
      label: 'sing-box',
      link: subscriptionLink(raw, 'singbox'),
      tip: t('导入或刷新订阅前，请确认客户端的 sing-box 内核为 1.14 或更高版本。旧版内核无法加载并发 DNS 规则。'),
    },
    {
      key: 'clash',
      label: 'clash / mihomo',
      link: subscriptionLink(raw, 'clash'),
      tip: t('适合 Clash / mihomo（Clash.Meta）系客户端。'),
    },
  ]
})

const activeFormat = shallowRef('auto')
const tabs = computed<TabItem[]>(() => formats.value.map(({ key, label }) => ({ key, name: label })))

// 每次打开回到第一个 tab
watch(visible, (open) => {
  if (open) activeFormat.value = 'auto'
})

const activeTab = computed(
  () => formats.value.find((f) => f.key === activeFormat.value) ?? formats.value[0] ?? null,
)

/** 当前 tab 的二维码 SVG（etiket 生成，内容为面板自身链接，可信） */
const qrSVG = computed(() => {
  const link = activeTab.value?.link
  return link ? qrcode(link, { size: 200, margin: 2 }) : ''
})

/** 链接当前不可用的原因：停用令牌直接失效，到期/超额返回 403；节点状态由后端暂停 */
const blockedReasons = computed(() => {
  const reasons: string[] = []
  if (!token) return reasons
  if (token.revoked) reasons.push(t('该订阅用户已停用，链接已失效'))
  if (token.expired) reasons.push(t('订阅已到期，客户端拉取订阅返回 403'))
  if (token.overQuota) reasons.push(t('流量配额已用尽，客户端拉取订阅返回 403'))
  return reasons
})
</script>

<template>
  <u-dialog
    v-model="visible"
    :title="t('订阅链接 · {name}', { name: token?.name || t('未命名') })"
    :style="dialogStyle(560)"
  >
    <template v-if="token">
      <u-alert
        v-if="blockedReasons.length"
        class="blocked"
        type="warning"
        :title="t('该链接当前不可用')"
        :description="blockedReasons.join(t('；'))"
        show-icon
      />

      <!-- 只需要标签栏：用 UTabs 的轻量版，内容区自己固定高度，避免组件自动包一层滚动容器 -->
      <u-tabs-horizontal v-model="activeFormat" :items="tabs" class="format-tabs" />
      <div v-if="activeTab" class="tab-panel">
        <div class="link-head">
          <code class="link-value">{{ activeTab.link }}</code>
          <u-button size="small" text type="primary" @click="copyText(activeTab.link)">{{ t('复制') }}</u-button>
        </div>
        <div class="qr">
          <!-- etiket 生成的订阅二维码 SVG（内容为面板自身链接，可信） -->
          <!-- eslint-disable-next-line vue/no-v-html -->
          <div class="qr-svg" v-html="qrSVG"></div>
          <p class="qr-tip">{{ activeTab.tip }}</p>
        </div>
      </div>
    </template>

    <template #footer="{ close }">
      <u-button type="primary" @click="close()">{{ t('关闭') }}</u-button>
    </template>
  </u-dialog>
</template>

<style scoped>
.blocked {
  margin-bottom: 14px;
}

.format-tabs {
  margin-bottom: 14px;
}

/* 固定内容区高度：各格式提示文案长度不同，切换 tab 时弹框高度不跳动，
   内容也不放入滚动容器（二维码固定 200px，留出链接行与间距）。 */
.tab-panel {
  display: flex;
  flex-direction: column;
  gap: 14px;
  height: 280px;
}

.link-head {
  display: flex;
  align-items: center;
  gap: 8px;
}

.link-value {
  flex: 1;
  min-width: 0;
  padding: 6px 10px;
  border: 1px solid var(--u-border-color);
  border-radius: var(--u-radius-small);
  font-size: var(--u-font-size-main-small);
  word-break: break-all;
}

.qr {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  flex: 1;
  gap: 16px;
  min-height: 0;
}

.qr-svg {
  width: 200px;
  height: 200px;
  flex-shrink: 0;
}

.qr-svg :deep(svg) {
  width: 100%;
  height: 100%;
}

.qr-tip {
  margin: 0;
  min-width: 0;
  flex: 1;
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
  line-height: 1.7;
}
</style>
