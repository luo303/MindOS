import { Plug } from 'lucide-react'
import { useState } from 'react'

import { MAX_MCP_CONNECTIONS_PER_TURN } from '@/api/mcp'
import type { MCPConnection } from '@/api/types'
import { Button } from '@/components/ui/button'
import { Modal } from '@/components/ui/modal'

type Props = {
  connections: MCPConnection[]
  selected: number[]
  onChange: (selected: number[]) => void
  disabled: boolean
}

export function MCPPicker({ connections, selected, onChange, disabled }: Props) {
  const [open, setOpen] = useState(false)
  if (!connections.length) return null

  function toggle(id: number, checked: boolean) {
    if (!checked) onChange(selected.filter((value) => value !== id))
    if (checked && selected.length < MAX_MCP_CONNECTIONS_PER_TURN) onChange([...selected, id])
  }

  return (
    <>
      <Button type="button" size="sm" variant={selected.length ? 'secondary' : 'ghost'} disabled={disabled} onClick={() => setOpen(true)}>
        <Plug aria-hidden="true" /> MCP 工具{selected.length ? ` · ${selected.length}` : ''}
      </Button>
      {open ? (
        <Modal open title="选择本轮 MCP 工具" onClose={() => setOpen(false)} className="max-w-md">
          <p className="text-muted-foreground text-sm">工具参数会发送给选中的外部服务，可能包含 Lore 从当前上下文中选择的信息。每轮最多选 {MAX_MCP_CONNECTIONS_PER_TURN} 个。</p>
          <fieldset className="my-4 grid max-h-[50vh] gap-2 overflow-auto" disabled={disabled}>
            <legend className="sr-only">外部服务</legend>
            {connections.map((connection) => (
              <label key={connection.id} className="flex items-start gap-3 rounded-lg border p-3">
                <input
                  type="checkbox" aria-label={connection.name} checked={selected.includes(connection.id)}
                  disabled={!selected.includes(connection.id) && selected.length >= MAX_MCP_CONNECTIONS_PER_TURN}
                  onChange={(event) => toggle(connection.id, event.target.checked)}
                  className="mt-1 accent-primary"
                />
                <span className="grid min-w-0 gap-1">
                  <span className="text-sm font-medium">{connection.name}</span>
                  <span className="text-muted-foreground text-xs break-all">{connection.endpoint}</span>
                </span>
              </label>
            ))}
          </fieldset>
          <Button type="button" size="sm" onClick={() => setOpen(false)}>完成选择</Button>
        </Modal>
      ) : null}
    </>
  )
}
