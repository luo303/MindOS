import { useLayoutEffect, useMemo, useState, type ReactNode } from 'react'

import { ThemeContext, type Theme, type ThemeContextValue } from '@/app/theme-context'

const STORAGE_KEY = 'mindos.theme'

function initialTheme(): Theme {
  try {
    const stored = localStorage.getItem(STORAGE_KEY)
    if (stored === 'light' || stored === 'dark') {
      return stored
    }
  } catch {
    // 隐私模式读不到就默认深色。
  }
  // 默认深色（Linear 风格）
  return 'dark'
}

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [theme, setTheme] = useState<Theme>(initialTheme)

  useLayoutEffect(() => {
    const root = document.documentElement
    // 深色是默认（无 class），亮色加 .light
    root.classList.toggle('light', theme === 'light')
    root.style.colorScheme = theme
    try {
      localStorage.setItem(STORAGE_KEY, theme)
    } catch {
      // 存不了不影响当前页面。
    }
  }, [theme])

  const value = useMemo<ThemeContextValue>(
    () => ({
      theme,
      toggle: () => {
        // 主题切换动画：从点击位置扩散
        const x = window.innerWidth / 2
        const y = window.innerHeight / 2
        document.documentElement.style.setProperty('--theme-x', `${x}px`)
        document.documentElement.style.setProperty('--theme-y', `${y}px`)
        document.documentElement.classList.add('theme-transitioning')
        setTimeout(() => {
          document.documentElement.classList.remove('theme-transitioning')
        }, 400)
        setTheme((current) => (current === 'dark' ? 'light' : 'dark'))
      },
    }),
    [theme],
  )

  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>
}
