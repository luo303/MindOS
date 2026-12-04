import { Filter, X } from 'lucide-react'
import { useState, type FormEvent } from 'react'

import type { DocumentFilters, DocumentStatus } from '@/api/types'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'

import { emptyFilters, statusOptions } from './format'

export function DocumentFilterDialog({
  filters,
  onChange,
  onClose,
}: {
  filters: DocumentFilters
  onChange: (next: DocumentFilters) => void
  onClose: () => void
}) {
  return (
    <div
      className="fixed inset-0 z-[80] flex items-start justify-center bg-black/35 p-4 pt-[12vh]"
      role="presentation"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget) {
          onClose()
        }
      }}
    >
      <div role="dialog" aria-modal="true" aria-label="筛选文档" className="bg-background w-full max-w-xl rounded-2xl border p-4 shadow-2xl">
        <div className="mb-3 flex items-center justify-between gap-3">
          <h2 className="text-base font-semibold">筛选</h2>
          <Button variant="ghost" size="icon" aria-label="关闭筛选" onClick={onClose}>
            <X aria-hidden="true" />
          </Button>
        </div>
        <FilterBar filters={filters} onChange={onChange} />
      </div>
    </div>
  )
}

function FilterBar({
  filters,
  onChange,
}: {
  filters: DocumentFilters
  onChange: (next: DocumentFilters) => void
}) {
  const [collection, setCollection] = useState(filters.collection)
  const [tag, setTag] = useState(filters.tag)
  const [status, setStatus] = useState<DocumentStatus | ''>(filters.status)

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    onChange({ collection: collection.trim(), tag: tag.trim(), status })
  }

  const reset = () => {
    setCollection('')
    setTag('')
    setStatus('')
    onChange(emptyFilters)
  }

  const isFiltered = filters.collection !== '' || filters.tag !== '' || filters.status !== ''

  return (
    <form aria-label="文档筛选" className="flex flex-wrap items-end gap-2" onSubmit={submit}>
      <label className="flex flex-col gap-1 text-xs">
        分类
        <Input value={collection} onChange={(event) => setCollection(event.target.value)} aria-label="按分类筛选" className="h-8 w-24 px-2 sm:w-32" />
      </label>
      <label className="flex flex-col gap-1 text-xs">
        标签
        <Input value={tag} onChange={(event) => setTag(event.target.value)} aria-label="按标签筛选" className="h-8 w-24 px-2 sm:w-32" />
      </label>
      <label className="flex flex-col gap-1 text-xs">
        状态
        <Select
          value={status}
          onChange={(next) => setStatus(next as DocumentStatus | '')}
          ariaLabel="按状态筛选"
          options={statusOptions}
          className="h-8 px-2 text-xs"
          menuClassName="w-36"
        />
      </label>
      <Button type="submit" variant="outline" size="sm">
        <Filter aria-hidden="true" />
        应用筛选
      </Button>
      {isFiltered ? (
        <Button type="button" variant="ghost" size="sm" onClick={reset}>
          <X aria-hidden="true" />
          清除筛选
        </Button>
      ) : null}
    </form>
  )
}
