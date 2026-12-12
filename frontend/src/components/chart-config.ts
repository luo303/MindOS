import type { EChartsOption } from 'echarts'

/** 图表配色：与 index.css 中的设计令牌保持一致。 */
export const chartColors = {
  primary: '#5e6ad2',
  success: '#4cb782',
  warning: '#f2c94c',
  danger: '#eb5757',
  info: '#5e6ad2',
  neutral: '#8a8f98',
}

/** 所有图表共用的动画约定。 */
export const baseChartOption: Partial<EChartsOption> = {
  animationDuration: 600,
  animationEasing: 'cubicOut',
}
