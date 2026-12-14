import { useMutation, useQuery } from '@tanstack/react-query'
import { PlugZap, RefreshCw, Sparkles } from 'lucide-react'

import { describeError } from '@/api/errors'
import { fetchSettings, queryKeys, testEmbedding } from '@/api/system'
import type { ModelSettings, SettingsView } from '@/api/types'
import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import { useToast } from '@/lib/toast'

import {
  SettingsField,
  SettingsFieldGroup,
  SettingsLayout,
  SettingsLoadingPanel,
  SettingsPanel,
  SettingsRow,
  SettingsSection,
} from './settings-layout'

/** 运行配置子页：只请求只读的 /settings，其他子页的数据互不牵连。 */
export function RuntimePage() {
  const settingsQuery = useQuery({
    queryKey: queryKeys.settings,
    queryFn: ({ signal }) => fetchSettings(signal),
  })

  return (
    <SettingsLayout>
      <SettingsSection
        id="settings-runtime"
        title="运行配置"
        description="来自 backend/.env 的只读配置，修改后需重启服务。"
      >
        {settingsQuery.isPending ? (
          <SettingsLoadingPanel rows={6} />
        ) : settingsQuery.error ? (
          <ErrorState
            title="读取配置失败"
            description={describeError(settingsQuery.error)}
            onRetry={() => void settingsQuery.refetch()}
            retrying={settingsQuery.isFetching}
          />
        ) : (
          <RuntimeSettingsPanel settings={settingsQuery.data} />
        )}
      </SettingsSection>
    </SettingsLayout>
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
