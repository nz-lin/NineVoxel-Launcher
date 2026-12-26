import { describe, expect, it, vi } from 'vitest'

vi.mock('@wailsio/runtime', () => ({
  Events: { On: vi.fn(() => () => {}), Emit: vi.fn() },
  Call: { ByName: vi.fn(), ByID: vi.fn() },
  Window: { Minimise: vi.fn() },
}))

import { toLaunchOutcome } from './launch'

describe('启动退出结局归一化', () => {
  it.each([
    'exited_normally',
    'stopped_by_user',
    'stop_timeout_killed',
    'force_killed',
    'crashed',
  ])('保留后端结局 %s，界面可区分普通停止/超时强杀/强制结束', (outcome) => {
    expect(toLaunchOutcome(outcome)).toBe(outcome)
  })

  it('未知或缺失的结局归为空字符串', () => {
    expect(toLaunchOutcome('mystery')).toBe('')
    expect(toLaunchOutcome(undefined)).toBe('')
    expect(toLaunchOutcome({ outcome: 'force_killed' })).toBe('')
  })
})
