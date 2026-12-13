import { useQuery } from '@tanstack/react-query'
import { Database, FolderOpen, Layers, ListTree, RefreshCw } from 'lucide-react'

import { describeError } from '@/api/errors'
import { fetchSystemStatus, queryKeys } from '@/api/system'
import type { DependencyState, MigrationState, SystemStatus } from '@/api/types'
import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

import {
  SettingsLayout,
  SettingsLoadingPanel,
  SettingsPanel,
  SettingsRow,
  SettingsSection,
} from './settings-layout'

type Dot = 'ok' | 'warn' | 'danger' | 'muted'

const dependencyState: Record<DependencyState, { label: string; dot: Dot }> = {
  up: { label: '正常', dot: 'ok' },
  down: { label: '不可用', dot: 'danger' },
  missing: { label: '缺失', dot: 'warn' },
  unknown: { label: '未知', dot: 'muted' },
}

const migrationState: Record<MigrationState, { label: string; dot: Dot }> = {
  ok: { label: '已是最新', dot: 'ok' },
  behind: { label: '版本落后', dot: 'warn' },
  dirty: { label: '中断未恢复', dot: 'danger' },
  not_initialized: { label: '未初始化', dot: 'warn' },
  unknown: { label: '未知', dot: 'muted' },
}

const dotClass: Record<Dot, string> = {
  ok: 'bg-success',
  warn: 'bg-warning',
  danger: 'bg-danger',
  muted: 'bg-text-tertiary',
}

/** 状态点 + 文案：颜色只做辅助，含义始终由文字说明。 */
function StateLabel({ dot, label }: { dot: Dot; label: string }) {
  return (
    <span className="inline-flex items-center gap-1.5 text-xs text-secondary">
      <span className={cn('size-1.5 shrink-0 rounded-full', dotClass[dot])} aria-hidden="true" />
      {label}
    </span>
  )
}

/** 系统状态子页：只请求 /system/status，其他子页的数据互不牵连。 */
export function StatusPage() {
  const statusQuery = useQuery({
    queryKey: queryKeys.systemStatus,
    queryFn: ({ signal }) => fetchSystemStatus(signal),
  })

  return (
    <SettingsLayout>
      <SettingsSection
        id="settings-status"
        title="系统状态"
        description="服务依赖与数据库迁移的当前状态。"
        actions={
          <Button
            variant="ghost"
            size="sm"
            onClick={() => void statusQuery.refetch()}
            disabled={statusQuery.isFetching}
          >
            <RefreshCw className={statusQuery.isFetching ? 'spinner' : ''} aria-hidden="true" />
            刷新状态
          </Button>
        }
      >
        {statusQuery.isPending ? (
          <SettingsLoadingPanel rows={4} />
        ) : statusQuery.error ? (
          <ErrorState
            title="读取系统状态失败"
            description={describeError(statusQuery.error)}
            onRetry={() => void statusQuery.refetch()}
            retrying={statusQuery.isFetching}
          />
        ) : (
          <SystemStatusPanel status={statusQuery.data} />
        )}
      </SettingsSection>
    </SettingsLayout>
  )
}

function SystemStatusPanel({ status }: { status: SystemStatus }) {
  const migration = status.migration
  const dependencies = [
    { icon: <Database size={15} />, label: 'PostgreSQL', detail: status.postgres.detail, state: dependencyState[status.postgres.status] },
    { icon: <Layers size={15} />, label: 'pgvector 扩展', detail: status.pgvector.detail, state: dependencyState[status.pgvector.status] },
    // 原文都在这一个 bucket 里，它坏了上传与重索引都会失败
    { icon: <FolderOpen size={15} />, label: '对象存储 MinIO', detail: status.storage.detail, state: dependencyState[status.storage.status] },
  ]

  return (
    <SettingsPanel>
      <div className="divide-y divide-border">
        {dependencies.map((dependency) => (
          <SettingsRow
            key={dependency.label}
            icon={dependency.icon}
            title={dependency.label}
            subtitle={dependency.detail}
            trailing={<StateLabel dot={dependency.state.dot} label={dependency.state.label} />}
          />
        ))}
        <SettingsRow
          icon={<ListTree size={15} />}
          title="数据库迁移"
          subtitle={`当前版本 ${migration.current_version} / 代码最新 ${migration.latest_version}${migration.detail ? ` · ${migration.detail}` : ''}`}
          trailing={<StateLabel dot={migrationState[migration.state].dot} label={migrationState[migration.state].label} />}
        />
      </div>
      <div className="border-t border-border bg-surface-hover/40 px-4 py-2 text-[11px] text-tertiary">
        服务版本 {status.version}
      </div>
    </SettingsPanel>
  )
}
