import { cleanup } from '@testing-library/react'
import { afterEach } from 'vitest'

// 每个用例结束后卸载 React 渲染树，避免组件 DOM 跨用例残留导致重复查询。
afterEach(() => {
  cleanup()
})
