import { useEffect, useRef } from 'react'
import * as echarts from 'echarts/core'
import { BarChart, LineChart, PieChart } from 'echarts/charts'
import {
  GridComponent,
  TooltipComponent,
  LegendComponent,
} from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import type { EChartsOption } from 'echarts'

// 注册需要的组件
echarts.use([
  BarChart,
  LineChart,
  PieChart,
  GridComponent,
  TooltipComponent,
  LegendComponent,
  CanvasRenderer,
])

type ChartProps = {
  option: EChartsOption
  height?: number
  className?: string
}

export function Chart({ option, height = 300, className = '' }: ChartProps) {
  const chartRef = useRef<HTMLDivElement>(null)
  const chartInstance = useRef<echarts.ECharts | null>(null)

  useEffect(() => {
    if (!chartRef.current) return

    // 初始化图表
    chartInstance.current = echarts.init(chartRef.current, undefined, {
      renderer: 'canvas',
    })

    // 响应式
    const handleResize = () => {
      chartInstance.current?.resize()
    }
    window.addEventListener('resize', handleResize)

    return () => {
      window.removeEventListener('resize', handleResize)
      chartInstance.current?.dispose()
    }
  }, [])

  useEffect(() => {
    if (!chartInstance.current) return

    // 读取 CSS 变量作为主题
    const style = getComputedStyle(document.documentElement)
    const textPrimary = style.getPropertyValue('--text-primary').trim() || '#f7f8f8'
    const border = style.getPropertyValue('--border').trim() || '#ffffff0f'

    const themedOption: EChartsOption = {
      ...option,
      textStyle: {
        color: textPrimary,
        fontFamily: 'inherit',
      },
      grid: {
        left: 40,
        right: 20,
        top: 40,
        bottom: 40,
        containLabel: true,
        ...(option.grid as object),
      },
      tooltip: {
        backgroundColor: style.getPropertyValue('--surface').trim() || '#0f1011',
        borderColor: border,
        textStyle: {
          color: textPrimary,
          fontSize: 12,
        },
        ...(option.tooltip as object),
      },
    }

    chartInstance.current.setOption(themedOption, true)
  }, [option])

  return <div ref={chartRef} className={className} style={{ height, width: '100%' }} />
}
