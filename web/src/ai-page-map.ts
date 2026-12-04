// AI 读工具 → 复用页面映射：工具名、面板标题、嵌入页头文案与页面初始页签集中在这里。
// 只有映射表内的读工具会在 AiWorkspace 中附加 renderTo: 'panel'；映射表外读工具与全部写工具只用调用卡片。
import type { Component } from 'vue'

import CertsView from './views/CertsView.vue'
import DashboardView from './views/DashboardView.vue'
import InboundsView from './views/InboundsView.vue'
import OutboundsView from './views/OutboundsView.vue'
import RulesView from './views/RulesView.vue'
import SettingsView from './views/SettingsView.vue'
import SubscriptionView from './views/SubscriptionView.vue'

export interface AiPageTarget {
  component: Component
  /** UAiSidePanel 面板头标题 */
  panelTitle: string
  /** 嵌入页头标题 */
  title: string
  subtitle: string
  /** 传给页面组件的初始参数（初始页签 / 嵌入标记） */
  props: Record<string, unknown>
}

const RULES_SUBTITLE = '决定什么流量走哪个出站：自上而下逐条匹配，未命中走兜底出站'
const SETTINGS_SUBTITLE = '账号、订阅发布、面板更新、AI 供应商、DNS（主题在底部导航的主题抽屉）'
const DASHBOARD_SUBTITLE = '内核运行状态、实时速率与按用户流量'

export const AI_PAGE_MAP: Partial<Record<string, AiPageTarget>> = {
  list_inbounds: {
    component: InboundsView,
    panelTitle: '入站列表',
    title: '入站',
    subtitle: '服务端协议监听，客户端订阅里的节点来源',
    props: {},
  },
  list_outbounds: {
    component: OutboundsView,
    panelTitle: '出站列表',
    title: '出站',
    subtitle: '流量的出口与路由规则的最终去向，未命中规则的流量也走这里的兜底出站',
    props: {},
  },
  list_certs: {
    component: CertsView,
    panelTitle: '证书列表',
    title: '证书',
    subtitle: 'TLS 证书管理：一键自签、上传/粘贴 PEM、引用服务器路径与到期倒计时',
    props: {},
  },
  list_rules: {
    component: RulesView,
    panelTitle: '路由规则',
    title: '规则 · 路由规则',
    subtitle: RULES_SUBTITLE,
    props: { initialTab: 'routes' },
  },
  list_rule_sets: {
    component: RulesView,
    panelTitle: '规则集',
    title: '规则 · 规则集',
    subtitle: RULES_SUBTITLE,
    props: { initialTab: 'sets' },
  },
  list_policy_groups: {
    component: RulesView,
    panelTitle: '策略组',
    title: '规则 · 策略组',
    subtitle: RULES_SUBTITLE,
    props: { initialTab: 'groups' },
  },
  list_rule_templates: {
    component: RulesView,
    panelTitle: '兜底与模板',
    title: '规则 · 兜底与模板',
    subtitle: RULES_SUBTITLE,
    props: { initialTab: 'final' },
  },
  get_route_final: {
    component: RulesView,
    panelTitle: '兜底与模板',
    title: '规则 · 兜底与模板',
    subtitle: RULES_SUBTITLE,
    props: { initialTab: 'final' },
  },
  list_subscription_tokens: {
    component: SubscriptionView,
    panelTitle: '订阅用户',
    title: '订阅用户',
    subtitle: '为每台设备创建订阅用户，导出客户端订阅链接',
    props: {},
  },
  get_kernel_status: {
    component: DashboardView,
    panelTitle: '内核状态',
    title: '仪表盘',
    subtitle: DASHBOARD_SUBTITLE,
    props: {},
  },
  get_realtime_stats: {
    component: DashboardView,
    panelTitle: '实时速率',
    title: '仪表盘',
    subtitle: DASHBOARD_SUBTITLE,
    props: {},
  },
  get_user_traffic: {
    component: DashboardView,
    panelTitle: '用户流量',
    title: '仪表盘',
    subtitle: DASHBOARD_SUBTITLE,
    props: {},
  },
  get_dns_config: {
    component: SettingsView,
    panelTitle: 'DNS 配置',
    title: '设置 · DNS',
    subtitle: SETTINGS_SUBTITLE,
    props: { embedded: true, initialTab: 'dns' },
  },
  get_subscription_settings: {
    component: SettingsView,
    panelTitle: '订阅发布设置',
    title: '设置 · 订阅发布',
    subtitle: SETTINGS_SUBTITLE,
    props: { embedded: true, initialTab: 'publish' },
  },
  get_panel_versions: {
    component: SettingsView,
    panelTitle: '面板版本',
    title: '设置 · 面板更新',
    subtitle: SETTINGS_SUBTITLE,
    props: { embedded: true, initialTab: 'update' },
  },
}

export function aiPageTarget(toolName: string): AiPageTarget | undefined {
  return AI_PAGE_MAP[toolName]
}
