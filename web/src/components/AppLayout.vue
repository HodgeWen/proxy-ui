<!-- 应用布局：去掉传统侧栏与顶栏，整页即内容画布。
     导航收进底部居中的悬浮导航坞（品牌 / 页面 / AI·主题·退出），页面标题与副标题作为内容页头，
     各视图通过 Teleport 把页级操作投进 #page-actions。颜色/圆角/阴影全部走 --u-* 主题令牌。
     AI 模式用全屏工作台覆盖经典布局并隐藏 Dock，首次进入才挂载工作台、之后保持挂载以保留对话 -->
<script setup lang="ts">
import {
  AiChat,
  Download,
  Filter,
  FontColor,
  Logout,
  Monitor,
  Secured,
  Setting,
  Share,
  Upload,
} from '@veltra/icons/normal'
import { UScroll } from '@veltra/desktop'
import type { ScrollExposed, ScrollPosition } from '@veltra/desktop'
import type { Component } from 'vue'
import { computed, nextTick, onMounted, provide, shallowRef, useTemplateRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { RouteLocationRaw } from 'vue-router'

import AiWorkspace from './AiWorkspace.vue'
import ThemeDrawer from './ThemeDrawer.vue'
import { APP_NAVIGATE_KEY } from '../app-navigation'
import { confirmAction } from '../confirm-action'
import { useAuthStore } from '../stores/auth'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

// ---------- 页头标题与导航索引 ----------

const pageTitle = computed(() => route.meta.title)
const pageSubtitle = computed(() => route.meta.subtitle)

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

// ---------- 页头吸顶：滚过顶部留白后，页头贴顶并收起为紧凑标题 ----------

const scrollView = useTemplateRef<ScrollExposed>('scrollView')
const pageTopSpacer = useTemplateRef<HTMLElement>('pageTopSpacer')
const pageHead = useTemplateRef<HTMLElement>('pageHead')
const isStuck = shallowRef(false)

/** 页头自然位置的滚动阈值：页头上方的留白高度 */
let stuckLine = 0
/** 未贴顶时的页头高度：用于判断页面是否有足够的滚动余量 */
let expandedHeadHeight = 0
/** 迟滞区间：进入比阈值晚 4px，退出比阈值早 8px，避免贴顶收起高度时反复触发 */
const STUCK_ENTER_DELAY = 4
const STUCK_EXIT_DELAY = 8

function measureStuckLine(): void {
  stuckLine = pageTopSpacer.value?.offsetHeight ?? 0
  // 贴顶时量到的是收起高度，只在未贴顶时记录自然高度
  if (!isStuck.value) expandedHeadHeight = pageHead.value?.offsetHeight ?? expandedHeadHeight
}

/**
 * 收起页头会减少 scrollHeight：页面可滚动余量太小时，滚到底部 scrollTop 会被钳回阈值以下，
 * 导致「贴顶 → 收起 → 被钳回 → 不贴顶 → 展开」的循环。要求余量至少覆盖一次页头收起高度。
 * 贴顶时把页头已收起的高度加回来，始终按未收起的页面高度判断。
 */
function hasEnoughScrollRange(): boolean {
  const container = scrollView.value?.containerRef
  if (!container || !expandedHeadHeight) return true
  const collapsedHeight = pageHead.value?.offsetHeight ?? expandedHeadHeight
  const stableRange =
    container.scrollHeight - container.clientHeight + (isStuck.value ? expandedHeadHeight - collapsedHeight : 0)
  return stableRange >= expandedHeadHeight + 16
}

/** 用滚动位置而不是 IntersectionObserver 判定贴顶，页头几何变化不会反过来影响状态 */
function handleScroll(position: ScrollPosition): void {
  const y = position.y ?? 0
  if (isStuck.value) {
    if (y < stuckLine - STUCK_EXIT_DELAY || !hasEnoughScrollRange()) isStuck.value = false
  } else if (y > stuckLine + STUCK_ENTER_DELAY && hasEnoughScrollRange()) {
    isStuck.value = true
  }
}

function syncStuckState(): void {
  handleScroll({ y: scrollView.value?.containerRef?.scrollTop ?? 0 })
}

/** 视口 / 内容尺寸变化后重新量取留白高度（clamp 值随视口变化），再同步一次状态 */
function handleResize(): void {
  measureStuckLine()
  syncStuckState()
}

onMounted(() => {
  measureStuckLine()
  syncStuckState()
})

// 切换页面时重置贴顶状态并回到顶部，避免继承上一页的滚动位置
watch(
  () => route.fullPath,
  async () => {
    isStuck.value = false
    await nextTick()
    scrollView.value?.scrollTo({ y: 0 })
    measureStuckLine()
  },
)

// ---------- AI 模式与导航坞动作 ----------

const AI_MODE_STORAGE_KEY = 'proxy-ui-ai-mode'
/** AI 原生模式：经典布局之上铺满工作台，Dock 不再渲染；刷新按 localStorage 恢复 */
const aiMode = shallowRef(localStorage.getItem(AI_MODE_STORAGE_KEY) === '1')
/** 工作台首次进入才挂载，之后只用 v-show 切换，保住同一页面会话内的对话与工具卡片 */
const aiWorkspaceMounted = shallowRef(aiMode.value)
const themeVisible = shallowRef(false)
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

/** 跨页入口（含 AI 右侧面板里的嵌入页面）：AI 模式先切回经典，再导航到目标页 */
function appNavigate(to: RouteLocationRaw): void {
  if (aiMode.value) exitAiMode()
  void router.push(to)
}

provide(APP_NAVIGATE_KEY, appNavigate)

async function handleLogout(): Promise<void> {
  if (loggingOut.value) return
  const ok = await confirmAction('退出登录', '退出后需要重新输入账号密码才能回到面板。', false, '退出')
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
    <!-- overflow-anchor 关闭：贴顶切换会改变页头高度，避免滚动锚定反向改写 scrollTop 造成状态回环 -->
    <u-scroll
      v-show="!aiMode"
      ref="scrollView"
      tag="main"
      class="app-scroll"
      height="100%"
      :container-style="{ overflowAnchor: 'none' }"
      @scroll="handleScroll"
      @resize="handleResize"
    >
      <!-- 页头留在滚动内容里做成全宽 sticky：贴顶背景覆盖整个滚动视口，
           内部对齐容器再与下方内容共用 1560px 最大宽度和左右 clamp 内距 -->
      <div ref="pageTopSpacer" class="app-page-top" aria-hidden="true" />
      <header ref="pageHead" class="app-page-head" :class="{ 'is-stuck': isStuck }">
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
        <router-view />
      </div>
    </u-scroll>

    <!-- 底部导航坞：唯一的全局导航入口；不显示品牌 logo、内核状态、账号名与版本号。
         导航坞固定用浅色变体：亮色主题浅底，暗色主题取比内容区亮一档的深色面板 -->
    <nav v-if="!aiMode" class="app-dock" data-nav-variant="light" aria-label="主导航">
      <button
        v-for="item in menus"
        :key="item.path"
        class="app-dock-item"
        :class="{ 'is-active': isActivePath(item.path) }"
        type="button"
        :title="item.title"
        :aria-current="isActivePath(item.path) ? 'page' : undefined"
        @click="router.push(item.path)"
      >
        <component :is="item.icon" class="app-dock-item-icon" />
        <span class="app-dock-label">{{ item.title }}</span>
      </button>

      <span class="app-dock-sep" aria-hidden="true" />

      <button class="app-dock-tool" type="button" title="AI 模式" aria-label="进入 AI 工作台" @click="enterAiMode">
        <AiChat class="app-dock-tool-icon" />
      </button>
      <button class="app-dock-tool" type="button" title="主题" aria-label="打开主题设置" @click="themeVisible = true">
        <FontColor class="app-dock-tool-icon" />
      </button>
      <button
        class="app-dock-tool app-dock-tool--danger"
        type="button"
        title="退出登录"
        aria-label="退出登录"
        :disabled="loggingOut"
        @click="handleLogout"
      >
        <Logout class="app-dock-tool-icon" />
      </button>
    </nav>

    <AiWorkspace v-if="aiWorkspaceMounted" v-show="aiMode" @switch-classic="exitAiMode" />
    <ThemeDrawer v-model="themeVisible" />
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

/* ---------- 页头：滚动内容里的全宽 sticky 横幅，内部对齐容器与内容区同宽 ---------- */

.app-page-top {
  height: clamp(24px, 3.6vw, 44px);
}

.app-page-head {
  /* 顶栏专用毛玻璃：不复用内容区 --u-bg-filter，模糊更重、饱和度更高；
     表面用主题顶色的 68% 透明度，叠主色柔光，明暗主题都保留玻璃层次；
     分隔线、内高光与阴影仍走主题令牌，随 12 套明暗主题自动适配 */
  --app-head-filter: blur(30px) saturate(200%);
  --app-head-surface: rgba(var(--u-bg-color-top-rgb), 0.68);
  --app-head-overlay:
    radial-gradient(85% 180% at 100% 0%, rgba(var(--u-color-primary-rgb), 0.1), transparent 58%),
    linear-gradient(112deg, rgba(var(--u-color-primary-rgb), 0.08), transparent 50%);
  --app-head-hairline: rgba(var(--u-border-color-rgb), 0.5);
  --app-head-shadow:
    inset 0 1px 0 rgba(var(--u-text-color-white-rgb), 0.24),
    0 1px 0 rgba(var(--u-color-primary-rgb), 0.08),
    0 20px 48px -34px rgba(var(--u-text-color-title-rgb), 0.55);

  position: sticky;
  top: 0;
  z-index: 20;
  padding: clamp(8px, 1vw, 12px) 0 clamp(20px, 2.4vw, 28px);
  background-color: transparent;
  border-bottom: 1px solid transparent;
  transition:
    padding 0.22s ease,
    background-color 0.22s ease,
    border-color 0.22s ease,
    box-shadow 0.22s ease;
}

.app-page-head.is-stuck {
  padding: 10px 0;
  background-color: var(--app-head-surface);
  background-image: var(--app-head-overlay);
  background-repeat: no-repeat;
  border-bottom-color: var(--app-head-hairline);
  box-shadow: var(--app-head-shadow);
  -webkit-backdrop-filter: var(--app-head-filter);
  backdrop-filter: var(--app-head-filter);
}

/* 页头内容对齐层：与 .app-inner 共用 1560px 最大宽度和左右 clamp 内距 */
.app-page-head-inner {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 18px 28px;
  width: 100%;
  max-width: 1560px;
  margin: 0 auto;
  padding: 0 clamp(18px, 3vw, 44px);
  transition: gap 0.22s ease;
}

.app-page-head.is-stuck .app-page-head-inner {
  align-items: center;
  flex-wrap: nowrap;
  gap: 12px 20px;
}

.app-page-heading {
  display: flex;
  align-items: flex-start;
  gap: 18px;
  min-width: 0;
  transition: gap 0.22s ease;
}

.app-page-head.is-stuck .app-page-heading {
  align-items: center;
  flex: 1;
  gap: 10px;
}

.app-page-index {
  flex-shrink: 0;
  padding-top: 6px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12px;
  font-weight: 600;
  line-height: 1;
  letter-spacing: 0.22em;
  color: var(--u-color-primary);
  opacity: 0.78;
  transition: padding 0.22s ease, font-size 0.22s ease;
}

.app-page-head.is-stuck .app-page-index {
  padding-top: 0;
  font-size: 9px;
  letter-spacing: 0.16em;
}

.app-page-copy {
  min-width: 0;
}

.app-page-title {
  margin: 0;
  font-size: clamp(27px, 2.8vw, 38px);
  font-weight: 720;
  line-height: 1.08;
  letter-spacing: -0.035em;
  color: var(--u-text-color-title);
  transition: font-size 0.22s ease, letter-spacing 0.22s ease;
}

.app-page-head.is-stuck .app-page-title {
  font-size: 16px;
  line-height: 1.2;
  letter-spacing: -0.01em;
}

.app-page-subtitle {
  max-width: 760px;
  max-height: 48px;
  margin: 9px 0 0;
  overflow: hidden;
  font-size: var(--u-font-size-main-small);
  line-height: 1.6;
  color: var(--u-text-color-second);
  transition: max-height 0.22s ease, margin 0.22s ease, opacity 0.16s ease;
}

.app-page-head.is-stuck .app-page-subtitle {
  max-height: 0;
  margin-top: 0;
  opacity: 0;
}

.app-page-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  min-width: 0;
  max-width: 100%;
  padding-bottom: 2px;
  transition: padding 0.22s ease;
}

.app-page-head.is-stuck .app-page-actions {
  flex-shrink: 0;
  padding-bottom: 0;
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

.app-dock-item:focus-visible,
.app-dock-tool:focus-visible {
  outline: 2px solid var(--u-color-primary);
  outline-offset: 2px;
}

@media (prefers-reduced-motion: reduce) {
  .app-dock-item,
  .app-dock-tool,
  .app-page-head,
  .app-page-head-inner,
  .app-page-heading,
  .app-page-index,
  .app-page-title,
  .app-page-subtitle,
  .app-page-actions {
    transition: none;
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

  /* 窄屏贴顶时允许标题与操作分行，避免操作按钮把横幅撑出横向滚动 */
  .app-page-head.is-stuck .app-page-head-inner {
    flex-wrap: wrap;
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

  .app-dock::-webkit-scrollbar {
    display: none;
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

  .app-page-heading {
    gap: 12px;
  }

  .app-page-index {
    font-size: 10px;
    padding-top: 4px;
  }

  .app-page-head.is-stuck {
    padding: 8px 0;
  }

  .app-page-head.is-stuck .app-page-heading {
    gap: 8px;
  }

  .app-page-head.is-stuck .app-page-title {
    font-size: 15px;
  }
}

/* 无毛玻璃能力 / 用户减少透明度：导航坞与吸顶页头退回实色 */
@supports not ((backdrop-filter: blur(1px)) or (-webkit-backdrop-filter: blur(1px))) {
  .app-dock {
    background-color: var(--u-nav-bg-color);
    -webkit-backdrop-filter: none;
    backdrop-filter: none;
  }

  .app-page-head.is-stuck {
    background-color: var(--u-bg-color-top);
    background-image: none;
    -webkit-backdrop-filter: none;
    backdrop-filter: none;
  }
}

@media (prefers-reduced-transparency: reduce) {
  .app-dock {
    background-color: var(--u-nav-bg-color);
    -webkit-backdrop-filter: none;
    backdrop-filter: none;
  }

  .app-page-head.is-stuck {
    background-color: var(--u-bg-color-top);
    background-image: none;
    -webkit-backdrop-filter: none;
    backdrop-filter: none;
  }
}
</style>
