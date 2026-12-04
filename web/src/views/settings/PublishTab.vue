<!-- 设置页「订阅发布」：影响全部订阅用户节点地址的全局设置。
      直连地址与 IPv6 入口合并为一张卡、一个保存动作，避免两张表单卡并列造成高低错位；
      探测到的本机 IPv6 以轻量可点击标签呈现，点击即填入输入框。 -->
<script setup lang="ts">
import { UButton, UCard, UCardContent, UCardHeader, UIcon, UInput, UTag, UTip, message } from '@veltra/desktop'
import { QuestionFilled } from '@veltra/icons/normal'
import { onMounted, shallowRef } from 'vue'

import { getSubscriptionSettings, saveSubscriptionSettings } from '../../api/subscription'

const tipStyle = { maxWidth: '380px', lineHeight: '1.6' }
const hostTip =
  '默认情况下订阅里的直连节点地址取当前访问面板的域名/IP。如果面板本身套了 Cloudflare 等 CDN，订阅链接虽仍走面板域名，但未填中转地址的直连节点必须填一个未开启 CDN 代理（灰云）的域名或服务器 IP，否则直连流量会被解析到 CDN 边缘节点导致无法连通。'
const ipv6Tip =
  '同一双栈入站下，主节点使用订阅链接里的域名/IP，-ipv6 节点使用此处填写的 IPv6 入口；填裸 IPv6 地址时 TLS SNI 会自动回落为主域名，泛域名证书校验不受影响。推荐做法：主域名只保留 A 记录（覆盖泛域名 AAAA）、此处填服务器公网 IPv6 裸地址、「设置 → DNS」解析策略选 ipv4_only，即可让 sing-box 与 Clash 客户端均走 IPv6 连服务器、而服务端出站严格保持纯 IPv4 防风控。'

const loading = shallowRef(true)
const saving = shallowRef(false)
const serverHost = shallowRef('')
const savedHost = shallowRef('')
const serverIpv6 = shallowRef('')
const savedIpv6 = shallowRef('')
const detectedIpv6s = shallowRef<string[]>([])

async function load(): Promise<void> {
  loading.value = true
  try {
    const res = await getSubscriptionSettings()
    serverHost.value = res.serverHost
    savedHost.value = res.serverHost
    serverIpv6.value = res.serverIpv6
    savedIpv6.value = res.serverIpv6
    detectedIpv6s.value = res.detectedIpv6s ?? []
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    loading.value = false
  }
}

async function handleSave(): Promise<void> {
  saving.value = true
  try {
    const res = await saveSubscriptionSettings({
      serverHost: serverHost.value.trim(),
      serverIpv6: serverIpv6.value.trim(),
    })
    serverHost.value = res.serverHost
    savedHost.value = res.serverHost
    serverIpv6.value = res.serverIpv6
    savedIpv6.value = res.serverIpv6
    detectedIpv6s.value = res.detectedIpv6s ?? []
    message.success('发布设置已保存，客户端更新订阅后生效')
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>

<template>
  <u-card class="settings-card">
    <u-card-header>订阅发布</u-card-header>
    <u-card-content>
      <p class="publish-lead">
        控制全部订阅用户生成的节点地址；只在导出订阅时使用，保存后客户端重新更新订阅即可生效，不需要重启内核。
      </p>

      <div class="publish-field">
        <div class="publish-field-head">
          <div class="publish-field-title">
            <span>节点直连地址</span>
            <u-tip :content="hostTip" direction="bottom" alignment="start" :style="tipStyle">
              <u-icon :size="14" class="publish-tip"><QuestionFilled /></u-icon>
            </u-tip>
            <u-tag size="small" :type="savedHost ? 'success' : 'info'">{{ savedHost ? '已启用' : '未启用' }}</u-tag>
          </div>
          <p class="publish-field-hint">
            面板经 CDN 访问时填写服务器直连域名或 IP；未设置中转地址的节点会使用该地址，留空沿用面板访问地址。
          </p>
        </div>
        <u-input
          v-model="serverHost"
          class="publish-input"
          clearable
          :disabled="loading"
          placeholder="例如 direct.example.com 或 203.0.113.10（留空沿用访问地址）"
        />
      </div>

      <div class="publish-field">
        <div class="publish-field-head">
          <div class="publish-field-title">
            <span>IPv6 节点入口</span>
            <u-tip :content="ipv6Tip" direction="bottom" alignment="start" :style="tipStyle">
              <u-icon :size="14" class="publish-tip"><QuestionFilled /></u-icon>
            </u-tip>
            <u-tag size="small" :type="savedIpv6 ? 'success' : 'info'">
              {{ savedIpv6 ? '已启用' : '未启用' }}
            </u-tag>
          </div>
          <p class="publish-field-hint">
            为监听 <code>::</code> 的双栈入站追加 <code>-ipv6</code> 节点；填服务器公网 IPv6 或纯 AAAA 域名，留空关闭。
          </p>
        </div>
        <u-input
          v-model="serverIpv6"
          class="publish-input"
          clearable
          :disabled="loading"
          placeholder="例如 2001:db8::1 或 v6.example.com（留空关闭）"
        />
        <div v-if="detectedIpv6s.length" class="detected-row">
          <span class="detected-label">本机公网 IPv6 · 点击填入</span>
          <button
            v-for="ip in detectedIpv6s"
            :key="ip"
            type="button"
            class="detected-ip"
            :disabled="loading"
            @click="serverIpv6 = ip"
          >
            {{ ip }}
          </button>
        </div>
      </div>

      <div class="publish-footer">
        <span class="publish-footer-hint">两项均留空即关闭；只影响订阅导出，不修改内核监听。</span>
        <u-button type="primary" :loading="saving" :disabled="loading" @click="handleSave">
          保存发布设置
        </u-button>
      </div>
    </u-card-content>
  </u-card>
</template>

<style scoped>
/* settings-card 为 App.vue 全局类 */

.publish-lead {
  margin: 0 0 18px;
  max-width: 780px;
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
  line-height: 1.7;
}

.publish-field + .publish-field {
  margin-top: 20px;
  padding-top: 20px;
  border-top: 1px solid rgba(var(--u-border-color-rgb), 0.5);
}

.publish-field-head {
  min-width: 0;
}

.publish-field-title {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  font-size: var(--u-font-size-main-default);
  font-weight: 600;
  color: var(--u-text-color-title);
}

.publish-tip {
  color: var(--u-text-color-second);
  cursor: help;
  flex-shrink: 0;
}

.publish-field-hint {
  margin: 5px 0 10px;
  max-width: 780px;
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
  line-height: 1.65;
}

.publish-field-hint code {
  padding: 1px 4px;
  border-radius: 4px;
  background: var(--u-bg-color-middle);
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11px;
}

.publish-input {
  max-width: 560px;
}

.detected-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 10px;
}

.detected-label {
  margin-right: 2px;
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
}

/* 探测地址做成轻量代码标签：比默认按钮轻，不抢输入框的视觉重心 */
.detected-ip {
  padding: 2px 9px;
  border: 1px solid rgba(var(--u-border-color-rgb), 0.65);
  border-radius: 999px;
  color: var(--u-text-color-second);
  background: transparent;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11px;
  line-height: 1.7;
  cursor: pointer;
  transition:
    color var(--u-transition-fast) var(--u-transition-ease-out),
    border-color var(--u-transition-fast) var(--u-transition-ease-out),
    background-color var(--u-transition-fast) var(--u-transition-ease-out);
}

.detected-ip:hover:not(:disabled) {
  color: var(--u-color-primary);
  border-color: rgba(var(--u-color-primary-rgb), 0.5);
  background: rgba(var(--u-color-primary-rgb), 0.06);
}

.detected-ip:disabled {
  cursor: default;
  opacity: 0.5;
}

.publish-footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: 12px;
  margin-top: 22px;
  padding-top: 16px;
  border-top: 1px solid rgba(var(--u-border-color-rgb), 0.5);
}

.publish-footer-hint {
  margin-right: auto;
  color: var(--u-text-color-second);
  font-size: var(--u-font-size-main-small);
}
</style>
