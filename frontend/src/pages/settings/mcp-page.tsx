import { Plus } from 'lucide-react'
import { useState } from 'react'

import { Button } from '@/components/ui/button'

import { MCPConnectionsCard } from './mcp-connections'
import { MCPProvidersCard } from './mcp-providers'
import { SettingsLayout, SettingsSection } from './settings-layout'

/** MCP 连接子页：内置服务卡片、自定义连接、工具授权与新增弹框。 */
export function MCPPage() {
  // 「添加连接」按钮在区块标题上，表单在卡片里，开关放在页面这一层。
  const [dialogOpen, setDialogOpen] = useState(false)

  return (
    <SettingsLayout>
      <MCPProvidersCard />
      <SettingsSection
        id="settings-mcp"
        title="自定义连接"
        description="添加任意公网 HTTPS MCP 服务；写入类操作仍需逐次审批。"
        actions={
          <Button size="sm" variant="ghost" className="text-secondary" onClick={() => setDialogOpen(true)}>
            <Plus aria-hidden="true" />
            添加连接
          </Button>
        }
      >
        <MCPConnectionsCard dialogOpen={dialogOpen} onDialogOpenChange={setDialogOpen} />
      </SettingsSection>
    </SettingsLayout>
  )
}
