<!-- 证书页：TLS 证书的一级管理页。
     列表展示来源、域名、到期时间与剩余天数（已过期醒目提示）；新增支持一键自签 / 上传粘贴 PEM / 引用主控本机路径。
     managed 证书会按需内联下发给远程节点；path 模式只代表主控本机路径，远程入站应在入站 TLS 中直接填写节点本地路径。 -->
<script setup lang="ts">
import { createCert, deleteCert, listCerts, selfSignCert, updateCert } from '../api/cert'
import type { CertKeyType, CertPayload, Certificate } from '../api/cert'
import {
  UAction,
  UActionGroup,
  UButton,
  UDialog,
  UFilePicker,
  UForm,
  UFormItem,
  UInput,
  UMultiSelect,
  UNumberInput,
  UPaginator,
  USelect,
  UTable,
  UTag,
  UTextarea,
  defineTableColumns,
  message,
} from '@veltra/desktop'
import type { FormExposed } from '@veltra/desktop'
import { computed, nextTick, onMounted, reactive, shallowRef, useTemplateRef, watch } from 'vue'

import EmptyState from '../components/EmptyState.vue'
import DialogFooter from '../components/DialogFooter.vue'
import FormGroupCard from '../components/FormGroupCard.vue'
import ListSurface from '../components/ListSurface.vue'
import { confirmAction } from '../confirm-action'
import { dialogStyle } from '../dialog-style'
import { usePageActionsTarget } from '../embedded-page'
import { t } from '../i18n'
import { formatDateTime } from '../utils/format'

const pageActionsTarget = usePageActionsTarget()

const certs = shallowRef<Certificate[]>([])
const loading = shallowRef(true)
const deletingId = shallowRef(0)
const pageNumber = shallowRef(1)
const pageSize = shallowRef(20)
const total = shallowRef(0)
let reqSeq = 0

const columns = computed(() =>
  defineTableColumns([
    { key: 'name', name: t('名称'), minWidth: 140 },
    { key: 'mode', name: t('来源'), width: 104, align: 'center' },
    { key: 'domains', name: t('域名 / IP'), minWidth: 200 },
    { key: 'expiry', name: t('到期时间'), minWidth: 210 },
    { key: 'status', name: t('状态'), width: 104, align: 'center' },
    { key: 'actions', name: t('操作'), width: 130, align: 'center' },
  ]),
)

async function refresh(): Promise<void> {
  const seq = ++reqSeq
  loading.value = true
  try {
    const res = await listCerts({ page: pageNumber.value, pageSize: pageSize.value })
    if (seq !== reqSeq) return
    if (res.items.length === 0 && pageNumber.value > 1 && res.total > 0) {
      pageNumber.value = Math.max(1, Math.ceil(res.total / pageSize.value))
      return
    }
    certs.value = res.items
    total.value = res.total
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    if (seq === reqSeq) loading.value = false
  }
}

/** 到期状态标签：解析失败 / 已过期 / 即将到期（14 天内）/ 有效 */
function certStatus(row: Certificate): { label: string; type: 'danger' | 'warning' | 'success' } {
  if (row.certError || !row.notAfter) return { label: t('解析失败'), type: 'danger' }
  if (new Date(row.notAfter).getTime() < Date.now()) return { label: t('已过期'), type: 'danger' }
  if ((row.daysLeft ?? 0) <= 14) return { label: t('即将到期'), type: 'warning' }
  return { label: t('有效'), type: 'success' }
}

function isExpired(row: Certificate): boolean {
  return !!row.notAfter && new Date(row.notAfter).getTime() < Date.now()
}

/** 到期列文案：到期时间 + 剩余 / 已过期天数 */
function expiryText(row: Certificate): string {
  if (row.certError) return row.certError
  if (!row.notAfter) return '—'
  const base = formatDateTime(row.notAfter)
  const days = row.daysLeft
  if (days === null) return base
  return days >= 0
    ? t('{base}（剩 {days} 天）', { base, days })
    : t('{base}（已过期 {days} 天）', { base, days: -days })
}

// ---------- 新增 / 编辑 ----------

/** 新增来源：self 一键自签 / managed 上传粘贴 PEM / path 引用主控本机路径；编辑沿用记录的 mode */
type FormSource = 'self' | 'managed' | 'path'

function defaultCertForm() {
  return {
    name: '',
    source: 'self' as FormSource,
    domain: '',
    sans: [] as string[],
    days: 3650 as number | undefined,
    keyType: 'p256' as CertKeyType,
    certPem: '',
    keyPem: '',
    certPath: '',
    keyPath: '',
  }
}

const formVisible = shallowRef(false)
const editing = shallowRef<Certificate | null>(null)
const saving = shallowRef(false)
const formRef = useTemplateRef<FormExposed>('formRef')
const form = reactive(defaultCertForm())

const sourceOptions = computed(() => [
  { label: t('一键自签（推荐自用）'), value: 'self' },
  { label: t('上传 / 粘贴 PEM'), value: 'managed' },
  { label: t('引用主控本机路径'), value: 'path' },
])

const keyTypeOptions = computed(() => [
  { label: t('ECDSA P-256（推荐：体积小、握手快）'), value: 'p256' },
  { label: t('RSA 2048（兼容老客户端）'), value: 'rsa2048' },
  { label: t('Ed25519（最新，需 TLS 1.3）'), value: 'ed25519' },
])

function openCreate(): void {
  editing.value = null
  Object.assign(form, defaultCertForm())
  formVisible.value = true
  void nextTick(() => formRef.value?.clearValidate())
}

/** 编辑沿用记录的引用方式（创建后不可变更）：自签证书按面板存储口径编辑 */
function openEdit(row: Certificate): void {
  editing.value = row
  Object.assign(form, defaultCertForm(), {
    name: row.name,
    source: row.mode,
    certPath: row.certPath,
    keyPath: row.keyPath,
  })
  formVisible.value = true
  void nextTick(() => formRef.value?.clearValidate())
}

/** 读取本地证书/私钥文件内容填入文本域 */
async function pickPem(target: 'certPem' | 'keyPem', files: File[]): Promise<void> {
  const file = files[0]
  if (file) form[target] = await file.text()
}

async function handleSave(): Promise<void> {
  if (!(await formRef.value?.validate())) return
  saving.value = true
  try {
    if (!editing.value && form.source === 'self') {
      await selfSignCert({
        ...(form.name ? { name: form.name } : {}),
        domain: form.domain.trim(),
        sans: form.sans.map((s) => s.trim()).filter(Boolean),
        days: form.days ?? 3650,
        keyType: form.keyType,
      })
      message.success(t('自签证书已生成，可在入站 TLS 中直接引用'))
    } else {
      const payload: CertPayload =
        form.source === 'managed'
          ? {
              name: form.name,
              mode: 'managed',
              ...(form.certPem || form.keyPem ? { certPem: form.certPem, keyPem: form.keyPem } : {}),
            }
          : {
              name: form.name,
              mode: 'path',
              ...(form.certPath || form.keyPath ? { certPath: form.certPath, keyPath: form.keyPath } : {}),
            }
      if (editing.value) await updateCert(editing.value.id, payload)
      else await createCert(payload)
      message.success(editing.value ? t('证书已更新') : t('证书已添加'))
    }
    formVisible.value = false
    await refresh()
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    saving.value = false
  }
}

async function handleDelete(row: Certificate): Promise<void> {
  const ok = await confirmAction(
    t('删除证书'),
    t('确认删除证书「{name}」吗？被入站 TLS 或 ECH 密钥引用时将无法删除。', { name: row.name }),
    true,
    t('删除'),
  )
  if (!ok) return
  deletingId.value = row.id
  try {
    await deleteCert(row.id)
    message.success(t('证书已删除'))
    await refresh()
  } catch {
    // 错误已由请求封装统一提示
  } finally {
    deletingId.value = 0
  }
}

watch([pageNumber, pageSize], refresh)
onMounted(refresh)
</script>

<template>
  <Teleport defer :to="pageActionsTarget">
    <!-- 列表为空时主入口由空状态 CTA 承担，保持每屏 primary ≤1 -->
    <u-button v-if="total > 0" type="primary" @click="openCreate">{{ t('新增证书') }}</u-button>
  </Teleport>

  <ListSurface :loading="loading">
    <template #meta>{{ t('共 {total} 张证书', { total }) }}</template>

    <u-table :columns="columns" :data="certs" row-key="id" :stripe="false">
      <template #empty>
        <EmptyState
          v-if="!loading"
          :title="t('暂无证书')"
          :description="t('还没有证书。自用可一键生成自签证书（填域名与有效期即可），有正式证书可上传或引用主控本机路径；远程节点建议上传 PEM 由主控统一下发')"
          :cta-text="t('新增证书')"
          @cta="openCreate"
        />
      </template>
      <template #column:mode="{ rowData }">
        <u-tag :type="rowData.mode === 'managed' ? 'success' : 'info'">
          {{ rowData.mode === 'managed' ? t('面板存储') : t('主控本机路径') }}
        </u-tag>
      </template>
      <template #column:domains="{ rowData }">
        <span v-if="rowData.domains?.length" class="cell-domains">{{ rowData.domains.join(t('、')) }}</span>
        <span v-else class="cell-dim">{{ rowData.certError ? '—' : rowData.certPath }}</span>
      </template>
      <template #column:expiry="{ rowData }">
        <span :class="{ 'cell-expired': isExpired(rowData as Certificate) || rowData.certError }">
          {{ expiryText(rowData as Certificate) }}
        </span>
      </template>
      <template #column:status="{ rowData }">
        <u-tag :type="certStatus(rowData as Certificate).type">{{ certStatus(rowData as Certificate).label }}</u-tag>
      </template>
      <template #column:actions="{ rowData }">
        <u-action-group :loading="deletingId === rowData.id">
          <u-action @run="openEdit(rowData as Certificate)">{{ t('编辑') }}</u-action>
          <u-action type="danger" @run="handleDelete(rowData as Certificate)">{{ t('删除') }}</u-action>
        </u-action-group>
      </template>
    </u-table>

    <template v-if="total > 0" #footer>
      <u-paginator
        v-model:page-number="pageNumber"
        v-model:page-size="pageSize"
        :total="total"
        :page-size-options="[10, 20, 50, 100]"
      />
    </template>
  </ListSurface>

  <u-dialog
    v-model="formVisible"
    :title="editing ? t('编辑证书 · {name}', { name: editing.name }) : t('新增证书')"
    :style="dialogStyle(1120)"
  >
    <!-- 内容超高时由 UDialog 自带滚动容器接管，header / footer 常驻 -->
    <u-form ref="formRef" :model="form" :cols="1" label-width="112px">
      <FormGroupCard :title="t('基本信息')">
        <u-form-item
          :label="t('名称')"
          field="name"
          :rules="form.source === 'self' && !editing ? undefined : { required: t('请输入名称') }"
          :tips="
            form.source === 'self' && !editing
              ? t('证书备注名，供入站 TLS 引用时识别；留空取主域名')
              : t('证书备注名，供入站 TLS 引用时识别')
          "
        >
          <u-input v-model="form.name" :placeholder="t('证书备注名')" />
        </u-form-item>
        <u-form-item
          v-if="!editing"
          :label="t('来源')"
          field="source"
          :tips="t('一键自签由面板生成并保管（适合自用）；上传/粘贴已有证书 PEM 交面板保管，远程节点会内联下发；主控本机路径只引用主控上的文件，不接管也不检查远程节点文件')"
        >
          <u-select v-model="form.source" :options="sourceOptions" />
        </u-form-item>
      </FormGroupCard>

      <!-- 一键自签（仅新增） -->
      <FormGroupCard v-if="!editing && form.source === 'self'" :title="t('自签参数')">
        <u-form-item
          :label="t('主域名')"
          field="domain"
          :rules="{ required: t('请输入主域名') }"
          :tips="t('作为证书 CN 与首个 SAN；客户端连接入站时使用的域名需与之一致')"
        >
          <u-input v-model="form.domain" :placeholder="t('如 example.com')" />
        </u-form-item>
        <u-form-item
          :label="t('有效期')"
          field="days"
          :rules="{ required: t('请输入有效期天数') }"
          :tips="t('自签证书需要手动轮换，自用建议一次给足（默认 10 年）；1-36500 天')"
        >
          <u-number-input v-model="form.days" :min="1" :max="36500" :placeholder="t('天数（默认 3650）')" />
        </u-form-item>
        <u-form-item
          :label="t('附加 SAN')"
          field="sans"
          span="full"
          :tips="t('额外覆盖的域名或 IP（如 www.example.com、10.0.0.8），可留空；输入后回车添加')"
        >
          <u-multi-select v-model="form.sans" filterable creatable clearable :placeholder="t('输入域名或 IP 后回车')" />
        </u-form-item>
        <u-form-item :label="t('密钥类型')" field="keyType" :tips="t('默认 ECDSA P-256：体积小、握手快；老客户端兼容性有问题时换 RSA 2048')">
          <u-select v-model="form.keyType" :options="keyTypeOptions" />
        </u-form-item>
      </FormGroupCard>

      <!-- 上传/粘贴 PEM -->
      <FormGroupCard v-if="form.source === 'managed'" :title="t('证书内容')">
        <u-form-item
          :label="t('证书 PEM')"
          field="certPem"
          span="full"
          :rules="editing ? undefined : { required: t('请粘贴或上传证书 PEM') }"
          :tips="t('PEM 格式证书全文（-----BEGIN CERTIFICATE----- 开头）；编辑时留空表示仅改名')"
        >
          <u-textarea v-model="form.certPem" :rows="4" placeholder="-----BEGIN CERTIFICATE-----" />
          <u-file-picker class="pem-upload" accept=".pem,.crt,.cer,text/plain" @pick="pickPem('certPem', $event)">
            <u-button>{{ t('上传证书文件') }}</u-button>
          </u-file-picker>
        </u-form-item>
        <u-form-item
          :label="t('私钥 PEM')"
          field="keyPem"
          span="full"
          :rules="editing ? undefined : { required: t('请粘贴或上传私钥 PEM') }"
          :tips="t('PEM 格式私钥全文（-----BEGIN PRIVATE KEY----- 开头）；填写则需与证书成对替换')"
        >
          <u-textarea v-model="form.keyPem" :rows="4" placeholder="-----BEGIN PRIVATE KEY-----" />
          <u-file-picker class="pem-upload" accept=".pem,.key,text/plain" @pick="pickPem('keyPem', $event)">
            <u-button>{{ t('上传私钥文件') }}</u-button>
          </u-file-picker>
        </u-form-item>
      </FormGroupCard>

      <!-- 引用主控本机路径 -->
      <FormGroupCard v-if="form.source === 'path'" :title="t('主控本机文件路径')">
        <u-form-item
          :label="t('证书路径')"
          field="certPath"
          span="full"
          :rules="editing ? undefined : { required: t('请输入证书路径') }"
          :tips="t('主控服务器上证书文件的绝对路径，内核进程需有读取权限；远程节点入站不能选这里的路径，请在入站 TLS 中直接填写节点本地路径')"
        >
          <u-input v-model="form.certPath" :placeholder="t('主控服务器上证书文件绝对路径')" />
        </u-form-item>
        <u-form-item
          :label="t('私钥路径')"
          field="keyPath"
          span="full"
          :rules="editing ? undefined : { required: t('请输入私钥路径') }"
          :tips="t('主控服务器上私钥文件的绝对路径，与证书路径配套使用')"
        >
          <u-input v-model="form.keyPath" :placeholder="t('主控服务器上私钥文件绝对路径')" />
        </u-form-item>
      </FormGroupCard>
    </u-form>
    <p v-if="editing && form.source === 'managed'" class="pem-hint">{{ t('留空 PEM 内容表示仅改名；填写则需成对替换。') }}</p>
    <template #footer="{ close }">
      <DialogFooter
        :loading="saving"
        :confirm-text="!editing && form.source === 'self' ? t('生成') : t('保存')"
        @cancel="close"
        @confirm="handleSave"
      />
    </template>
  </u-dialog>
</template>

<style scoped>
/* cell-dim / mono 为 App.vue 全局类，其余为本页局部样式 */

.cell-domains {
  font-size: var(--u-font-size-main-small);
  word-break: break-all;
}

/* 域名 / 路径单元格：颜色取全局 cell-dim，这里补截断与小字号 */
.cell-dim {
  font-size: var(--u-font-size-main-small);
  word-break: break-all;
}

/* 已过期 / 解析失败的到期信息用错误色，与状态标签一起构成醒目提示 */
.cell-expired {
  color: var(--u-color-danger);
  font-size: var(--u-font-size-main-small);
}

.pem-upload {
  margin-top: 6px;
}

.pem-hint {
  margin: 8px 0 0;
  font-size: var(--u-font-size-main-small);
  color: var(--u-text-color-second);
}
</style>
