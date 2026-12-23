// 主题基建：13 套预设自带明暗系列，选中即直接 loadTheme，切换动画由库的 View Transitions 涟漪提供。
// 只持久化「所选预设」一项；别处不要再调 loadTheme——同一轮里第二次 loadTheme 会开第二个
// 过渡并捕捉到已切换的快照，涟漪就看不见了。
import {
  cinemaScopeTheme,
  currentTheme,
  darkTheme,
  dopaminePopTheme,
  editorialBroadsheetTheme,
  frostedAcrylicTheme,
  futureSciFiTheme,
  inkWashTheme,
  lightTheme,
  loadTheme,
  midnightVinylTheme,
  milkySoftTheme,
  noirAtelierTheme,
  techToyTheme,
  warmPaperTheme,
} from '@veltra/styles/theme'
import type { ThemeSeries, UITheme } from '@veltra/styles/theme'
import { ref } from 'vue'

import { t } from './i18n'

/** 13 预设 id → 主题对象（id 即 @veltra/styles/theme 的导出名），浅色 7 套在前、深色 6 套在后 */
const presets = {
  lightTheme,
  warmPaperTheme,
  milkySoftTheme,
  dopaminePopTheme,
  inkWashTheme,
  frostedAcrylicTheme,
  editorialBroadsheetTheme,
  darkTheme,
  cinemaScopeTheme,
  techToyTheme,
  futureSciFiTheme,
  midnightVinylTheme,
  noirAtelierTheme,
} as const satisfies Record<string, UITheme>

export type PresetId = keyof typeof presets

/** 预设 id → 展示名（中文源文案即翻译 key） */
const presetLabels: Record<PresetId, string> = {
  lightTheme: '默认浅色',
  warmPaperTheme: '午后暖纸',
  milkySoftTheme: '柔雾奶油',
  dopaminePopTheme: '热烈多巴胺',
  inkWashTheme: '新中式水墨',
  frostedAcrylicTheme: '磨砂亚克力',
  editorialBroadsheetTheme: '大报社论',
  darkTheme: '默认深色',
  cinemaScopeTheme: '宽幕夜映',
  techToyTheme: '潮流机玩',
  futureSciFiTheme: '未来科幻',
  midnightVinylTheme: '深夜爵士',
  noirAtelierTheme: '暗室极简',
}

/** 预设选项：展示名、系列与主题实例（缩略预览按预设令牌取色） */
export interface PresetOption {
  id: PresetId
  label: string
  series: ThemeSeries
  themeObject: UITheme
}

/** 取当前语言的预设选项；调用方放在 computed 中即可随语言切换更新 */
export function getPresetOptions(): PresetOption[] {
  return (Object.keys(presets) as PresetId[]).map((id) => ({
    id,
    label: t(presetLabels[id]),
    series: presets[id].series,
    themeObject: presets[id],
  }))
}

const STORAGE_KEY = 'proxy-ui-theme'

interface PersistedTheme {
  preset: PresetId
}

// 模块级共享状态：useTheme 在多处调用返回同一份
const presetId = ref<PresetId>('lightTheme')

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
  const value: PersistedTheme = { preset: presetId.value }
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
  loadTheme(presets[presetId.value], false)
}

/** 选中预设：即时热切换（涟漪过渡）并持久化 */
export function setPreset(id: PresetId): void {
  presetId.value = id
  persist()
  applyTheme()
}

/** 主题状态 composable：当前预设 id */
export function useTheme() {
  return { presetId }
}
