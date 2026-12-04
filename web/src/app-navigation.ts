import { inject } from 'vue'
import type { InjectionKey } from 'vue'
import { useRouter } from 'vue-router'
import type { RouteLocationRaw } from 'vue-router'

/** 应用级页面跳转：AI 模式下先切回经典布局再导航，经典模式等价 router.push */
export type AppNavigate = (to: RouteLocationRaw) => void

export const APP_NAVIGATE_KEY: InjectionKey<AppNavigate> = Symbol('app-navigate')

/** 页面内跨页入口统一走这里，保证嵌入 AI 面板时点击后回到经典布局的目标页 */
export function useAppNavigate(): AppNavigate {
  const injected = inject(APP_NAVIGATE_KEY, null)
  const router = useRouter()
  return injected ?? ((to) => void router.push(to))
}
