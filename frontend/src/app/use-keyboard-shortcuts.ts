import { useEffect } from 'react'

type ShortcutMap = Record<string, () => void>

/**
 * 全局键盘快捷键
 * 支持：'cmd+k', 'ctrl+k', 'g d' (序列键), '?' 等
 */
export function useKeyboardShortcuts(shortcuts: ShortcutMap) {
  useEffect(() => {
    let sequenceBuffer: string[] = []
    let sequenceTimeout: ReturnType<typeof setTimeout> | undefined

    const handleKeyDown = (event: KeyboardEvent) => {
      // 忽略输入框中的按键（除了 cmd/ctrl 组合）
      const target = event.target as HTMLElement
      const isInput = target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable

      const key = event.key.toLowerCase()
      const isMac = navigator.platform.toUpperCase().indexOf('MAC') >= 0
      const cmdOrCtrl = isMac ? event.metaKey : event.ctrlKey

      // 处理 cmd/ctrl 组合键
      if (cmdOrCtrl) {
        const combo = isMac ? `cmd+${key}` : `ctrl+${key}`
        if (shortcuts[combo]) {
          event.preventDefault()
          shortcuts[combo]()
          return
        }
      }

      // 输入框中不处理其他快捷键
      if (isInput) return

      // 处理序列键（如 'g d'）
      if (sequenceBuffer.length > 0) {
        const sequence = [...sequenceBuffer, key].join(' ')
        if (shortcuts[sequence]) {
          event.preventDefault()
          shortcuts[sequence]()
          sequenceBuffer = []
          if (sequenceTimeout) clearTimeout(sequenceTimeout)
          return
        }
        // 序列不匹配，清空
        sequenceBuffer = []
        if (sequenceTimeout) clearTimeout(sequenceTimeout)
      }

      // 检查是否是序列键的开始
      const isSequenceStart = Object.keys(shortcuts).some((shortcut) =>
        shortcut.startsWith(`${key} `)
      )
      if (isSequenceStart) {
        event.preventDefault()
        sequenceBuffer = [key]
        sequenceTimeout = setTimeout(() => {
          sequenceBuffer = []
        }, 1000)
        return
      }

      // 处理单键快捷键
      if (shortcuts[key]) {
        event.preventDefault()
        shortcuts[key]()
      }
    }

    window.addEventListener('keydown', handleKeyDown)
    return () => {
      window.removeEventListener('keydown', handleKeyDown)
      if (sequenceTimeout) clearTimeout(sequenceTimeout)
    }
  }, [shortcuts])
}
