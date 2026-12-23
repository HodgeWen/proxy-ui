<!-- 策略组卡片：三种模式（故障转移/固定代理/自动选择）增删改启停与客户端节点成员选择 -->
<script setup lang="ts">
import { createPolicyGroup, deletePolicyGroup, setPolicyGroupEnabled, updatePolicyGroup } from '../api/rule'
import type { PolicyGroup, PolicyGroupPayload } from '../api/rule'
import {
  UAction,
  UActionGroup,
  UButton,
  UDialog,
  UForm,
  UFormItem,
  UInput,
  UMultiSelect,
  USelect,
  USwitch,
  UTable,
  UTag,
  defineTableColumns,
  message,
} from '@veltra/desktop'
import type { FormExposed } from '@veltra/desktop'
import { computed, reactive, ref, shallowRef, useTemplateRef } from 'vue'

import { useEnabledOverride } from '../composables/useEnabledOverride'
import { confirmAction } from '../confirm-action'
import { dialogStyle } from '../dialog-style'
import { t } from '../i18n'
import EmptyState from './EmptyState.vue'
import DialogFooter from './DialogFooter.vue'
import FormGroupCard from './FormGroupCard.vue'
import ListSurface from './ListSurface.vue'

const props = defineProps<{
  groups: PolicyGroup[]
  memberOptions: { label: string; value: string }[]
  /** 首屏加载中：不渲染空状态，避免闪一下「暂无策略组」 */
  loading?: boolean
}>()
const emit = defineEmits<{ changed: [] }>()

/** 策略组模式选项 */
const modeOptions = computed(() => [
  { label: t('故障转移（自动切换可用节点）'), value: 'failover' },
  { label: t('固定代理（默认首个成员）'), value: 'fixed' },
  { label: t('自动选择（测速择优）'), value: 'auto' },
])

const columns = computed(() =>
  defineTableColumns([
    { key: 'name', name: t('名称'), minWidth: 140 },
    { key: 'mode', name: t('模式'), width: 130, align: 'center' },
    { key: 'members', name: t('成员'), minWidth: 220 },
    { key: 'enabled', name: t('启用'), width: 80, align: 'center' },
    { key: 'actions', name: t('操作'), width: 150, align: 'center', fixed: 'right' },
  ]),
)

/** 模式短标签：列表只展示「故障转移 / 固定代理 / 自动选择」，完整说明留给下拉 */
function modeLabel(mode: string): string {
  switch (mode) {
    case 'failover':
      return t('故障转移')
    case 'fixed':
      return t('固定代理')
    case 'auto':
      return t('自动选择')
    default:
      return mode
  }
}

/** 启停走本地覆写表驱动开关（USwitch 失败不下刷的 workaround，详见 useEnabledOverride） */
const { rowEnabled, togglingId, toggle: handleToggle } = useEnabledOverride(
  () => props.groups,
  async (row, enabled) => {
    await setPolicyGroupEnabled(row.id, enabled)
    emit('changed')
  },
)

async function handleDelete(row: PolicyGroup): Promise<void> {
  const ok = await confirmAction(
    t('删除策略组'),
    t('确认删除策略组「{name}」吗？被路由规则、其它策略组、兜底出站或 DNS 服务器 detour 引用时无法删除，会提示先改掉这些引用。', {
      name: row.name,
    }),
    true,
    t('删除'),
  )
  if (!ok) return
  deletingId.value = row.id
  try {
    await deletePolicyGroup(row.id)
    message.success(t('策略组已删除'))
    emit('changed')
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    deletingId.value = 0
  }
}

// ---------- 编辑弹窗 ----------

const formVisible = shallowRef(false)
const saving = shallowRef(false)
const deletingId = shallowRef(0)
const editing = shallowRef<PolicyGroup | null>(null)
const formRef = useTemplateRef<FormExposed>('formRef')
/** 分组卡片默认展开，重开弹框时复位 */
const memberCollapsed = ref(false)
const form = reactive<{ name: string; mode: PolicyGroupPayload['mode']; members: string[] }>({
  name: '',
  mode: 'auto',
  members: [],
})

/** 成员候选：入站（客户端节点）、direct 与其它策略组（排除自身，避免无效成员） */
const memberOptions = computed(() =>
  props.memberOptions.filter((o) => o.value !== editing.value?.name),
)

function openCreate(): void {
  editing.value = null
  Object.assign(form, { name: '', mode: 'auto', members: [] })
  memberCollapsed.value = false
  formVisible.value = true
}

function openEdit(row: PolicyGroup): void {
  editing.value = row
  Object.assign(form, { name: row.name, mode: row.mode, members: [...row.members] })
  memberCollapsed.value = false
  formVisible.value = true
}

async function handleSave(): Promise<void> {
  if (!(await formRef.value?.validate())) return
  saving.value = true
  try {
    if (editing.value) await updatePolicyGroup(editing.value.id, form)
    else await createPolicyGroup(form)
    message.success(editing.value ? t('策略组已更新') : t('策略组已创建'))
    formVisible.value = false
    emit('changed')
  } catch {
    // 错误已由请求封装统一提示
    // 失败也同步一次列表：页面数据可能已过期（AI 劥手或其它标签页建过同名策略组），不同步的话
    // 用户看不到报错里「已存在」的那个策略组，也无从判断该怎么办
    emit('changed')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <ListSurface :loading="loading">
    <template #meta>{{ t('共 {count} 个策略组', { count: groups.length }) }}</template>
    <template #actions>
      <!-- 列表为空时主入口由空状态 CTA 承担，保持每屏 primary ≤1 -->
      <u-button v-if="groups.length" type="primary" @click="openCreate">{{ t('新建策略组') }}</u-button>
    </template>

    <u-table :columns="columns" :data="groups" row-key="id" :stripe="false">
      <template #empty>
        <EmptyState
          v-if="!loading"
          :title="t('暂无策略组')"
          :description="t('策略组会随订阅下发，在手机/电脑客户端上呈现为「节点选择 / 自动选择」这类分组；可在「兜底与默认」页签重置默认恢复 proxy 组，或新建一个')"
          :cta-text="t('新建策略组')"
          @cta="openCreate"
        />
      </template>
      <template #column:mode="{ rowData }">
        <u-tag type="info">{{ modeLabel(rowData.mode) }}</u-tag>
      </template>
      <template #column:members="{ rowData }">
        <span v-if="rowData.members.length">{{ rowData.members.join(t('，')) }}</span>
        <span v-else class="cell-dim">{{ t('全部节点') }}</span>
      </template>
      <template #column:enabled="{ rowData }">
        <!-- USwitch 没有 loading，用 disabled 在请求期间挡住重复点击 -->
        <u-switch
          size="small"
          :model-value="rowEnabled(rowData as PolicyGroup)"
          :disabled="togglingId === rowData.id"
          @update:model-value="(v: boolean) => handleToggle(rowData as PolicyGroup, v)"
        />
      </template>
      <template #column:actions="{ rowData }">
        <u-action-group :max="3" :loading="deletingId === rowData.id">
          <u-action @run="openEdit(rowData as PolicyGroup)">{{ t('编辑') }}</u-action>
          <!-- 确认交给 messageConfirm（需说明引用影响），不再叠 need-confirm 气泡 -->
          <u-action type="danger" @run="handleDelete(rowData as PolicyGroup)">{{ t('删除') }}</u-action>
        </u-action-group>
      </template>
    </u-table>
  </ListSurface>

  <u-dialog
    v-model="formVisible"
    :title="editing ? t('编辑策略组 · {name}', { name: editing.name }) : t('新建策略组')"
    :style="dialogStyle(760)"
  >
    <u-form ref="formRef" :model="form" :cols="1" label-width="92px">
      <FormGroupCard :title="t('基础配置')">
        <u-form-item
          :label="t('名称')"
          field="name"
          :rules="{ required: t('请输入名称') }"
          :tips="t('策略组 tag，供路由规则与兜底出站引用；需与出站名不重复')"
        >
          <u-input v-model="form.name" :placeholder="t('策略组 tag，供规则引用')" clearable />
        </u-form-item>
        <u-form-item
          :label="t('模式')"
          field="mode"
          :rules="{ required: t('请选择模式') }"
          :tips="t('三者的差异：固定=手动锁定一个节点（默认首个成员，客户端里也可手动切换）；自动=定时测延迟、永远走最快；故障转移=尽量保持在靠前的可用节点，挂了才切下一个、恢复后切回。日常推荐「自动」，要把流量锁定在指定节点（如流媒体解锁）用「固定」，节点经常不稳用「故障转移」')"
        >
          <u-select v-model="form.mode" :options="modeOptions" />
        </u-form-item>
      </FormGroupCard>

      <FormGroupCard v-model:collapsed="memberCollapsed" :title="t('成员')">
        <u-form-item
          :label="t('成员')"
          span="full"
          :tips="t('策略组只随订阅下发，用于客户端节点选择 / 测速；留空表示自动包含该订阅用户的全部节点（含 IPv6 派生节点）。显式勾选时成员顺序就是优先级：固定模式默认用首个成员，故障转移优先用靠前的可用成员，自动模式与顺序无关。成员可选入站（客户端节点）、direct 或其它策略组；自定义出站是服务端出口，不能作为成员。自动选择 / 故障转移组不要放 direct：直连延迟近 0，会一直选中它')"
        >
          <u-multi-select
            v-model="form.members"
            :options="memberOptions"
            :placeholder="t('选择成员（入站 / direct / 策略组）')"
            clearable
            filterable
          />
        </u-form-item>
      </FormGroupCard>
    </u-form>
    <template #footer="{ close }">
      <DialogFooter :loading="saving" @cancel="close" @confirm="handleSave" />
    </template>
  </u-dialog>
</template>
