import { BookOpen, SlidersHorizontal } from 'lucide-react'

import type { MemoryProfile } from '@/api/memory'

const facets = [
  { key: 'facts', title: '事实记忆', description: '身份、经验和长期掌握的技能', empty: '还没有稳定的事实记忆。', Icon: BookOpen },
  { key: 'behavior', title: '行为记忆', description: '习惯、回答偏好和协作规则', empty: '还没有稳定的行为记忆。', Icon: SlidersHorizontal },
] as const

export function MemoryProfileSummary({ profile }: { profile: MemoryProfile }) {
  return (
    <div className="space-y-4">
      <p className="text-muted-foreground text-sm">画像由少量稳定记忆组成。项目进展、近期状态等可在「全部记忆」中查看和编辑。</p>
      <div className="grid gap-4 sm:grid-cols-2">
        {facets.map(({ key, title, description, empty, Icon }) => (
          <section key={key} className="bg-card rounded-2xl border p-5" aria-label={title}>
            <div className="flex items-start gap-3">
              <Icon className="text-primary mt-0.5 size-5 shrink-0" aria-hidden="true" />
              <div><h2 className="font-semibold">{title}</h2><p className="text-muted-foreground mt-1 text-sm">{description}</p></div>
            </div>
            {profile[key].length > 0 ? (
              <ul className="mt-4 list-disc space-y-2 pl-5 text-sm leading-relaxed">{profile[key].map((item) => <li key={item.id} className="break-words">{item.text}</li>)}</ul>
            ) : <p className="text-muted-foreground mt-4 rounded-lg border border-dashed p-3 text-sm">{empty}</p>}
          </section>
        ))}
      </div>
    </div>
  )
}
