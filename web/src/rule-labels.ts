/** 路由规则展示标签：规则列表的匹配条件与编辑弹窗的一句话预览共用的匹配方式短名 */
import { t } from './i18n'

export function matchMethodLabel(method: string): string {
  switch (method) {
    case 'exact':
      return t('精确')
    case 'suffix':
      return t('后缀')
    case 'keyword':
      return t('关键字')
    case 'regex':
      return t('正则')
    case 'cidr':
      return t('网段')
    default:
      return method
  }
}
