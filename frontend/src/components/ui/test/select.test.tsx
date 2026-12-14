import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { Select } from '../select'

const options = [
  { value: 'first', label: '第一项' },
  { value: 'middle', label: '第二项' },
  { value: 'last', label: '最后一项' },
]

function openSelect(triggerRect: DOMRect, menuHeight: number, align: 'left' | 'right' = 'right') {
  vi.spyOn(document.documentElement, 'clientWidth', 'get').mockReturnValue(400)
  vi.spyOn(document.documentElement, 'clientHeight', 'get').mockReturnValue(300)
  vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockReturnValue(menuHeight)

  const onChange = vi.fn()
  const { container } = render(
    <Select ariaLabel="测试下拉" options={options} value="first" align={align} onChange={onChange} />,
  )
  const trigger = screen.getByRole('combobox', { name: '测试下拉' })
  const triggerBounds = vi.fn(() => triggerRect)
  const getBounds = Element.prototype.getBoundingClientRect
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
    if (this === trigger) return triggerBounds()
    if (this.getAttribute('role') === 'listbox') return new DOMRect(0, 0, 224, menuHeight)
    return getBounds.call(this)
  })
  fireEvent.click(trigger)
  return { menu: screen.getByRole('listbox'), triggerBounds, scroller: container, onChange }
}

afterEach(() => vi.restoreAllMocks())

describe('Select 菜单定位', () => {
  it('触发器靠近底部时紧贴上方展开，仍可选择末项', () => {
    const { menu, onChange } = openSelect(new DOMRect(290, 250, 100, 28), 110)
    expect(menu.style.top).toBe('')
    expect(menu.style.bottom).toBe('58px')
    expect(menu.style.left).toBe('166px')
    fireEvent.click(screen.getByRole('option', { name: '最后一项' }))
    expect(onChange).toHaveBeenCalledWith('last')
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument()
  })

  it('下方能放下短菜单时不翻转，并以菜单实际宽度避免横向越界', () => {
    const { menu } = openSelect(new DOMRect(300, 185, 82, 28), 60, 'left')
    expect(menu.style.top).toBe('221px')
    expect(menu.style.bottom).toBe('')
    expect(menu.style.left).toBe('168px')
  })

  it('空间不足时在菜单内滚动，并在页面滚动后按新位置限高', () => {
    const { menu, triggerBounds, scroller } = openSelect(new DOMRect(290, 115, 100, 28), 500)
    expect(menu.style.top).toBe('151px')
    expect(menu.style.maxHeight).toBe('141px')
    expect(menu).toHaveClass('overflow-y-auto')

    triggerBounds.mockReturnValue(new DOMRect(290, 170, 100, 28))
    fireEvent.scroll(scroller)
    expect(menu.style.top).toBe('')
    expect(menu.style.bottom).toBe('138px')
    expect(menu.style.maxHeight).toBe('154px')
  })
})
