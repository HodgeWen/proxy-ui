<!-- 全局规则：按对象分四个 tab——路由规则 / 规则集 / 策略组 / 兜底与模板；数据一次性并发拉取，切 tab 不重复请求 -->
<script setup lang="ts">
import PolicyGroupCard from '../components/PolicyGroupCard.vue'
import RuleListCard from '../components/RuleListCard.vue'
import RuleSetCard from '../components/RuleSetCard.vue'
import RuleSetDialog from '../components/RuleSetDialog.vue'
import FinalTemplatesCard from '../components/FinalTemplatesCard.vue'
import { listInbounds } from '../api/inbound'
import type { Inbound } from '../api/inbound'
import { listOutbounds } from '../api/outbound'
import { getRouteFinal, listPolicyGroups, listRuleSets, listRuleTemplates, listRules } from '../api/rule'
import type { PolicyGroup, RuleRecord, RuleSet, RuleTemplate } from '../api/rule'
import { UTabs } from '@veltra/desktop'
import type { TabItem } from '@veltra/desktop'
import { computed, onMounted, shallowRef } from 'vue'

const { initialTab = 'routes' } = defineProps<{
  /** 嵌入 AI 面板时直达的页签 */
  initialTab?: 'routes' | 'sets' | 'groups' | 'final'
}>()

const activeTab = shallowRef(initialTab)
const tabs: TabItem[] = [
  { key: 'routes', name: '路由规则' },
  { key: 'sets', name: '规则集' },
  { key: 'groups', name: '策略组' },
  { key: 'final', name: '兜底与模板' },
]

const rules = shallowRef<RuleRecord[]>([])
const ruleSets = shallowRef<RuleSet[]>([])
const groups = shallowRef<PolicyGroup[]>([])
const templates = shallowRef<RuleTemplate[]>([])
const outboundTags = shallowRef<string[]>([])
const inbounds = shallowRef<Inbound[]>([])
/** 首屏未加载完时各卡片不渲染空状态，避免闪一下「暂无数据」 */
const loading = shallowRef(true)
/** 兜底出站：挂载时拉初值；保存 / 应用模板的更新经 v-model:final 从 FinalTemplatesCard 同步回来 */
const finalOutbound = shallowRef<string | undefined>('')

/** 出站 tag 选项：direct/拦截 + 启用中的自定义出站 + 启用中的策略组 */
const outboundOptions = computed(() => [
  { label: 'direct（直连）', value: 'direct' },
  { label: 'block（拦截）', value: 'block' },
  // direct 出站由固定选项承担，避免下拉里出现两个同名项
  ...outboundTags.value.filter((t) => t !== 'direct').map((t) => ({ label: t, value: t })),
  // 停用的策略组不进配置，不能作为出站供选择
  ...groups.value
    .filter((g) => g.enabled)
    .map((g) => ({ label: `${g.name}（策略组）`, value: g.name })),
])

/** 策略组成员候选：只服务客户端订阅，可选入站节点、direct 与其它策略组 */
const memberOptions = computed(() => [
  { label: 'direct（直连）', value: 'direct' },
  ...inbounds.value
    .filter((i) => i.enabled)
    .map((i) => ({ label: `${i.name}（入站节点）`, value: i.name })),
  ...groups.value
    .filter((g) => g.enabled)
    .map((g) => ({ label: `${g.name}（策略组）`, value: g.name })),
])

/** 拉取页面全部数据；供挂载与各子卡片的 changed 事件复用 */
async function refresh(): Promise<void> {
  try {
    const [ruleList, setList, groupList, templateList, outboundList, inboundList] = await Promise.all([
      listRules(),
      listRuleSets(),
      listPolicyGroups(),
      listRuleTemplates(),
      listOutbounds(),
      listInbounds(),
    ])
    rules.value = ruleList
    ruleSets.value = setList
    groups.value = groupList
    templates.value = templateList
    outboundTags.value = outboundList.filter((o) => o.enabled).map((o) => o.name)
    inbounds.value = inboundList
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    loading.value = false
  }
}

// ---------- 规则集维护弹窗 ----------

const setDialogVisible = shallowRef(false)
/** 当前维护的规则集 ID；刷新后按 ID 重新取，保证弹窗内容跟着更新 */
const maintainingId = shallowRef(0)
const maintaining = computed(() => ruleSets.value.find((s) => s.id === maintainingId.value) ?? null)

function openRuleSet(ruleSet: RuleSet): void {
  maintainingId.value = ruleSet.id
  setDialogVisible.value = true
}

onMounted(() => {
  void Promise.all([
    refresh(),
    getRouteFinal()
      .then((res) => {
        finalOutbound.value = res.final
      })
      .catch(() => {
        // 错误已由请求封装统一提示
      }),
  ])
})
</script>

<template>
  <u-tabs v-model="activeTab" :items="tabs" class="rules-tabs">
    <template #routes>
      <div class="tab-body">
        <rule-list-card
          :rules="rules"
          :rule-sets="ruleSets"
          :outbound-options="outboundOptions"
          :loading="loading"
          @changed="refresh"
          @maintain-rule-set="openRuleSet"
        />
      </div>
    </template>

    <template #sets>
      <div class="tab-body">
        <rule-set-card :rule-sets="ruleSets" :loading="loading" @changed="refresh" @maintain="openRuleSet" />
      </div>
    </template>

    <template #groups>
      <div class="tab-body">
        <policy-group-card :groups="groups" :member-options="memberOptions" :loading="loading" @changed="refresh" />
      </div>
    </template>

    <template #final>
      <div class="tab-body">
        <final-templates-card
          v-model:final="finalOutbound"
          :rules="rules"
          :rule-sets="ruleSets"
          :groups="groups"
          :templates="templates"
          :outbound-options="outboundOptions"
          @refresh="refresh"
        />
      </div>
    </template>
  </u-tabs>

  <!-- 规则集内容项维护弹窗：页面级持有，路由规则弹窗里的「去维护规则集」跨 tab 也能打开 -->
  <rule-set-dialog v-model:visible="setDialogVisible" :rule-set="maintaining" @changed="refresh" />
</template>

<style scoped>
/* tab bar 与内容、同 tab 内的卡片都保持 16px 节奏 */
.rules-tabs {
  gap: 16px;
}

.tab-body {
  display: flex;
  flex-direction: column;
  gap: 16px;
  min-width: 0;
}
</style>
