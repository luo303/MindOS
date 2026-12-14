import { Plus } from 'lucide-react'
import { useState } from 'react'

import { Button } from '@/components/ui/button'

import { ChatModelsCard } from './chat-models'
import { SettingsLayout, SettingsSection } from './settings-layout'

/** 对话模型子页：模型列表与新增弹框。 */
export function ModelsPage() {
  // 「添加模型」按钮在区块标题上，表单在卡片里，开关放在页面这一层。
  const [dialogOpen, setDialogOpen] = useState(false)

  return (
    <SettingsLayout>
      <SettingsSection
        id="settings-models"
        title="对话模型"
        description="Lore 回答问题时使用的模型。改动立即生效。"
        actions={
          <Button size="sm" variant="ghost" className="text-secondary" onClick={() => setDialogOpen(true)}>
            <Plus aria-hidden="true" />
            添加模型
          </Button>
        }
      >
        <ChatModelsCard dialogOpen={dialogOpen} onDialogOpenChange={setDialogOpen} />
      </SettingsSection>
    </SettingsLayout>
  )
}
