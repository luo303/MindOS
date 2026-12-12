import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Brain, Plus, Search } from 'lucide-react'
import { useState } from 'react'
import { useSearchParams } from 'react-router'

import { describeError } from '@/api/errors'
import { fetchMemoryCandidates, fetchMemoryProfile, fetchMemorySettings, fetchPreferences, memoryKeys, updateMemorySettings, type MemorySettings } from '@/api/memory'
import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { useToast } from '@/lib/toast'

import { MemoryCandidateCard } from './memory/candidate-card'
import { MemoryEditor } from './memory/memory-editor'
import { PreferenceCard } from './memory/preference-card'
import { categoryLabel, memoryCategories, preferenceValueLabel } from './memory/preferences'
import { MemoryProfileSummary } from './memory/profile-summary'

const modes = [{ value: 'auto', label: '自动记忆' }, { value: 'suggest', label: '仅建议' }, { value: 'off', label: '关闭记忆' }]
const tabs = [{ value: 'profile', label: '个人画像' }, { value: 'all', label: '全部记忆' }, { value: 'pending', label: '待确认' }] as const

export function MemoryPage() {
  const client = useQueryClient()
  const notify = useToast()
  const [params, setParams] = useSearchParams()
  const tabParam = params.get('tab')
  const tab = tabs.some((entry) => entry.value === tabParam) ? (tabParam as (typeof tabs)[number]['value']) : 'profile'
  const setTab = (value: (typeof tabs)[number]['value']) => {
    const next = new URLSearchParams(params)
    next.set('tab', value)
    setParams(next, { replace: true })
  }
  const [search, setSearch] = useState('')
  const [category, setCategory] = useState('all')
  const [creating, setCreating] = useState(false)
  const saved = useQuery({ queryKey: memoryKeys.preferences, queryFn: ({ signal }) => fetchPreferences(signal), refetchInterval: 5_000 })
  const profile = useQuery({ queryKey: memoryKeys.profile, queryFn: ({ signal }) => fetchMemoryProfile(signal), enabled: tab === 'profile', refetchInterval: 5_000 })
  const candidates = useQuery({ queryKey: memoryKeys.candidates, queryFn: ({ signal }) => fetchMemoryCandidates(signal), refetchInterval: 5_000 })
  const settings = useQuery({ queryKey: memoryKeys.settings(), queryFn: ({ signal }) => fetchMemorySettings(signal) })
  const mode = useMutation({
    mutationFn: (value: string) => updateMemorySettings({ mode: value as MemorySettings['mode'] }),
    onSuccess: () => client.invalidateQueries({ queryKey: ['memory-settings'] }),
  })
  const handleModeChange = (value: string) => mode.mutate(value, {
    onSuccess: () => notify('记忆模式已更新'),
    onError: (error) => notify(`更新记忆模式失败：${describeError(error)}`, 'error'),
  })
  const entries = saved.data ?? []
  const active = entries.filter((item) => item.status === 'active' && (!item.expires_at || Date.parse(item.expires_at) > saved.dataUpdatedAt))
  const filtered = entries.filter((item) => (category === 'all' || item.category === category) && `${preferenceValueLabel(item.key, item.value)} ${item.scope} ${categoryLabel(item.category)}`.toLowerCase().includes(search.trim().toLowerCase()))
  const pendingCount = candidates.data?.length ?? 0

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex h-12 shrink-0 items-center gap-3 border-b border-border px-4">
        <h1 className="text-sm font-semibold text-primary">记忆</h1>
        <span className="text-[11px] tabular-nums text-tertiary">{active.length} 条有效</span>
        <div className="flex-1" />
        <div className="flex items-center gap-2">
          {settings.isPending ? <Skeleton className="h-7 w-28" /> : settings.isError ? (
            <Button variant="outline" size="sm" onClick={() => void settings.refetch()}>重试读取模式</Button>
          ) : (
            <Select ariaLabel="记忆模式" options={modes} value={settings.data.mode} onChange={handleModeChange} disabled={mode.isPending} />
          )}
          <Button size="sm" onClick={() => setCreating(true)}>
            <Plus aria-hidden="true" />
            新增记忆
          </Button>
        </div>
      </div>

      {/* 标签 */}
      <div className="flex shrink-0 items-center gap-1 border-b border-border px-3">
        {tabs.map((entry) => (
          <button
            key={entry.value}
            type="button"
            className={
              'relative px-2.5 py-2 text-xs transition-colors ' +
              (tab === entry.value ? 'font-medium text-primary' : 'text-secondary hover:text-primary')
            }
            onClick={() => setTab(entry.value)}
          >
            {entry.label}
            {entry.value === 'pending' && pendingCount > 0 ? (
              <span className="ml-1 rounded bg-warning/15 px-1 text-[10px] tabular-nums text-warning">{pendingCount}</span>
            ) : null}
            {tab === entry.value ? (
              <span className="absolute inset-x-2 -bottom-px h-0.5 rounded-full bg-accent" aria-hidden="true" />
            ) : null}
          </button>
        ))}
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto w-full max-w-4xl space-y-4 p-4">
          {/* 概览卡 */}
          <section className="flex flex-wrap items-center gap-4 rounded-lg border border-border bg-surface p-4">
            <div className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-accent/10 text-accent">
              <Brain className="size-4" aria-hidden="true" />
            </div>
            <div className="min-w-0 flex-1">
              <h2 className="text-sm font-medium text-primary">Lore 对你的了解</h2>
              <p className="mt-0.5 text-xs text-secondary">明确的新信息可自动保存，修改与不确定的内容等待确认。</p>
            </div>
            <div className="flex gap-6 text-xs">
              <div>
                <div className="text-lg font-semibold tabular-nums text-primary">{active.length}</div>
                <div className="text-tertiary">有效记忆</div>
              </div>
              <div>
                <div className="text-lg font-semibold tabular-nums text-primary">{pendingCount}</div>
                <div className="text-tertiary">待确认</div>
              </div>
            </div>
          </section>

          {tab === 'profile' ? (
            <section aria-label="个人画像">
              {profile.isPending ? <Skeleton className="h-32 w-full" /> : profile.isError ? (
                <ErrorState title="加载画像失败" description={describeError(profile.error)} onRetry={() => void profile.refetch()} retrying={profile.isFetching} />
              ) : <MemoryProfileSummary profile={profile.data} />}
            </section>
          ) : tab === 'all' ? (
            <section aria-label="全部记忆" className="space-y-3">
              <div className="flex flex-wrap gap-2">
                <div className="relative min-w-40 flex-1">
                  <Search className="absolute top-2 left-2.5 size-3.5 text-tertiary" aria-hidden="true" />
                  <Input className="pl-8" aria-label="搜索记忆" placeholder="搜索内容、范围或类别" value={search} onChange={(event) => setSearch(event.target.value)} />
                </div>
                <Select ariaLabel="筛选类别" options={[{ value: 'all', label: '所有类别' }, ...memoryCategories]} value={category} onChange={setCategory} />
              </div>
              {saved.isPending ? <Skeleton className="h-32 w-full" /> : saved.isError ? (
                <ErrorState title="加载记忆失败" description={describeError(saved.error)} onRetry={() => void saved.refetch()} retrying={saved.isFetching} />
              ) : filtered.length === 0 ? (
                <div className="rounded-lg border border-dashed border-border py-14 text-center text-sm text-tertiary">
                  {search || category !== 'all' ? '没有符合条件的记忆' : '还没有记忆。可以手动添加，也可以从日常对话开始。'}
                </div>
              ) : filtered.map((item) => <PreferenceCard key={item.id} item={item} now={saved.dataUpdatedAt} />)}
            </section>
          ) : (
            <section aria-label="待确认" className="space-y-3">
              <p className="text-xs text-secondary">确认后才会进入长期记忆；也可以修改内容或拒绝。</p>
              {candidates.isPending ? <Skeleton className="h-24 w-full" /> : candidates.isError ? (
                <ErrorState title="加载建议失败" description={describeError(candidates.error)} onRetry={() => void candidates.refetch()} retrying={candidates.isFetching} />
              ) : candidates.data.length === 0 ? (
                <div className="rounded-lg border border-dashed border-border py-14 text-center text-sm text-tertiary">暂无待确认建议</div>
              ) : candidates.data.map((item) => (
                <MemoryCandidateCard key={item.id} item={item} currentValue={entries.find((entry) => entry.id === item.target_id || entry.key === item.key)?.value} />
              ))}
            </section>
          )}
        </div>
      </div>

      {creating ? <MemoryEditor onClose={() => setCreating(false)} /> : null}
    </div>
  )
}
