<!-- AI 助手弹框：底部导航坞按钮打开的近全屏 UDialog，内部承载 UAiChat；
     transport 元数据与工具来自后端（api-key 只存服务端，对话经面板代理流式转发），
     供应商/模型与推理等级选择由组件原生选择器承担；
     关闭弹框即卸载内容、重置当前对话；无可用供应商时给出直达设置页的引导 -->
<script setup lang="ts">
import type { ChatTool, OpenAITransport } from '@veltra/ai'
import { UButton, UDialog, message, vLoading } from '@veltra/desktop'
import { AiChat, TriangleAlert } from '@veltra/icons/normal'
import type { Component } from 'vue'
import { shallowRef, watch } from 'vue'
import { useRouter } from 'vue-router'

import { callAITool, fetchAITools, fetchAITransport } from '../api/ai'
import type { AiToolSchema } from '../api/ai'
import { dialogStyle } from '../dialog-style'
import EmptyState from './EmptyState.vue'

const visible = defineModel<boolean>({ default: false })

const router = useRouter()

const loading = shallowRef(false)
/** 无可用供应商（未配置或均无模型）时展示引导 */
const notReady = shallowRef(false)
const configError = shallowRef('')
const transport = shallowRef<OpenAITransport | null>(null)
const model = shallowRef('')
const tools = shallowRef<ChatTool[]>([])
/** 按需加载的对话组件本体（打开弹框时才拉取 @veltra/ai chunk） */
const chatComponent = shallowRef<Component | null>(null)
let initSeq = 0

const systemPrompt = [
  '你是 proxy-ui（内置 sing-box 内核的代理面板）的 AI 助手，帮助用户查询、诊断与配置面板的全部功能。',
  '可用面板工具覆盖：',
  '- 入站管理（含七大协议默认模板 get_inbound_template、监听端口、TLS/Reality/ECH、WS/HTTPUpgrade 与 Cloudflare CDN 中转覆盖）；',
  '- TLS 证书（一键自签、PEM 托管录入如 Cloudflare Origin CA、服务器路径引用与增删改查）；',
  '- 出站与策略组、路由规则（含排序 reorder_rules）、自定义规则集与内容项（sing-box .srs / mihomo .mrs/.yaml）、一键规则模板；',
  '- 订阅用户（含节点勾选、启停、重置链接、清零流量、sing-box/mihomo 双格式预览）与订阅全局设置（节点直连地址 serverHost、附加 IPv6 入口 serverIpv6 与本机 IPv6 探测）；',
  '- 双端生效 DNS（含 4 套内置预设）与内核状态、内核日志、实时速率、按用户累计流量、面板版本查询；',
  '- 扩展工具：get_config_guide（各模块最佳实践与避坑指南）与 diagnose_config（全量配置实时避坑体检）。',
  '工作规范与避坑要求：',
  '- 配置复杂场景（如 Cloudflare CDN 中转/优选 IP、IPv6 双栈防风控、Hysteria2 带宽与伪装、VLESS Reality/ECH、路由/规则集/DNS/证书）前，先调用 get_config_guide 查阅对应主题避坑清单；',
  '- 调用 update_inbound 修改 config 时，参数会整块替换原配置，务必先调用 list_inbounds 读取原 config 并保留 Reality 密钥对、obfsPassword、psk 等既有字段后再提交；',
  '- 新建入站后若尚无启用用户，该入站不会写入内核配置，需创建或更新订阅用户勾选该入站；',
  '- 涉及端口、域名、协议选择等关键取值而用户未给定时，先用一句话向用户确认再执行；',
  '- 高风险/破坏性操作（删除资源、重置订阅链接、清零流量、应用覆盖型规则模板）执行前会请求用户确认；',
  '- 任何配置修改保存后内核都会立即按新配置重建并生效，无需单独「应用配置」（订阅全局设置除外，只影响订阅导出）；新配置启动失败时内核自动回到上一份可用配置并把原因回给你；',
  '- 内核随面板自动运行，不存在启停或更换内核的操作；面板可查版本但不可在对话内直接执行升级；',
  '- 配置完成或排查问题时，主动调用 diagnose_config 体检（必要时再调用 preview_subscription 验证订阅导出结果）；',
  '- 回答使用中文，工具结果中的数据如实转述，不要编造。',
].join('\n')

/** 把后端工具描述包装为对话工具（执行回落到后端业务模块） */
function toChatTool(schema: AiToolSchema): ChatTool {
  return {
    name: schema.name,
    description: schema.description,
    parameters: schema.parameters,
    needsConfirm: schema.needsConfirm,
    execute: (args) => callAITool(schema.name, (args ?? {}) as Record<string, unknown>),
  }
}

async function init(): Promise<void> {
  const seq = ++initSeq
  loading.value = true
  configError.value = ''
  notReady.value = false
  try {
    const [aiMod, transportRes, toolSchemas] = await Promise.all([
      import('@veltra/ai'),
      fetchAITransport(),
      fetchAITools(),
    ])
    if (seq !== initSeq || !visible.value) return
    chatComponent.value = aiMod.UAiChat
    // createOpenAITransport 要求每个供应商至少 1 个模型，无模型的供应商不参与对话
    const usable = transportRes.providers.filter((provider) => provider.models.length > 0)
    if (!usable.length) {
      notReady.value = true
      transport.value = null
      tools.value = []
      return
    }
    notReady.value = false
    const t = aiMod.createOpenAITransport({ providers: usable })
    transport.value = t
    model.value = t.defaultModel
    tools.value = toolSchemas.map(toChatTool)
  } catch (error) {
    if (seq !== initSeq || !visible.value) return
    transport.value = null
    tools.value = []
    configError.value = error instanceof Error ? error.message : String(error)
  } finally {
    if (seq === initSeq) loading.value = false
  }
}

/** 每次打开（含首次即刻打开）都并发加载对话模块与最新供应商配置；关闭时作废在途请求 */
watch(
  visible,
  (open) => {
    if (open) {
      void init()
    } else {
      initSeq++
      loading.value = false
    }
  },
  { immediate: true },
)

function gotoSettings(): void {
  visible.value = false
  router.push('/settings')
}

function retry(): void {
  message.info('正在重新加载 AI 配置')
  void init()
}
</script>

<template>
  <u-dialog v-model="visible" title="AI 助手" :style="dialogStyle(1280, 94)">
    <template #default="{ maximized }">
      <!-- 未就绪三态（加载中/加载失败/无可用供应商）与对话本体占满弹框内容区 -->
      <div
        v-if="loading || configError || notReady || !transport || !chatComponent"
        v-loading="loading"
        class="ai-dialog-status"
        :style="{ height: maximized ? '100%' : 'calc(90vh - 82px)' }"
      >
        <EmptyState v-if="loading" title="正在加载 AI 配置…" />
        <EmptyState
          v-else-if="configError"
          :icon="TriangleAlert"
          title="AI 配置加载失败"
          :description="configError"
          cta-text="重试"
          @cta="retry"
        />
        <template v-else>
          <EmptyState
            :icon="AiChat"
            title="尚未配置可用的 AI 供应商"
            description="请在设置页新增 OpenAI 兼容供应商（接口地址 + API Key）并添加模型后开始对话"
            cta-text="前往设置配置 AI 供应商"
            @cta="gotoSettings"
          />
          <div class="ai-dialog-ops">
            <u-button @click="retry">我已配置，刷新</u-button>
          </div>
        </template>
      </div>
      <!-- 组件根节点 height: 100%，高度由外层显式给出；内部自带消息滚动 -->
      <component
        :is="chatComponent"
        v-else
        :transport="transport"
        :tools="tools"
        :models="transport.models"
        v-model:model="model"
        :system-prompt="systemPrompt"
        :max-tool-rounds="20"
        :style="{ height: maximized ? '100%' : 'calc(90vh - 82px)' }"
      />
    </template>
  </u-dialog>
</template>

<style scoped>
/* 状态区在弹框内居中；对话本体自身管理布局，这里只铺高度 */
.ai-dialog-status {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
}

.ai-dialog-ops {
  margin-top: 16px;
}
</style>
