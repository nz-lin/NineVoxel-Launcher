import React, { useState } from 'react'
import { cleanup, fireEvent, render } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ESCAPE_LAYER_PRIORITY, useModalEscape } from './useModalEscape'

afterEach(() => {
  cleanup()
})

const Probe: React.FC<{
  priority?: number
  onClose: () => void
}> = ({ priority, onClose }) => {
  useModalEscape(true, onClose, priority)
  return null
}

const InnerDismissProbe: React.FC<{ onClose: () => void }> = ({ onClose }) => {
  const [open, setOpen] = useState(true)
  useModalEscape(open, () => {
    onClose()
    setOpen(false)
  })
  return null
}

describe('useModalEscape', () => {
  it('只触发优先级最高的一层，不受 effect 挂载先后顺序影响', () => {
    const parentClose = vi.fn()
    const childClose = vi.fn()
    render(
      <>
        <Probe priority={ESCAPE_LAYER_PRIORITY.subModal} onClose={childClose} />
        <Probe priority={ESCAPE_LAYER_PRIORITY.modal} onClose={parentClose} />
      </>,
    )
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(childClose).toHaveBeenCalledTimes(1)
    expect(parentClose).not.toHaveBeenCalled()
  })

  it('子交互层关闭后第二次 Esc 回退到外层', () => {
    const outerClose = vi.fn()
    const innerClose = vi.fn()
    render(
      <>
        <Probe onClose={outerClose} />
        <InnerDismissProbe onClose={innerClose} />
      </>,
    )
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(innerClose).toHaveBeenCalledTimes(1)
    expect(outerClose).not.toHaveBeenCalled()
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(outerClose).toHaveBeenCalledTimes(1)
  })
})
