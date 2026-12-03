<!-- 节点直连地址配置卡：面板经 CDN 访问时填写服务器直连域名或 IP，避免直连节点被解析到 CDN -->
<script setup lang="ts">
import { UButton, UCard, UCardContent, UCardHeader, UIcon, UInput, UTag, UTip, message } from '@veltra/desktop'
import { QuestionFilled } from '@veltra/icons/normal'
import { onMounted, shallowRef } from 'vue'

import { getSubscriptionSettings, saveSubscriptionSettings } from '../api/subscription'

const tipStyle = { maxWidth: '380px', lineHeight: '1.6' }
const directHostTip =
  '默认情况下订阅里的直连节点地址取当前访问面板的域名/IP。如果面板本身套了 Cloudflare 等 CDN，订阅链接虽仍走面板域名，但未填中转地址的直连节点必须填一个未开启 CDN 代理（灰云）的域名或服务器 IP，否则直连流量会被解析到 CDN 边缘节点导致无法连通。'

const loading = shallowRef(true)
const saving = shallowRef(false)
const serverHost = shallowRef('')
const savedHost = shallowRef('')

async function load(): Promise<void> {
  loading.value = true
  try {
    const res = await getSubscriptionSettings()
    serverHost.value = res.serverHost
    savedHost.value = res.serverHost
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    loading.value = false
  }
}

async function handleSave(): Promise<void> {
  saving.value = true
  try {
    const res = await saveSubscriptionSettings({ serverHost: serverHost.value })
    serverHost.value = res.serverHost
    savedHost.value = res.serverHost
    message.success(res.serverHost ? '节点直连地址已保存，客户端更新订阅后生效' : '已清除节点直连地址，将沿用请求 Host')
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>

<template>
  <u-card size="small" class="intro-card">
    <u-card-header>
      <div class="card-header-row">
        <div class="header-title">
          <span>节点直连地址</span>
          <u-tip :content="directHostTip" direction="bottom" alignment="start" :style="tipStyle">
            <u-icon :size="14" class="tip-icon"><QuestionFilled /></u-icon>
          </u-tip>
          <u-tag size="small" :type="savedHost ? 'success' : 'info'">
            {{ savedHost ? '已启用' : '未启用' }}
          </u-tag>
        </div>
      </div>
    </u-card-header>
    <u-card-content>
      <p class="desc">
        面板经 CDN 访问时必须填写，否则直连节点会被解析到 CDN。填写服务器直连域名或 IP 后，未设置中转地址的节点将连接该地址，订阅链接本身仍按当前面板访问地址生成；留空关闭，保存后客户端更新订阅生效（无需重启内核）。
      </p>
      <div class="input-row">
        <u-input
          v-model="serverHost"
          class="host-input"
          clearable
          :disabled="loading"
          placeholder="例如 direct.example.com 或 203.0.113.10（留空沿用访问地址）"
        />
        <u-button type="primary" plain :loading="saving" :disabled="loading" @click="handleSave">保存</u-button>
      </div>
    </u-card-content>
  </u-card>
</template>

<style scoped>
/* intro-card / card-header-row 为 App.vue 全局类 */

.header-title {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.tip-icon {
  color: var(--u-text-color-second);
  cursor: help;
  flex-shrink: 0;
}

.desc {
  margin: 0 0 10px;
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
  line-height: 1.7;
}

.input-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.host-input {
  flex: 1;
  max-width: 460px;
}
</style>
