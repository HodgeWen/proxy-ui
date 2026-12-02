// 主题基建：12 套预设自带明暗系列，选中即直接 loadTheme，切换动画由库的 View Transitions 涟漪提供。
// 只持久化「所选预设 + 侧栏深浅」两项；别处不要再调 loadTheme——同一轮里第二次 loadTheme 会开第二个
// 过渡并捕捉到已切换的快照，涟漪就看不见了。
import {
  auroraTheme,
  celadonTheme,
  currentTheme,
  darkTheme,
  gildedTheme,
  guochaoTheme,
  irisTheme,
  lightTheme,
  loadTheme,
  metalTheme,
  midnightTheme,
  neonTheme,
  newspaperTheme,
  wildTheme,
} from '@veltra/styles/theme'
import type { ThemeSeries, UITheme } from '@veltra/styles/theme'
import { ref } from 'vue'

/** 侧栏容器变体：只改 data-nav-variant，不重建主题 */
export type NavVariant = 'light' | 'dark'

/** 12 预设 id → 主题对象（id 即 @veltra/styles/theme 的导出名），浅色 6 套在前、深色 6 套在后 */
const presets = {
  lightTheme,
  irisTheme,
  celadonTheme,
  guochaoTheme,
  wildTheme,
  newspaperTheme,
  darkTheme,
  auroraTheme,
  midnightTheme,
  neonTheme,
  gildedTheme,
  metalTheme,
} as const satisfies Record<string, UITheme>

export type PresetId = keyof typeof presets

/** 预设 id → 展示名 */
const presetLabels: Record<PresetId, string> = {
  lightTheme: '经典浅色',
  irisTheme: '鸢尾',
  celadonTheme: '青瓷',
  guochaoTheme: '国潮',
  wildTheme: '旷野',
  newspaperTheme: '报纸',
  darkTheme: '经典暗色',
  auroraTheme: '极光',
  midnightTheme: '午夜',
  neonTheme: '霓虹',
  gildedTheme: '鎏金',
  metalTheme: '金属',
}

/** 预设选项：展示名、系列与主题实例（缩略预览要按侧栏变体取色） */
export interface PresetOption {
  id: PresetId
  label: string
  series: ThemeSeries
  themeObject: UITheme
}

export const presetOptions: PresetOption[] = (Object.keys(presets) as PresetId[]).map((id) => ({
  id,
  label: presetLabels[id],
  series: presets[id].series,
  themeObject: presets[id],
}))

const STORAGE_KEY = 'proxy-ui-theme'

interface PersistedTheme {
  preset: PresetId
  nav: NavVariant
}

// 模块级共享状态：useTheme 在多处调用返回同一份
const presetId = ref<PresetId>('lightTheme')
const navVariant = ref<NavVariant>('light')

function readPersisted(): Partial<PersistedTheme> {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    const saved = JSON.parse(raw ?? '{}')
    return typeof saved === 'object' && saved !== null ? saved : {}
  } catch {
    return {} // 值损坏时回落默认
  }
}

function persist(): void {
  const value: PersistedTheme = { preset: presetId.value, nav: navVariant.value }
  localStorage.setItem(STORAGE_KEY, JSON.stringify(value))
}

/** 应用当前预设（目标已是当前主题时跳过，避免重复播放过渡动画） */
function applyTheme(): void {
  const theme = presets[presetId.value]
  if (currentTheme.value === theme) return
  loadTheme(theme)
}

/** 入口（main.ts）mount 前调用：恢复持久化并加载主题，首帧即正确主题（不闪白、不播过渡） */
export function initTheme(): void {
  const saved = readPersisted()
  if (typeof saved.preset === 'string' && Object.hasOwn(presets, saved.preset)) {
    presetId.value = saved.preset as PresetId
  }
  if (saved.nav === 'light' || saved.nav === 'dark') {
    navVariant.value = saved.nav
  }
  loadTheme(presets[presetId.value], false)
}

/** 选中预设：即时热切换（涟漪过渡）并持久化 */
export function setPreset(id: PresetId): void {
  presetId.value = id
  persist()
  applyTheme()
}

/** 切换侧栏深浅：容器级变体，即时生效并持久化 */
export function setNavVariant(next: NavVariant): void {
  navVariant.value = next
  persist()
}

/** 主题状态 composable：当前预设 id 与侧栏变体 */
export function useTheme() {
  return { presetId, navVariant }
}
