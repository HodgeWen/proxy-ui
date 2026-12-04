import { inject } from 'vue'
import type { InjectionKey } from 'vue'

/** 嵌入页面上下文：子视图把页级操作投递到嵌入页头的唯一操作槽，而不是经典布局的 #page-actions */
export interface EmbeddedPageContext {
  /** Teleport 目标选择器（带 #） */
  actionsTarget: string
}

export const EMBEDDED_PAGE_KEY: InjectionKey<EmbeddedPageContext> = Symbol('embedded-page')

/** 经典布局页头操作槽 */
const CLASSIC_PAGE_ACTIONS = '#page-actions'

/** 页面级操作槽：嵌入 AI 右侧面板时投进嵌入页头，经典模式仍投递 #page-actions */
export function usePageActionsTarget(): string {
  return inject(EMBEDDED_PAGE_KEY, null)?.actionsTarget ?? CLASSIC_PAGE_ACTIONS
}
