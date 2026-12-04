// 图表主题：从当前 UI 主题的 CSS 变量取色，主题切换后等一帧再读，保证图表与页面配色一致。
import { currentTheme } from '@veltra/styles/theme'
import { nextTick, shallowRef, watch } from 'vue'

export interface ChartColor {
  solid: string
  rgb: string
}

export interface ChartPalette {
  text: string
  second: string
  title: string
  grid: string
  border: string
  surface: string
  tooltipBg: string
  tooltipText: string
  up: ChartColor
  down: ChartColor
  series: ChartColor[]
}

function readVar(styles: CSSStyleDeclaration, name: string, fallback: string): string {
  return styles.getPropertyValue(name).trim() || fallback
}

function readColor(styles: CSSStyleDeclaration, solidName: string, rgbName: string, solid: string, rgb: string): ChartColor {
  return {
    solid: readVar(styles, solidName, solid),
    rgb: readVar(styles, rgbName, rgb),
  }
}

function readChartPalette(): ChartPalette {
  if (typeof document === 'undefined') {
    return fallbackPalette
  }
  const styles = getComputedStyle(document.documentElement)
  const primary = readColor(styles, '--u-color-primary', '--u-color-primary-rgb', '#4f7cff', '79, 124, 255')
  const success = readColor(styles, '--u-color-success', '--u-color-success-rgb', '#16a34a', '22, 163, 74')
  const warning = readColor(styles, '--u-color-warning', '--u-color-warning-rgb', '#d97706', '217, 119, 6')
  const danger = readColor(styles, '--u-color-danger', '--u-color-danger-rgb', '#dc2626', '220, 38, 38')
  const info = readColor(styles, '--u-color-info', '--u-color-info-rgb', '#0ea5e9', '14, 165, 233')
  const borderRgb = readVar(styles, '--u-border-color-rgb', '120, 130, 150')
  const text = readVar(styles, '--u-text-color-main', '#334155')
  const second = readVar(styles, '--u-text-color-second', '#64748b')
  const title = readVar(styles, '--u-text-color-title', '#0f172a')
  const surface = readVar(styles, '--u-bg-color-middle', '#f8fafc')
  return {
    text,
    second,
    title,
    grid: `rgba(${borderRgb}, 0.45)`,
    border: `rgba(${borderRgb}, 0.7)`,
    surface,
    tooltipBg: readVar(styles, '--u-bg-color-top', surface),
    tooltipText: text,
    up: primary,
    down: success,
    series: [
      primary,
      success,
      warning,
      danger,
      info,
      { solid: '#8b5cf6', rgb: '139, 92, 246' },
      { solid: '#14b8a6', rgb: '20, 184, 166' },
      { solid: '#f472b6', rgb: '244, 114, 182' },
    ],
  }
}

const fallbackPalette: ChartPalette = {
  text: '#334155',
  second: '#64748b',
  title: '#0f172a',
  grid: 'rgba(120, 130, 150, 0.45)',
  border: 'rgba(120, 130, 150, 0.7)',
  surface: '#f8fafc',
  tooltipBg: '#ffffff',
  tooltipText: '#334155',
  up: { solid: '#4f7cff', rgb: '79, 124, 255' },
  down: { solid: '#16a34a', rgb: '22, 163, 74' },
  series: [
    { solid: '#4f7cff', rgb: '79, 124, 255' },
    { solid: '#16a34a', rgb: '22, 163, 74' },
    { solid: '#d97706', rgb: '217, 119, 6' },
    { solid: '#dc2626', rgb: '220, 38, 38' },
    { solid: '#0ea5e9', rgb: '14, 165, 233' },
    { solid: '#8b5cf6', rgb: '139, 92, 246' },
    { solid: '#14b8a6', rgb: '20, 184, 166' },
    { solid: '#f472b6', rgb: '244, 114, 182' },
  ],
}

const palette = shallowRef<ChartPalette>(readChartPalette())

// 主题切换时 currentTheme 先变、CSS 变量后写入；等一帧再读，避免图表取到上一套颜色。
watch(currentTheme, async () => {
  await nextTick()
  palette.value = readChartPalette()
})

/** 取当前图表调色板（模块级共享，主题切换后自动更新）。 */
export function useChartPalette() {
  return palette
}

/** 给主题色加透明度（CSS 变量只提供 RGB 三元组时用）。 */
export function withAlpha(color: ChartColor, alpha: number): string {
  return `rgba(${color.rgb}, ${alpha})`
}
