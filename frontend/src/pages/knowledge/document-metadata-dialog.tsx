import { Loader2 } from 'lucide-react'
import { useState, type FormEvent } from 'react'

import { describeError } from '@/api/errors'
import type { DocumentPatch, DocumentView } from '@/api/types'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Modal } from '@/components/ui/modal'

import { splitTags } from './format'

export function DocumentMetadataDialog({
  doc,
  saving,
  error,
  onSubmit,
  onCancel,
}: {
  doc: DocumentView
  saving: boolean
  error: Error | null
  onSubmit: (patch: DocumentPatch) => void
  onCancel: () => void
}) {
  const [title, setTitle] = useState(doc.title)
  const [collection, setCollection] = useState(doc.collection)
  const [tags, setTags] = useState(doc.tags.join(', '))

  const handleSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (saving) {
      return
    }
    // PATCH 只提交实际改动，避免覆盖其他字段。
    const patch: DocumentPatch = {}
    if (title.trim() !== doc.title) {
      patch.title = title.trim()
    }
    if (collection.trim() !== doc.collection) {
      patch.collection = collection.trim()
    }
    const nextTags = splitTags(tags)
    if (nextTags.join(',') !== doc.tags.join(',')) {
      patch.tags = nextTags
    }
    if (Object.keys(patch).length === 0) {
      onCancel()
      return
    }
    onSubmit(patch)
  }

  return (
    <Modal open title="编辑分类与标签" onClose={onCancel} dismissible={!saving}>
      <form className="space-y-4" onSubmit={handleSubmit}>
        <fieldset className="space-y-3" disabled={saving}>
          <label className="grid gap-1.5 text-sm font-medium">
            文档标题
            <Input data-initial-focus value={title} onChange={(event) => setTitle(event.target.value)} maxLength={200} />
          </label>
          <label className="grid gap-1.5 text-sm font-medium">
            文档分类
            <Input value={collection} onChange={(event) => setCollection(event.target.value)} placeholder="留空表示未分类" maxLength={64} />
          </label>
          <label className="grid gap-1.5 text-sm font-medium">
            文档标签
            <Input value={tags} onChange={(event) => setTags(event.target.value)} placeholder="用逗号分隔，留空表示清空" />
          </label>
        </fieldset>
        {error ? <p role="alert" className="text-destructive text-sm break-words">{describeError(error)}</p> : null}
        <div className="flex justify-end gap-2">
          <Button variant="ghost" size="sm" onClick={onCancel} disabled={saving}>取消</Button>
          <Button type="submit" size="sm" disabled={saving}>
            {saving ? <Loader2 className="animate-spin" aria-hidden="true" /> : null}
            {saving ? '保存中…' : '保存'}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
