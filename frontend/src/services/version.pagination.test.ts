import { describe, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({ listVersions: vi.fn() }))
vi.mock('../../bindings/example.com/ninevoxel/launcher/internal/version', () => ({
  VersionService: { ListVersions: (...args: unknown[]) => mocks.listVersions(...args) },
}))

import { listAllVersions } from './version'

describe('批量新建的完整 Minecraft 版本清单', () => {
  it('自动翻页超过单页上限并保持清单顺序', async () => {
    const all = Array.from({ length: 450 }, (_, index) => ({
      id: index === 0 ? '26.5-snapshot' : `1.${450 - index}.0`,
      type: index === 0 ? 'snapshot' : 'release',
      releaseTime: '2026-01-01T00:00:00Z', sha1: '', size: 0, installed: false, verified: false,
    }))
    mocks.listVersions.mockImplementation(async ({ offset, limit, type }: { offset: number; limit: number; type: string }) => ({
      items: all.slice(offset, offset + limit), total: all.length, offset, limit, stale: false, fetchedAtMs: 1, verified: false, warningCode: '',
      requestedType: type,
    }))
    const result = await listAllVersions('release,snapshot')
    expect(result).toHaveLength(450)
    expect(result[0].id).toBe('26.5-snapshot')
    expect(result[449].id).toBe('1.1.0')
    expect(mocks.listVersions.mock.calls.map(([request]) => [request.offset, request.limit, request.type])).toEqual([
      [0, 200, 'release,snapshot'], [200, 200, 'release,snapshot'], [400, 200, 'release,snapshot'],
    ])
  })
})
