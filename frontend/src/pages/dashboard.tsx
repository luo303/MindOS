import { useQuery } from '@tanstack/react-query'
import { lazy, Suspense } from 'react'
import { Link } from 'react-router'
import {
  BookOpen,
  MessageSquare,
  Brain,
  CheckSquare,
  Clock,
  Activity,
} from 'lucide-react'
import { fetchOverviewStats, fetchQASeries, fetchActivity, statsKeys } from '@/api/stats'
import { baseChartOption, chartColors } from '@/components/chart-config'
import { describeError } from '@/api/errors'
import { ErrorState } from '@/components/error-state'
import type { EChartsOption } from 'echarts'

// ECharts 体积较大且只有工作台用到：按需加载，首屏不为图表买单。
const Chart = lazy(() => import('@/components/chart').then((module) => ({ default: module.Chart })))

export function DashboardPage() {
  const { data: stats, isLoading, isFetching, error, refetch } = useQuery({
    queryKey: statsKeys.overview,
    queryFn: ({ signal }) => fetchOverviewStats(signal),
  })

  const { data: qaData } = useQuery({
    queryKey: statsKeys.qa(14),
    queryFn: ({ signal }) => fetchQASeries(14, signal),
  })

  const activityQuery = useQuery({
    queryKey: statsKeys.activity(20),
    queryFn: ({ signal }) => fetchActivity(20, signal),
  })
  const activityData = activityQuery.data

  // 质量卡的数据来自同一个 series，避免再开一条统计查询。
  const qaTotals = (qaData?.series ?? []).reduce(
    (totals, point) => ({
      answered: totals.answered + point.answered,
      refused: totals.refused + point.refused,
      ungrounded: totals.ungrounded + point.ungrounded,
    }),
    { answered: 0, refused: 0, ungrounded: 0 },
  )
  // failed / cancelled 不在 series 的三种裁决里，但计入 14 天总尝试数。
  // stats 在首屏加载期间还是 undefined，这里不能直接解引用。
  const total14d = stats?.qa.total_14d ?? 0
  const unfinished = Math.max(0, total14d - qaTotals.answered - qaTotals.refused - qaTotals.ungrounded)

  // 问答质量趋势图配置
  const qaChartOption: EChartsOption = {
    ...baseChartOption,
    grid: { top: 20 },
    tooltip: {
      trigger: 'axis',
      axisPointer: { type: 'shadow' },
    },
    legend: {
      data: ['已回答', '已拒答', '依据不足'],
      bottom: 0,
      textStyle: { fontSize: 12 },
    },
    xAxis: {
      type: 'category',
      data: qaData?.series.map((p) => p.date.slice(5)) ?? [],
      axisLine: { lineStyle: { color: '#ffffff14' } },
      axisLabel: { fontSize: 11 },
    },
    yAxis: {
      type: 'value',
      axisLine: { lineStyle: { color: '#ffffff14' } },
      splitLine: { lineStyle: { color: '#ffffff08' } },
      axisLabel: { fontSize: 11 },
    },
    series: [
      {
        name: '已回答',
        type: 'bar',
        stack: 'total',
        data: qaData?.series.map((p) => p.answered) ?? [],
        itemStyle: { color: chartColors.success },
      },
      {
        name: '已拒答',
        type: 'bar',
        stack: 'total',
        data: qaData?.series.map((p) => p.refused) ?? [],
        itemStyle: { color: chartColors.warning },
      },
      {
        name: '依据不足',
        type: 'bar',
        stack: 'total',
        data: qaData?.series.map((p) => p.ungrounded) ?? [],
        itemStyle: { color: chartColors.danger },
      },
    ],
  }

  return (
    <div className="page-enter flex h-full min-h-0 flex-col">
      {/* 头部 */}
      <div className="content-header">
        <h1 className="text-lg font-semibold">工作台</h1>
        <div className="flex-1" />
        <div className="text-xs text-tertiary">
          {new Date().toLocaleDateString('zh-CN', { month: 'long', day: 'numeric', weekday: 'long' })}
        </div>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto px-6 py-6 space-y-6">
        {isLoading ? (
          <DashboardSkeleton />
        ) : error ? (
          <ErrorState
            title="读取工作台数据失败"
            description={describeError(error)}
            onRetry={() => void refetch()}
            retrying={isFetching}
          />
        ) : stats ? (
          <>
            {/* KPI 卡片行 */}
            <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-4 gap-4">
              <KPICard
                title="知识库文档"
                value={stats.documents.total}
                subtitle={`${stats.documents.ready} 篇已就绪`}
                icon={BookOpen}
                link="/knowledge"
                trend={stats.documents.trend_14d}
              />
              <KPICard
                title="待办事项"
                value={stats.todos.open + stats.todos.in_progress}
                subtitle={`今日完成 ${stats.todos.done_today}`}
                icon={CheckSquare}
                link="/tasks"
              />
              <KPICard
                title="长期记忆"
                value={stats.memories.total}
                subtitle={`${stats.memories.pending_candidates} 条待确认`}
                icon={Brain}
                link="/memory"
              />
              <KPICard
                title="对话"
                value={stats.conversations.total}
                subtitle={`今日新增 ${stats.conversations.today}`}
                icon={MessageSquare}
                link="/chat"
              />
            </div>

            {/* 图表与活动流 */}
            <div className="grid grid-cols-1 lg:grid-cols-3 gap-6">
              {/* 问答质量图表 */}
              <div className="lg:col-span-2 card">
                <h3 className="mb-4 text-sm font-medium">回答质量趋势（近 14 天）</h3>
                <Suspense fallback={<div className="skeleton" style={{ height: 280 }} />}>
                  <Chart option={qaChartOption} height={280} />
                </Suspense>
              </div>

              {/* 质量指标 */}
              <div className="card space-y-4">
                <h3 className="text-sm font-medium">质量指标</h3>
                <div className="space-y-3">
                  <MetricRow
                    label="回答率"
                    value={`${(stats.qa.answered_ratio * 100).toFixed(1)}%`}
                    trend="positive"
                  />
                  <MetricRow
                    label="平均延迟"
                    value={formatLatency(stats.qa.avg_latency_ms)}
                    icon={Clock}
                  />
                  <MetricRow
                    label="近 14 天问答"
                    value={stats.qa.total_14d}
                    icon={Activity}
                  />
                </div>
                <div className="divider" />
                <div className="space-y-3">
                  <MetricRow label="已回答" value={qaTotals.answered} />
                  <MetricRow label="已拒答" value={qaTotals.refused} />
                  <MetricRow label="依据不足" value={qaTotals.ungrounded} />
                  <MetricRow label="未完成" value={unfinished} />
                </div>
              </div>
            </div>

            {/* 活动流 */}
            <div className="card">
              <h3 className="text-sm font-medium mb-4">最近活动</h3>
              {activityData && activityData.items.length > 0 ? (
                <div className="space-y-2">
                  {activityData.items.map((item, i) => (
                    <ActivityRow key={i} item={item} now={activityQuery.dataUpdatedAt} />
                  ))}
                </div>
              ) : (
                <div className="empty-state py-8">
                  <div className="empty-state-description">暂无活动记录</div>
                </div>
              )}
            </div>
          </>
        ) : null}
      </div>
    </div>
  )
}

function DashboardSkeleton() {
  return (
    <div className="space-y-6" aria-busy="true" aria-label="正在加载工作台">
      <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-4 gap-4">
        {[1, 2, 3, 4].map((i) => (
          <div key={i} className="skeleton h-32" />
        ))}
      </div>
      <div className="grid grid-cols-1 lg:grid-cols-3 gap-6">
        <div className="lg:col-span-2 skeleton h-64" />
        <div className="skeleton h-64" />
      </div>
    </div>
  )
}

/** 秒级以上的延迟用秒展示，避免六位数毫秒数看着吓人。 */
function formatLatency(ms: number): string {
  return ms >= 1000 ? `${(ms / 1000).toFixed(1)}s` : `${ms}ms`
}

function KPICard({
  title,
  value,
  subtitle,
  icon: Icon,
  link,
  trend,
}: {
  title: string
  value: number
  subtitle: string
  icon: React.ComponentType<{ size?: number }>
  link: string
  trend?: number[]
}) {
  return (
    <Link to={link} className="kpi-card card-hover stagger-item">
      <div className="flex items-start justify-between">
        <div className="kpi-label">{title}</div>
        <Icon size={16} />
      </div>
      <div className="kpi-value">{value}</div>
      <div className="text-xs text-tertiary">{subtitle}</div>
      {trend && trend.length > 0 && (
        <div className="flex items-end gap-0.5 h-8 mt-2">
          {trend.map((v, i) => (
            <div
              key={i}
              className="flex-1 bg-accent/30 rounded-sm"
              style={{ height: `${Math.max((v / Math.max(...trend)) * 100, 4)}%` }}
            />
          ))}
        </div>
      )}
    </Link>
  )
}

function MetricRow({
  label,
  value,
  trend,
  icon: Icon,
}: {
  label: string
  value: string | number
  trend?: 'positive' | 'negative'
  icon?: React.ComponentType<{ size?: number }>
}) {
  return (
    <div className="flex items-center justify-between">
      <div className="flex items-center gap-2 text-sm text-secondary">
        {Icon && <Icon size={14} />}
        <span>{label}</span>
      </div>
      <div className={`text-sm font-medium ${trend === 'positive' ? 'text-success' : trend === 'negative' ? 'text-danger' : ''}`}>
        {value}
      </div>
    </div>
  )
}

function ActivityRow({
  item,
  now,
}: {
  item: { type: string; title: string; at: string; link: string }
  /** 查询完成时间：把"现在"固定在一次渲染里，避免渲染过程调用 Date.now()。 */
  now: number
}) {
  const iconMap = {
    document_imported: BookOpen,
    memory_created: Brain,
    todo_completed: CheckSquare,
    conversation_started: MessageSquare,
  }
  const Icon = iconMap[item.type as keyof typeof iconMap] ?? Activity

  const timeAgo = (dateStr: string) => {
    const diff = now - new Date(dateStr).getTime()
    const minutes = Math.floor(diff / 60000)
    if (minutes < 1) return '刚刚'
    if (minutes < 60) return `${minutes} 分钟前`
    const hours = Math.floor(minutes / 60)
    if (hours < 24) return `${hours} 小时前`
    const days = Math.floor(hours / 24)
    return `${days} 天前`
  }

  return (
    <Link to={item.link} className="list-row -mx-4 rounded-md">
      <Icon size={16} />
      <div className="flex-1 min-w-0">
        <div className="text-sm truncate">{item.title}</div>
      </div>
      <div className="text-xs text-tertiary">{timeAgo(item.at)}</div>
    </Link>
  )
}
