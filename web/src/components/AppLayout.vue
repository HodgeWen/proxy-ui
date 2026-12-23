<!-- 应用布局：去掉传统侧栏与顶栏，整页即内容画布。
     导航收进底部居中的悬浮导航坞（页面 / 主题·退出），页面标题与副标题作为内容页头，
     各视图通过 Teleport 把页级操作投进 #page-actions。颜色/圆角/阴影全部走 --u-* 主题令牌。
     AI 模式由右下角独立浮动按钮双向切换，用全屏工作台覆盖经典布局并隐藏 Dock；
     首次进入才挂载工作台、之后保持挂载以保留对话 -->
<script setup lang="ts">
import {
  AiChat,
  Download,
  Filter,
  FontColor,
  Internet,
  Logout,
  Monitor,
  Secured,
  Server,
  Setting,
  Share,
  Upload,
} from '@veltra/icons/normal'
import { UScroll } from '@veltra/desktop'
import type { ScrollExposed, ScrollPosition } from '@veltra/desktop'
import type { Component } from 'vue'
import { computed, onBeforeUnmount, onMounted, provide, shallowRef, useTemplateRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { RouteLocationRaw } from 'vue-router'

import AiWorkspace from './AiWorkspace.vue'
import LanguagePicker from './LanguagePicker.vue'
import ThemePicker from './ThemePicker.vue'
import { APP_NAVIGATE_KEY } from '../app-navigation'
import { confirmAction } from '../confirm-action'
import { t } from '../i18n'
import { useAuthStore } from '../stores/auth'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

// ---------- 页头标题与导航索引 ----------

const pageTitle = computed(() => (route.meta.title ? t(route.meta.title) : ''))
const pageSubtitle = computed(() => (route.meta.subtitle ? t(route.meta.subtitle) : ''))

interface DockItem {
  title: string
  icon: Component
  path: string
}

const menus: DockItem[] = [
  { title: '仪表盘', icon: Monitor, path: '/dashboard' },
  { title: '入站', icon: Download, path: '/inbounds' },
  { title: '出站', icon: Upload, path: '/outbounds' },
  { title: '证书', icon: Secured, path: '/certs' },
  { title: '规则', icon: Filter, path: '/rules' },
  { title: '服务器', icon: Server, path: '/servers' },
  { title: '订阅用户', icon: Share, path: '/subscription' },
  { title: '设置', icon: Setting, path: '/settings' },
]

function isActivePath(path: string): boolean {
  return route.path === path || route.path.startsWith(`${path}/`)
}

/** 页头左侧的章节序号，与导航顺序一致，纯装饰但能给出位置感 */
const pageIndex = computed(() => {
  const index = menus.findIndex((item) => isActivePath(item.path))
  return index >= 0 ? String(index + 1).padStart(2, '0') : '00'
})

// ---------- 页头吸顶：滚过顶部留白后，页头随滚动距离连续收起 ----------

const scrollView = useTemplateRef<ScrollExposed>('scrollView')
const pageTopSpacer = useTemplateRef<HTMLElement>('pageTopSpacer')
const pageHead = useTemplateRef<HTMLElement>('pageHead')

/** 页头开始吸顶的滚动位置：页头上方的留白高度 */
let stuckLine = 0
/** 从展开到完全收起所需的滚动距离，进度与滚动距离一一对应，可停在任意中间态 */
const HEAD_COLLAPSE_DISTANCE = 96
/** 当前收起进度（0~1），直接写 CSS 变量驱动样式，避免滚动时触发 Vue 重渲染 */
let headProgress = 0

function setHeadProgress(progress: number): void {
  if (progress === headProgress) return
  headProgress = progress
  pageHead.value?.style.setProperty('--head-progress', progress.toFixed(4))
}

function measureStuckLine(): void {
  stuckLine = pageTopSpacer.value?.offsetHeight ?? 0
}

/** 滚动位置决定收起进度：没有阈值切换，页头高度变化也不会反过来影响状态 */
function handleScroll(position: ScrollPosition): void {
  const y = position.y ?? 0
  setHeadProgress(Math.min(1, Math.max(0, (y - stuckLine) / HEAD_COLLAPSE_DISTANCE)))
}

function syncHeadProgress(): void {
  handleScroll({ y: scrollView.value?.containerRef?.scrollTop ?? 0 })
}

/** 视口宽度变化后重新量取留白高度（clamp 值随视口变化），再按当前位置同步进度 */
function handleResize(): void {
  measureStuckLine()
  syncHeadProgress()
}

onMounted(() => {
  measureStuckLine()
  syncHeadProgress()
  // 只监听视口尺寸；容器内容高度随页头收起变化，交给滚动事件维持进度，避免 ResizeObserver 回环
  window.addEventListener('resize', handleResize)
})

onBeforeUnmount(() => window.removeEventListener('resize', handleResize))

// 切换页面时先复位页头收起态；滚动归零放到新页入场前，避免旧页在淡出过程中先跳回顶部
watch(
  () => route.fullPath,
  () => setHeadProgress(0),
)

function handlePageBeforeEnter(): void {
  scrollView.value?.scrollTo({ y: 0 })
  measureStuckLine()
}

// ---------- AI 模式与导航坞动作 ----------

const AI_MODE_STORAGE_KEY = 'proxy-ui-ai-mode'
/** AI 原生模式：经典布局之上铺满工作台，Dock 不再渲染；刷新按 localStorage 恢复 */
const aiMode = shallowRef(localStorage.getItem(AI_MODE_STORAGE_KEY) === '1')
/** 工作台首次进入才挂载，之后只用 v-show 切换，保住同一页面会话内的对话与工具卡片 */
const aiWorkspaceMounted = shallowRef(aiMode.value)
const loggingOut = shallowRef(false)

function enterAiMode(): void {
  aiWorkspaceMounted.value = true
  aiMode.value = true
  localStorage.setItem(AI_MODE_STORAGE_KEY, '1')
}

function exitAiMode(): void {
  aiMode.value = false
  localStorage.setItem(AI_MODE_STORAGE_KEY, '0')
}

/** 右下角浮动按钮：经典布局 ⇄ 代理管家双向切换 */
function toggleAiMode(): void {
  if (aiMode.value) exitAiMode()
  else enterAiMode()
}

/** 跨页入口（含 AI 右侧面板里的嵌入页面）：AI 模式先切回经典，再导航到目标页 */
function appNavigate(to: RouteLocationRaw): void {
  if (aiMode.value) exitAiMode()
  void router.push(to)
}

provide(APP_NAVIGATE_KEY, appNavigate)

async function handleLogout(): Promise<void> {
  if (loggingOut.value) return
  const ok = await confirmAction(
    t('退出登录'),
    t('退出后需要重新输入账号密码才能回到面板。'),
    false,
    t('退出'),
  )
  if (!ok) return
  loggingOut.value = true
  try {
    await auth.doLogout()
    router.push({ name: 'login' })
  } finally {
    loggingOut.value = false
  }
}
</script>

<template>
  <div class="app-shell">
    <!-- overflow-anchor 关闭：页头收起会改变内容高度，避免滚动锚定反向改写 scrollTop -->
    <u-scroll
      v-show="!aiMode"
      ref="scrollView"
      tag="main"
      class="app-scroll"
      height="100%"
      :container-style="{ overflowAnchor: 'none' }"
      @scroll="handleScroll"
    >
      <!-- 页头留在滚动内容里做成全宽 sticky：贴顶背景覆盖整个滚动视口，
           内部对齐容器再与下方内容共用 1560px 最大宽度和左右 clamp 内距 -->
      <div ref="pageTopSpacer" class="app-page-top" aria-hidden="true" />
      <header ref="pageHead" class="app-page-head">
        <div class="app-page-head-inner">
          <div class="app-page-heading">
            <span class="app-page-index" aria-hidden="true">{{ pageIndex }}</span>
            <div class="app-page-copy">
              <h1 class="app-page-title">{{ pageTitle }}</h1>
              <p class="app-page-subtitle">{{ pageSubtitle }}</p>
            </div>
          </div>
          <!-- 各视图把页级主操作 Teleport 到这里 -->
          <div id="page-actions" class="app-page-actions" />
        </div>
      </header>
      <div class="app-inner">
        <!-- 路由页切换：包一层固定容器，页面可以是多根节点（Teleport + 内容），进出场动画不依赖单根 -->
        <router-view v-slot="{ Component, route: currentRoute }">
          <transition name="page" mode="out-in" appear @before-enter="handlePageBeforeEnter">
            <div :key="currentRoute.path" class="app-page">
              <component :is="Component" />
            </div>
          </transition>
        </router-view>
      </div>
    </u-scroll>

    <!-- 底部导航坞：唯一的全局导航入口；不显示品牌 logo、内核状态、账号名与版本号。
         导航坞固定用浅色变体：亮色主题浅底，暗色主题取比内容区亮一档的深色面板 -->
    <nav v-if="!aiMode" class="app-dock" data-nav-variant="light" :aria-label="t('主导航')">
      <button
        v-for="item in menus"
        :key="item.path"
        class="app-dock-item"
        :class="{ 'is-active': isActivePath(item.path) }"
        type="button"
        :title="t(item.title)"
        :aria-current="isActivePath(item.path) ? 'page' : undefined"
        @click="router.push(item.path)"
      >
        <component :is="item.icon" class="app-dock-item-icon" />
        <span class="app-dock-label">{{ t(item.title) }}</span>
      </button>

      <span class="app-dock-sep" aria-hidden="true" />

      <LanguagePicker>
        <button class="app-dock-tool" type="button" :title="t('语言')" :aria-label="t('切换语言')">
          <Internet class="app-dock-tool-icon" />
        </button>
      </LanguagePicker>
      <ThemePicker>
        <button class="app-dock-tool" type="button" :title="t('主题')" :aria-label="t('切换主题')">
          <FontColor class="app-dock-tool-icon" />
        </button>
      </ThemePicker>
      <button
        class="app-dock-tool app-dock-tool--danger"
        type="button"
        :title="t('退出登录')"
        :aria-label="t('退出登录')"
        :disabled="loggingOut"
        @click="handleLogout"
      >
        <Logout class="app-dock-tool-icon" />
      </button>
    </nav>

    <!-- 代理管家独立浮动按钮：不占导航坞，经典布局与代理管家之间双向切换；进入代理管家时 Dock 隐藏，它仍然常显 -->
    <button
      class="app-ai-fab"
      :class="{ 'is-active': aiMode }"
      type="button"
      data-nav-variant="light"
      :title="aiMode ? t('切换经典模式') : t('代理管家')"
      :aria-label="aiMode ? t('切换经典模式') : t('进入代理管家')"
      :aria-pressed="aiMode"
      @click="toggleAiMode"
    >
      <Monitor v-if="aiMode" class="app-ai-fab-icon" />
      <AiChat v-else class="app-ai-fab-icon" />
    </button>

    <AiWorkspace v-if="aiWorkspaceMounted" v-show="aiMode" @switch-classic="exitAiMode" />
  </div>
</template>

<style scoped>
/* 手写 -webkit-backdrop-filter 必须排在 backdrop-filter 之前：
   lightningcss 压缩时会把顺序相反的无前缀声明丢掉，Chrome / Firefox 会失去毛玻璃。 */
.app-shell {
  position: relative;
  height: 100vh;
  overflow: hidden;
  color: var(--u-text-color-main);
  background-color: var(--u-bg-color-bottom);
}

/* 环境光：内容画布不靠边框分区，只用主题主色的低透明度光斑建立空间层次 */
.app-shell::before {
  content: '';
  position: absolute;
  inset: 0;
  pointer-events: none;
  background-image:
    radial-gradient(58% 46% at 8% -8%, rgba(var(--u-color-primary-rgb), 0.13), transparent 66%),
    radial-gradient(42% 38% at 102% 4%, rgba(var(--u-color-primary-rgb), 0.06), transparent 70%),
    radial-gradient(52% 34% at 50% 108%, rgba(var(--u-color-success-rgb), 0.05), transparent 72%);
  background-repeat: no-repeat;
}

.app-scroll {
  position: relative;
  z-index: 1;
}

/* 内容画布：只承载路由内容；页头独立成全宽 sticky 横幅 */
.app-inner {
  width: 100%;
  max-width: 1560px;
  margin: 0 auto;
  padding: 0 clamp(18px, 3vw, 44px) 140px;
}

/* ---------- 路由页切换：离场快速让位，入场轻抬淡入（out-in 避免新旧页面叠排） ---------- */
.page-leave-active {
  transition:
    opacity 120ms ease-in,
    transform 120ms ease-in;
}

.page-leave-to {
  opacity: 0;
  transform: translateY(-8px);
}

.page-enter-active {
  transition:
    opacity 240ms cubic-bezier(0.22, 1, 0.36, 1),
    transform 240ms cubic-bezier(0.22, 1, 0.36, 1);
}

.page-enter-from {
  opacity: 0;
  transform: translateY(12px);
}

@media (prefers-reduced-motion: reduce) {
  .page-leave-active,
  .page-enter-active {
    transition-duration: 1ms;
  }

  .page-leave-to,
  .page-enter-from {
    transform: none;
  }
}

/* ---------- 页头：滚动内容里的全宽 sticky 横幅，内部对齐容器与内容区同宽 ---------- */

.app-page-top {
  height: clamp(24px, 3.6vw, 44px);
}

.app-page-head {
  /* 顶栏专用毛玻璃：不复用内容区 --u-bg-filter，模糊更重、饱和度更高；
     外观由 --head-progress（0=展开，1=收起，由滚动位置连续计算）插值，
     明暗主题都保留玻璃层次，随 13 套明暗主题自动适配 */
  --head-progress: 0;
  --head-pad-top: clamp(8px, 1vw, 12px);
  --head-pad-bottom: clamp(20px, 2.4vw, 28px);
  --head-pad-stuck: 10px;
  --head-title-size: clamp(27px, 2.8vw, 38px);
  --head-title-size-stuck: 16px;
  --head-heading-gap: 18px;
  --head-heading-gap-stuck: 10px;
  --head-index-size: 12px;
  --head-index-pad: 6px;

  position: sticky;
  top: 0;
  z-index: 20;
  padding: calc(var(--head-pad-top) + (var(--head-pad-stuck) - var(--head-pad-top)) * var(--head-progress)) 0
    calc(var(--head-pad-bottom) + (var(--head-pad-stuck) - var(--head-pad-bottom)) * var(--head-progress));
  background-color: rgba(var(--u-bg-color-top-rgb), calc(0.68 * var(--head-progress)));
  background-image:
    radial-gradient(85% 180% at 100% 0%, rgba(var(--u-color-primary-rgb), calc(0.1 * var(--head-progress))), transparent 58%),
    linear-gradient(112deg, rgba(var(--u-color-primary-rgb), calc(0.08 * var(--head-progress))), transparent 50%);
  background-repeat: no-repeat;
  box-shadow:
    inset 0 1px 0 rgba(var(--u-text-color-white-rgb), calc(0.24 * var(--head-progress))),
    0 1px 0 rgba(var(--u-color-primary-rgb), calc(0.08 * var(--head-progress))),
    0 20px 48px -34px rgba(var(--u-text-color-title-rgb), calc(0.55 * var(--head-progress)));
  -webkit-backdrop-filter: blur(calc(30px * var(--head-progress))) saturate(calc(1 + var(--head-progress)));
  backdrop-filter: blur(calc(30px * var(--head-progress))) saturate(calc(1 + var(--head-progress)));
}

.app-page-head::after {
  content: '';
  position: absolute;
  inset: auto 0 0;
  height: 1px;
  background-color: var(--u-border-color);
  opacity: var(--head-progress);
  pointer-events: none;
}

/* 页头内容对齐层：与 .app-inner 共用 1560px 最大宽度和左右 clamp 内距 */
.app-page-head-inner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: calc(18px + (12px - 18px) * var(--head-progress)) calc(28px + (20px - 28px) * var(--head-progress));
  width: 100%;
  max-width: 1560px;
  margin: 0 auto;
  padding: 0 clamp(18px, 3vw, 44px);
}

.app-page-heading {
  display: flex;
  align-items: flex-start;
  flex: 1;
  gap: calc(
    var(--head-heading-gap-stuck) + (var(--head-heading-gap) - var(--head-heading-gap-stuck)) *
      (1 - var(--head-progress))
  );
  min-width: 0;
}

.app-page-index {
  flex-shrink: 0;
  padding-top: calc(var(--head-index-pad) * (1 - var(--head-progress)));
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: calc(9px + (var(--head-index-size) - 9px) * (1 - var(--head-progress)));
  font-weight: 600;
  line-height: 1;
  letter-spacing: calc(0.16em + 0.06em * (1 - var(--head-progress)));
  color: var(--u-color-primary);
  opacity: 0.78;
}

.app-page-copy {
  min-width: 0;
}

.app-page-title {
  margin: 0;
  font-size: calc(
    var(--head-title-size-stuck) + (var(--head-title-size) - var(--head-title-size-stuck)) *
      (1 - var(--head-progress))
  );
  font-weight: var(--u-font-weight-title, 700);
  line-height: calc(1.08 + 0.12 * var(--head-progress));
  letter-spacing: calc(-0.035em + 0.025em * var(--head-progress));
  color: var(--u-text-color-title);
}

.app-page-subtitle {
  max-width: 760px;
  max-height: calc(48px * (1 - var(--head-progress)));
  margin: calc(9px * (1 - var(--head-progress))) 0 0;
  overflow: hidden;
  font-size: var(--u-font-size-main-small);
  line-height: 1.6;
  color: var(--u-text-color-second);
  opacity: calc(1 - var(--head-progress));
}

.app-page-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  min-width: 0;
  max-width: 100%;
  padding-bottom: calc(2px * (1 - var(--head-progress)));
}

/* ---------- 底部导航坞 ---------- */

.app-dock {
  position: fixed;
  left: 50%;
  bottom: calc(16px + env(safe-area-inset-bottom, 0px));
  z-index: 60;
  display: flex;
  align-items: center;
  gap: 2px;
  max-width: calc(100vw - 24px);
  padding: 6px;
  overflow-x: auto;
  scrollbar-width: none;
  transform: translateX(-50%);
  color: var(--u-nav-color);
  background-color: var(--u-nav-bg-surface);
  background-image: var(--u-nav-surface-overlay), var(--u-nav-bg-image, none);
  background-repeat: no-repeat;
  border: 1px solid var(--u-nav-surface-hairline);
  border-radius: 20px;
  box-shadow:
    0 26px 60px -28px rgba(var(--u-text-color-title-rgb), 0.5),
    0 2px 10px rgba(var(--u-text-color-title-rgb), 0.08),
    inset 0 1px 0 rgba(255, 255, 255, 0.16);
  -webkit-backdrop-filter: var(--u-bg-filter);
  backdrop-filter: var(--u-bg-filter);
}

/* 品牌 logo 已移除，导航坞直接从页面入口开始 */
.app-dock-item {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 3px;
  min-width: 58px;
  flex-shrink: 0;
  height: 52px;
  padding: 0 8px;
  border: none;
  border-radius: 14px;
  color: var(--u-nav-color);
  background: transparent;
  font: inherit;
  cursor: pointer;
  transition: background-color 0.16s ease, color 0.16s ease;
}

.app-dock::-webkit-scrollbar {
  display: none;
}

.app-dock-item:hover {
  color: var(--u-nav-hover-color);
  background: var(--u-nav-hover-bg);
}

.app-dock-item.is-active {
  color: var(--u-nav-active-color);
  background: var(--u-nav-active-bg);
  box-shadow: inset 0 0 0 1px rgba(var(--u-color-primary-rgb), 0.16);
}

.app-dock-item-icon {
  width: 17px;
  height: 17px;
}

.app-dock-label {
  font-family: var(--u-font-family-label, var(--u-font-family));
  font-size: 10px;
  font-weight: 500;
  line-height: 1;
  letter-spacing: 0.03em;
  white-space: nowrap;
}

.app-dock-item.is-active .app-dock-label {
  font-weight: 650;
}

.app-dock-sep {
  width: 1px;
  height: 26px;
  flex-shrink: 0;
  margin: 0 5px;
  background: var(--u-nav-sub-border-color);
}

.app-dock-tool {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 38px;
  height: 38px;
  padding: 0;
  border: none;
  border-radius: 12px;
  color: var(--u-nav-second-color);
  background: transparent;
  cursor: pointer;
  transition: background-color 0.16s ease, color 0.16s ease;
}

.app-dock-tool:hover {
  color: var(--u-nav-hover-color);
  background: var(--u-nav-hover-bg);
}

.app-dock-tool--danger:hover {
  color: var(--u-color-danger);
  background: rgba(var(--u-color-danger-rgb), 0.1);
}

.app-dock-tool:disabled {
  cursor: default;
  opacity: 0.5;
}

.app-dock-tool-icon {
  width: 16px;
  height: 16px;
}

/* ---------- AI 浮动按钮：独立于导航坞，经典布局 ⇄ 代理管家 ---------- */

.app-ai-fab {
  position: fixed;
  right: clamp(14px, 2.2vw, 28px);
  bottom: calc(18px + env(safe-area-inset-bottom, 0px));
  z-index: 70;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 52px;
  height: 52px;
  padding: 0;
  color: var(--u-color-on-primary);
  background-color: var(--u-color-primary);
  background-image: radial-gradient(120% 120% at 22% 0%, rgba(255, 255, 255, 0.3), transparent 60%);
  background-repeat: no-repeat;
  border: 1px solid rgba(var(--u-color-primary-rgb), 0.5);
  border-radius: 50%;
  box-shadow:
    0 18px 40px -18px rgba(var(--u-color-primary-rgb), 0.7),
    0 2px 8px rgba(var(--u-text-color-title-rgb), 0.16),
    inset 0 1px 0 rgba(255, 255, 255, 0.28);
  cursor: pointer;
  transition:
    transform 0.16s ease,
    color 0.16s ease,
    background-color 0.16s ease,
    box-shadow 0.16s ease;
}

.app-ai-fab:hover {
  transform: translateY(-2px);
}

/* AI 模式下退回导航坞同款玻璃表面，表示「点它回到经典布局」 */
.app-ai-fab.is-active {
  color: var(--u-nav-color);
  background-color: var(--u-nav-bg-surface);
  background-image: var(--u-nav-surface-overlay);
  border-color: var(--u-nav-surface-hairline);
  box-shadow:
    0 26px 60px -28px rgba(var(--u-text-color-title-rgb), 0.5),
    0 2px 10px rgba(var(--u-text-color-title-rgb), 0.08),
    inset 0 1px 0 rgba(255, 255, 255, 0.16);
  -webkit-backdrop-filter: var(--u-bg-filter);
  backdrop-filter: var(--u-bg-filter);
}

.app-ai-fab-icon {
  width: 22px;
  height: 22px;
}

.app-dock-item:focus-visible,
.app-dock-tool:focus-visible,
.app-ai-fab:focus-visible {
  outline: 2px solid var(--u-color-primary);
  outline-offset: 2px;
}

@media (prefers-reduced-motion: reduce) {
  .app-dock-item,
  .app-dock-tool,
  .app-ai-fab {
    transition: none;
  }

  .app-ai-fab:hover {
    transform: none;
  }
}

/* 平板起只留图标，导航坞收窄；桌面端保留图标 + 文字 */
@media (max-width: 640px) {
  .app-dock-item {
    min-width: 42px;
    width: 42px;
    height: 42px;
    padding: 0;
    border-radius: 12px;
  }

  .app-dock-label {
    display: none;
  }

  /* 图标模式只给当前页露出文字，窄屏也能确认自己在哪 */
  .app-dock-item.is-active {
    width: auto;
    min-width: 50px;
    padding: 0 6px;
  }

  .app-dock-item.is-active .app-dock-label {
    display: block;
    font-size: 9px;
  }

  .app-dock-tool {
    width: 34px;
    height: 38px;
  }

  .app-dock-sep {
    margin: 0 2px;
  }
}

/* 窄屏：导航坞贴住两侧，必要时横向滚动，不挤压图标 */
@media (max-width: 480px) {
  .app-dock {
    left: 8px;
    right: 8px;
    bottom: calc(8px + env(safe-area-inset-bottom, 0px));
    max-width: none;
    justify-content: flex-start;
    padding: 4px;
    overflow-x: auto;
    border-radius: 16px;
    transform: none;
    scrollbar-width: none;
  }

  .app-dock-item {
    min-width: 34px;
    width: 34px;
    height: 40px;
    flex-shrink: 0;
  }

  .app-dock-tool {
    width: 34px;
    height: 40px;
    flex-shrink: 0;
  }

  /* 导航坞贴满两侧时，浮动按钮上移到坞上方，避免互相遮挡 */
  .app-ai-fab {
    bottom: calc(66px + env(safe-area-inset-bottom, 0px));
  }

  .app-page-head {
    --head-pad-stuck: 8px;
    --head-title-size-stuck: 15px;
    --head-heading-gap: 12px;
    --head-heading-gap-stuck: 8px;
    --head-index-size: 10px;
    --head-index-pad: 4px;
  }
}

/* 无毛玻璃能力 / 用户减少透明度：导航坞与吸顶页头退回实色 */
@supports not ((backdrop-filter: blur(1px)) or (-webkit-backdrop-filter: blur(1px))) {
  .app-dock,
  .app-ai-fab.is-active {
    background-color: var(--u-nav-bg-color);
    -webkit-backdrop-filter: none;
    backdrop-filter: none;
  }

  .app-page-head {
    background-color: rgba(var(--u-bg-color-top-rgb), var(--head-progress));
    background-image: none;
    -webkit-backdrop-filter: none;
    backdrop-filter: none;
  }
}

@media (prefers-reduced-transparency: reduce) {
  .app-dock,
  .app-ai-fab.is-active {
    background-color: var(--u-nav-bg-color);
    -webkit-backdrop-filter: none;
    backdrop-filter: none;
  }

  .app-page-head {
    background-color: rgba(var(--u-bg-color-top-rgb), var(--head-progress));
    background-image: none;
    -webkit-backdrop-filter: none;
    backdrop-filter: none;
  }
}
</style>
