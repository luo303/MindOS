import { useMutation, useQuery } from '@tanstack/react-query'
import {
  Database,
  FolderOpen,
  Layers,
  ListTree,
  PlugZap,
  Plus,
  RefreshCw,
  Sparkles,
} from 'lucide-react'
import { useState } from 'react'

import { describeError } from '@/api/errors'
import { fetchSettings, fetchSystemStatus, queryKeys, testEmbedding } from '@/api/system'
import type {
  DependencyState,
  MigrationState,
  ModelSettings,
  SettingsView,
  SystemStatus,
} from '@/api/types'
import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { useToast } from '@/lib/toast'
import { cn } from '@/lib/utils'

import { ChatModelsCard } from '@/pages/settings/chat-models'
import { MCPConnectionsCard } from '@/pages/settings/mcp-connections'
import {
  SettingsField,
  SettingsFieldGroup,
  SettingsLayout,
  SettingsPanel,
  SettingsRow,
  SettingsSection,
} from '@/pages/settings/settings-layout'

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

/**
 * 设置页：真实读取 /system/status 与 /settings。
 *
 * 两个请求分开管理而不是合成一个：一个挂了不该让另一半也空白，
 * 页面上也能明确指出是哪一块读不到。
 */
export function SettingsPage() {
  const statusQuery = useQuery({
    queryKey: queryKeys.systemStatus,
    queryFn: ({ signal }) => fetchSystemStatus(signal),
  })
  const settingsQuery = useQuery({
    queryKey: queryKeys.settings,
    queryFn: ({ signal }) => fetchSettings(signal),
  })

  const retry = () => {
    void statusQuery.refetch()
    void settingsQuery.refetch()
  }
  const retrying = statusQuery.isFetching || settingsQuery.isFetching
  // 新建弹框的开关放在页面这一层：「添加」按钮在区块标题上，而表单在卡片里。
  const [modelDialogOpen, setModelDialogOpen] = useState(false)
  const [mcpDialogOpen, setMcpDialogOpen] = useState(false)

  return (
    <div className="flex h-full min-h-0 flex-col">
      <header className="flex h-12 shrink-0 items-center gap-3 border-b border-border px-4">
        <h1 className="text-sm font-semibold text-primary">设置</h1>
        <span className="text-tertiary">/</span>
        <p className="min-w-0 truncate text-xs text-tertiary">模型、外部工具与部署状态</p>
        <div className="flex-1" />
        <Button variant="ghost" size="sm" onClick={retry} disabled={retrying}>
          <RefreshCw className={retrying ? 'spinner' : ''} aria-hidden="true" />
          刷新状态
        </Button>
      </header>

      <SettingsLayout>
        <SettingsSection id="settings-models" title="对话模型" description="Lore 回答问题时使用的模型。改动立即生效。"
          actions={<Button size="sm" variant="ghost" className="text-secondary" onClick={() => setModelDialogOpen(true)}><Plus aria-hidden="true" />添加模型</Button>}>
          <ChatModelsCard dialogOpen={modelDialogOpen} onDialogOpenChange={setModelDialogOpen} />
        </SettingsSection>

        <SettingsSection id="settings-mcp" title="MCP 连接" description="接入外部工具。写入类操作仍需逐次审批。"
          actions={<Button size="sm" variant="ghost" className="text-secondary" onClick={() => setMcpDialogOpen(true)}><Plus aria-hidden="true" />添加连接</Button>}>
          <MCPConnectionsCard dialogOpen={mcpDialogOpen} onDialogOpenChange={setMcpDialogOpen} />
        </SettingsSection>

        <SettingsSection id="settings-status" title="系统状态" description="服务依赖与数据库迁移的当前状态。">
          {statusQuery.isPending ? (
            <LoadingPanel rows={4} />
          ) : statusQuery.error ? (
            <ErrorState
              title="读取系统状态失败"
              description={describeError(statusQuery.error)}
              onRetry={retry}
              retrying={retrying}
            />
          ) : (
            <SystemStatusPanel status={statusQuery.data} />
          )}
        </SettingsSection>

        <SettingsSection id="settings-runtime" title="运行配置" description="来自 backend/.env 的只读配置，修改后需重启服务。">
          {settingsQuery.isPending ? (
            <LoadingPanel rows={6} />
          ) : settingsQuery.error ? (
            <ErrorState
              title="读取配置失败"
              description={describeError(settingsQuery.error)}
              onRetry={retry}
              retrying={retrying}
            />
          ) : (
            <RuntimeSettingsPanel settings={settingsQuery.data} />
          )}
        </SettingsSection>
      </SettingsLayout>
    </div>
  )
}

function LoadingPanel({ rows }: { rows: number }) {
  return (
    <SettingsPanel aria-busy aria-label="正在加载">
      <p className="sr-only">正在加载</p>
      <div className="space-y-3 p-4">
        {Array.from({ length: rows }, (_, index) => (
          <div key={index} className="flex items-center justify-between gap-4">
            <Skeleton className="h-3.5 w-32" />
            <Skeleton className="h-3.5 w-20" />
          </div>
        ))}
      </div>
    </SettingsPanel>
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

function RuntimeSettingsPanel({ settings }: { settings: SettingsView }) {
  const { agent } = settings
  return (
    <SettingsPanel>
      <div className="divide-y divide-border">
        <SettingsFieldGroup title="服务">
          <SettingsField label="运行环境" value={settings.app.env} />
          <SettingsField label="监听地址" value={settings.app.http_addr} mono />
          <SettingsField label="日志" value={`${settings.log.level} · ${settings.log.format}`} />
        </SettingsFieldGroup>
        <SettingsFieldGroup title="存储">
          <SettingsField
            label="数据库连接"
            value={`${settings.db.user}@${settings.db.host}:${settings.db.port}/${settings.db.name}`}
            mono
          />
          <SettingsField label="Redis" value={settings.redis.addr ? `${settings.redis.addr} / ${settings.redis.db}` : '未配置'} mono />
          <SettingsField label="对象存储" value={`${settings.storage.endpoint} / ${settings.storage.bucket}`} mono />
          <SettingsField label="单次导入上限" value={`${(settings.storage.max_upload_bytes / 1024 / 1024).toFixed(0)} MiB`} />
        </SettingsFieldGroup>
        <SettingsFieldGroup title="Agent">
          <SettingsField label="模型轮次上限" value={agent.max_steps.toLocaleString('zh-CN')} />
          <SettingsField label="工具调用上限" value={agent.max_tool_calls.toLocaleString('zh-CN')} />
          <SettingsField label="默认上下文窗口" value={`${agent.context_window.toLocaleString('zh-CN')} tokens`} />
          <SettingsField label="输出预留" value={`${agent.output_reserve.toLocaleString('zh-CN')} tokens`} />
          <SettingsField label="估算余量" value={`${agent.context_margin.toLocaleString('zh-CN')} tokens`} />
        </SettingsFieldGroup>
        <EmbeddingRow model={settings.embedding} />
      </div>
    </SettingsPanel>
  )
}

function EmbeddingRow({ model }: { model: ModelSettings }) {
  const notify = useToast()
  // 连通性测试：真发一条短文本给模型。配了不等于能用——Key 过期、
  // 模型名拼错、代理没放行，都只有发一次请求才知道。
  const probe = useMutation({ mutationFn: testEmbedding })
  const configured = model.api_key_configured

  return (
    <SettingsRow
      icon={<Sparkles size={15} />}
      title="向量模型 Embedding"
      subtitle={`${model.model || '未配置模型'} · ${configured ? model.api_key_masked : '未配置'}`}
      trailing={
        <Button
          variant="outline"
          size="sm"
          onClick={() =>
            probe.mutate(undefined, {
              onSuccess: (result) => notify(`向量模型连通 · ${result.model} · ${result.dimensions} 维 · ${result.latency_ms} ms`),
              onError: (error) => notify(`向量模型测试失败：${describeError(error)}`, 'error'),
            })
          }
          disabled={!configured || probe.isPending}
        >
          {probe.isPending ? <RefreshCw className="spinner" aria-hidden="true" /> : <PlugZap aria-hidden="true" />}
          {probe.isPending ? '测试中' : '测试向量模型'}
        </Button>
      }
    />
  )
}
