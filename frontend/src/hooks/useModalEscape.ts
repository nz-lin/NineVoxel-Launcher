/**
 * 统一的 Esc 关闭层级栈。
 *
 * 背景：早期各弹窗、下拉框各自在 document 上监听 Escape，导致关闭一个
 * AppSelect 下拉或“选择版本”子弹窗时，外层新建/详情弹窗也会一起卸载并丢失草稿。
 * 这里只注册一个 document 捕获阶段监听器，每次只派发栈顶（priority 最大、同优先级
 * 激活序号最新）的已激活层。显式 priority 避免 React 子组件 effect 先于父组件执行
 * 导致父子同帧挂载时顺序颠倒。
 */
import { useEffect, useRef } from 'react'

/** 常用交互层级优先级：数字越大越靠上；普通弹窗抽屉用 modal，子弹窗用 subModal。 */
export const ESCAPE_LAYER_PRIORITY = {
  modal: 50,
  subModal: 60,
  dropdown: 80,
  confirm: 100,
} as const

interface EscapeLayer {
  seq: number
  priority: number
  onEscape: () => void
}

const layers: EscapeLayer[] = []
let listenerAttached = false
let seqCounter = 0

function handleKeyDown(event: KeyboardEvent) {
  if (event.key !== 'Escape' || event.defaultPrevented) return
  let top: EscapeLayer | undefined
  for (const layer of layers) {
    if (!top || layer.priority > top.priority || (layer.priority === top.priority && layer.seq > top.seq)) {
      top = layer
    }
  }
  if (!top) return
  event.preventDefault()
  event.stopImmediatePropagation()
  top.onEscape()
}

function ensureListener() {
  if (listenerAttached || typeof document === 'undefined') return
  document.addEventListener('keydown', handleKeyDown, true)
  listenerAttached = true
}

/**
 * 在 active 为 true 期间把一层 Esc 行为注册进栈。
 * active 由 false 变为 true（或组件重新挂载）时会获得新的激活序号，排到同优先级最上方。
 */
export function useModalEscape(
  active: boolean,
  onEscape: () => void,
  priority: number = ESCAPE_LAYER_PRIORITY.modal,
) {
  const handlerRef = useRef(onEscape)
  handlerRef.current = onEscape

  useEffect(() => {
    if (!active) return undefined
    ensureListener()
    const layer: EscapeLayer = {
      seq: ++seqCounter,
      priority,
      onEscape: () => handlerRef.current(),
    }
    layers.push(layer)
    return () => {
      const index = layers.indexOf(layer)
      if (index >= 0) layers.splice(index, 1)
    }
  }, [active, priority])
}
