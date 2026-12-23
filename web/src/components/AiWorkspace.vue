<!-- 代理管家全屏视图：承载 UAiChat，transport 元数据与工具来自后端（api-key 只存服务端，
     对话经面板代理流式转发），供应商/模型与推理等级选择由组件原生选择器承担；
     无可用供应商时给出回经典设置页的引导；模式切换由 AppLayout 控制，首次进入时挂载 -->
<script setup lang="ts">
import type { AiLocale, ChatTool, OpenAITransport } from '@veltra/ai'
import { UButton, message, vLoading } from '@veltra/desktop'
import { AiChat, TriangleAlert } from '@veltra/icons/normal'
import type { Component } from 'vue'
import { computed, onMounted, shallowRef } from 'vue'
import { useRouter } from 'vue-router'

import { callAITool, fetchAITools, fetchAITransport } from '../api/ai'
import type { AiToolSchema } from '../api/ai'
import { aiPageTarget } from '../ai-page-map'
import { t } from '../i18n'
import AiPagePanel from './AiPagePanel.vue'
import EmptyState from './EmptyState.vue'

const emit = defineEmits<{ 'switch-classic': [] }>()

const router = useRouter()

const loading = shallowRef(true)
/** 无可用供应商（未配置或均无模型）时展示引导 */
const notReady = shallowRef(false)
const configError = shallowRef('')
const transport = shallowRef<OpenAITransport | null>(null)
const model = shallowRef('')
const tools = shallowRef<ChatTool[]>([])
/** 按需加载的对话组件本体（进入工作台时才拉取 @veltra/ai chunk） */
const chatComponent = shallowRef<Component | null>(null)

/** 空闲时在对话框上方轮播的快捷引导，点击即发送 */
const welcomePrompts = computed(() => [
  t('帮我体检当前全部配置，排查潜在隐患'),
  t('查看当前入站、服务器状态与实时流量'),
  t('帮我新建一个 VLESS Reality 入站并分配给订阅用户'),
  t('查看并优化当前的路由分流规则和 DNS 预设'),
])

/** @veltra/ai 内置组件文案随界面语言切换 */
const aiLocale = computed<Partial<AiLocale>>(() => ({
  copy: t('复制'),
  copied: t('已复制'),
  copyCode: t('复制代码'),
  copyTable: t('复制 Markdown 表格'),
  copyMath: t('复制公式'),
  regenerate: t('重新生成'),
  thinking: t('思考中'),
  thoughtProcess: t('思考过程'),
  completedSteps: (count) => t('已完成 {count} 个步骤', { count }),
  running: t('正在执行'),
  approve: t('批准'),
  reject: t('拒绝'),
  submit: t('提交'),
  skip: t('跳过'),
  scrollToBottom: t('回到最新'),
  clearSession: t('清除会话'),
  clearConfirm: t('确定清空当前对话吗？'),
  expandCode: t('展开代码'),
  collapseCode: t('折叠代码'),
  expandAllLines: (count) => t('展开全部 {count} 行', { count }),
  lineCount: (count) => t('{count} 行', { count }),
  wrapCode: t('自动换行'),
  unwrapCode: t('取消自动换行'),
  inputPlaceholder: t('输入消息...'),
  dropToUpload: t('松开以上传附件'),
  uploadAttachment: t('上传附件'),
  send: t('发送'),
  stop: t('停止生成'),
  viewPanel: t('查看面板'),
  imageLoadFailed: t('图片加载失败'),
  usageTitle: t('上下文用量'),
  usagePrompt: t('输入'),
  usageCompletion: t('输出'),
  usageTotal: t('总计'),
  usageCacheHit: t('缓存命中'),
  usageCacheHitRate: t('缓存命中率'),
  usageCacheMiss: t('缓存未命中'),
  usageCacheCreation: t('缓存写入'),
  usageContextWindow: t('上下文窗口'),
  usageUsed: t('已使用'),
  usageFree: t('可用'),
}))

const systemPrompt = [
  '你是 proxy-ui（内置 sing-box 内核的代理面板）的「代理管家」，帮助用户查询、诊断与配置面板的全部功能。',
  '可用面板工具覆盖：',
  '- 入站管理（含七大协议默认模板 get_inbound_template、监听端口、TLS/Reality/ECH、WS/HTTPUpgrade 与 Cloudflare CDN 中转覆盖）；',
  '- TLS 证书（一键自签、PEM 托管录入如 Cloudflare Origin CA、服务器路径引用与增删改查）；',
  '- 出站与策略组、路由规则（含排序 reorder_rules 与重置默认 reset_default_rules）、自定义规则集与内容项（sing-box .srs / mihomo .mrs/.yaml）；',
  '- 订阅用户（含节点勾选、启停、重置链接、清零流量、sing-box/mihomo 双格式预览）与订阅全局设置（节点直连地址 serverHost、附加 IPv6 入口 serverIpv6 与本机 IPv6 探测）；',
  '- 双端生效 DNS（含 4 套内置预设）与内核状态、内核日志、实时速率、按用户累计流量、面板版本查询；',
  '- 扩展工具：get_config_guide（各模块最佳实践与避坑指南）与 diagnose_config（全量配置实时避坑体检）。',
  '工作规范与避坑要求：',
  '- 面板工具均为延迟加载：需要操作时先调用 search_tools 按关键词检索并获取参数 Schema，再通过 call_tool 调用（name 填工具名，arguments 填参数对象）；',
  '- 配置复杂场景（如 Cloudflare CDN 中转/优选 IP、IPv6 双栈防风控、Hysteria2 带宽与伪装、VLESS Reality/ECH、路由/规则集/DNS/证书）前，先调用 get_config_guide 查阅对应主题避坑清单；',
  '- 调用 update_inbound 修改 config 时，参数会整块替换原配置，务必先调用 list_inbounds 读取原 config 并保留 Reality 密钥对、obfsPassword、psk 等既有字段后再提交；',
  '- 新建入站后若尚无启用用户，该入站不会写入内核配置，需创建或更新订阅用户勾选该入站；',
  '- 涉及端口、域名、协议选择等关键取值而用户未给定时，先用一句话向用户确认再执行；',
  '- 高风险/破坏性操作（删除资源、重置订阅链接、清零流量、重置默认规则）执行前会请求用户确认；',
  '- 任何配置修改保存后内核都会立即按新配置重建并生效，无需单独「应用配置」（订阅全局设置除外，只影响订阅导出）；新配置启动失败时内核自动回到上一份可用配置并把原因回给你；',
  '- 内核随面板自动运行，不存在启停或更换内核的操作；面板可查版本但不可在对话内直接执行升级；',
  '- 配置完成或排查问题时，主动调用 diagnose_config 体检（必要时再调用 preview_subscription 验证订阅导出结果）；',
  '- 回答使用与用户提问相同的语言（无法判断时使用中文），工具结果中的数据如实转述，不要编造。',
].join('\n')

/** 把后端工具描述包装为对话工具（执行回落到后端业务模块）；映射表内的读工具附加右侧页面 */
function toChatTool(schema: AiToolSchema): ChatTool {
  const page = aiPageTarget(schema.name)
  return {
    name: schema.name,
    description: schema.description,
    parameters: schema.parameters,
    needsConfirm: schema.needsConfirm,
    defer: schema.defer,
    ...(page ? { renderTo: 'panel' as const, render: AiPagePanel, panelTitle: page.panelTitle } : {}),
    execute: (args) => callAITool(schema.name, (args ?? {}) as Record<string, unknown>),
  }
}

async function init(): Promise<void> {
  loading.value = true
  configError.value = ''
  notReady.value = false
  try {
    const [aiMod, transportRes, toolSchemas] = await Promise.all([
      import('@veltra/ai'),
      fetchAITransport(),
      fetchAITools(),
    ])
    chatComponent.value = aiMod.UAiChat
    // createOpenAITransport 要求每个供应商至少 1 个模型，无模型的供应商不参与对话
    const usable = transportRes.providers.filter((provider) => provider.models.length > 0)
    if (!usable.length) {
      notReady.value = true
      transport.value = null
      tools.value = []
      return
    }
    const t = aiMod.createOpenAITransport({ providers: usable })
    transport.value = t
    model.value = t.defaultModel
    tools.value = toolSchemas.map(toChatTool)
  } catch (error) {
    transport.value = null
    tools.value = []
    configError.value = error instanceof Error ? error.message : String(error)
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  void init()
})

/** 回经典布局；无可用供应商的引导同时打开设置页 AI 供应商页签 */
function gotoSettings(): void {
  emit('switch-classic')
  void router.push({ path: '/settings', query: { tab: 'ai' } })
}

function retry(): void {
  message.info(t('正在重新加载 AI 配置'))
  void init()
}
</script>

<template>
  <section class="ai-workspace" :aria-label="t('代理管家')">
    <header class="ai-workspace-head">
      <div class="ai-workspace-heading">
        <span class="ai-workspace-mark" aria-hidden="true">
          <AiChat />
        </span>
        <h1 class="ai-workspace-title">{{ t('代理管家') }}</h1>
      </div>
    </header>

    <!-- 未就绪三态（加载中/加载失败/无可用供应商）与对话本体占满剩余工作区 -->
    <div v-loading="loading" class="ai-workspace-body">
      <div v-if="loading || configError || notReady || !transport || !chatComponent" class="ai-workspace-status">
        <EmptyState v-if="loading" :title="t('正在加载 AI 配置…')" />
        <EmptyState
          v-else-if="configError"
          :icon="TriangleAlert"
          :title="t('AI 配置加载失败')"
          :description="configError"
          :cta-text="t('重试')"
          @cta="retry"
        />
        <template v-else>
          <EmptyState
            :icon="AiChat"
            :title="t('尚未配置可用的 AI 供应商')"
            :description="t('请在设置页新增 OpenAI 兼容供应商（接口地址 + API Key）并添加模型后开始对话')"
            :cta-text="t('前往设置配置 AI 供应商')"
            @cta="gotoSettings"
          />
          <u-button class="ai-workspace-retry" @click="retry">{{ t('我已配置，刷新') }}</u-button>
        </template>
      </div>
      <!-- 组件根节点 height: 100%，高度由工作区剩余空间显式给出；内部自带消息滚动 -->
      <component
        :is="chatComponent"
        v-else
        :transport="transport"
        :tools="tools"
        :models="transport.models"
        v-model:model="model"
        :system-prompt="systemPrompt"
        :welcome="welcomePrompts"
        :locale="aiLocale"
        :placeholder="t('以对话查看、诊断或修改面板配置，Enter 发送，Shift + Enter 换行')"
        :max-tool-rounds="20"
        style="height: 100%"
      />
    </div>
  </section>
</template>

<style scoped>
/* 铺满经典布局之上的整块工作台；背景自带不透明底色 + 主题光斑，盖住后方保留挂载的经典页面 */
.ai-workspace {
  position: absolute;
  inset: 0;
  z-index: 40;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background-color: var(--u-bg-color-bottom);
  background-image:
    radial-gradient(52% 40% at 8% -10%, rgba(var(--u-color-primary-rgb), 0.14), transparent 64%),
    radial-gradient(40% 34% at 102% 2%, rgba(var(--u-color-primary-rgb), 0.07), transparent 70%);
  background-repeat: no-repeat;
}

.ai-workspace-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px 24px;
  flex-shrink: 0;
  padding: 10px clamp(18px, 3vw, 44px);
  border-bottom: 1px solid var(--u-border-color);
  background-color: rgba(var(--u-bg-color-top-rgb), 0.68);
  box-shadow: 0 18px 44px -36px rgba(var(--u-text-color-title-rgb), 0.55);
  -webkit-backdrop-filter: var(--u-bg-filter);
  backdrop-filter: var(--u-bg-filter);
}

.ai-workspace-heading {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.ai-workspace-mark {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  flex-shrink: 0;
  color: var(--u-color-primary);
  background: rgba(var(--u-color-primary-rgb), 0.1);
  border-radius: 10px;
}

.ai-workspace-mark svg {
  width: 17px;
  height: 17px;
}

.ai-workspace-title {
  margin: 0;
  font-size: 16px;
  font-weight: var(--u-font-weight-title, 680);
  line-height: 1.2;
  letter-spacing: -0.01em;
  color: var(--u-text-color-title);
}

.ai-workspace-body {
  position: relative;
  flex: 1;
  min-height: 0;
}

.ai-workspace-status {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  height: 100%;
  padding: 24px;
}

.ai-workspace-retry {
  margin-top: 16px;
}
</style>
