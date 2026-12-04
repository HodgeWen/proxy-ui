// Chart.js 按需注册：只引入仪表盘用到的柱状/折线控制器与基础元素，避免整包体积。
import {
  BarController,
  BarElement,
  CategoryScale,
  Chart,
  Filler,
  Legend,
  LineController,
  LineElement,
  LinearScale,
  PointElement,
  Tooltip,
} from 'chart.js'

Chart.register(
  BarController,
  BarElement,
  LineController,
  LineElement,
  PointElement,
  CategoryScale,
  LinearScale,
  Filler,
  Tooltip,
  Legend,
)

export { Chart }
export type { ChartConfiguration, ChartData, ChartOptions, ChartDataset, TooltipItem } from 'chart.js'
