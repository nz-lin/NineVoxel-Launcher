import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  DEFAULT_WALLPAPER_PREFERENCE,
  MAX_WALLPAPER_ZOOM,
  WALLPAPER_ASPECT_RATIO,
  WALLPAPER_STORAGE_KEY,
  computeWallpaperTransform,
  loadWallpaperPreference,
  loadWallpaperSource,
  normalizeWallpaperPreference,
  saveWallpaperPreference,
} from './wallpaper';
import { resolveWallpaper } from '../data/wallpapers';

describe('壁纸偏好归一化与本机持久化', () => {
  beforeEach(() => {
    window.localStorage.clear()
  })

  it('缺失或损坏的偏好回退默认跟随主题', () => {
    expect(normalizeWallpaperPreference(null)).toEqual(DEFAULT_WALLPAPER_PREFERENCE)
    expect(normalizeWallpaperPreference({ wallpaperMode: 'bad', customWallpaper: 123 })).toEqual(DEFAULT_WALLPAPER_PREFERENCE)
  })

  it('自定义模式缺少有效图片时回退跟随主题，避免首屏空白', () => {
    expect(normalizeWallpaperPreference({
      wallpaperMode: 'custom',
      customWallpaper: '',
      customWallpaperName: 'gone.jpg',
    })).toEqual({
      wallpaperMode: 'auto',
      customWallpaper: '',
      customWallpaperName: '',
      customWallpaperTone: 'light',
    })
  })

  it('合法偏好可写入本机存储并重新读取', () => {
    saveWallpaperPreference({
      wallpaperMode: 'custom',
      customWallpaper: 'data:image/jpeg;base64,AAAA',
      customWallpaperName: 'mine.jpg',
      customWallpaperTone: 'dark',
    })
    expect(window.localStorage.getItem(WALLPAPER_STORAGE_KEY)).toBeTruthy()
    expect(loadWallpaperPreference()).toEqual({
      wallpaperMode: 'custom',
      customWallpaper: 'data:image/jpeg;base64,AAAA',
      customWallpaperName: 'mine.jpg',
      customWallpaperTone: 'dark',
    })
  })

  it('存储不可写时给出可读中文错误，供界面回滚', () => {
    const spy = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('QuotaExceededError')
    })
    expect(() => saveWallpaperPreference(DEFAULT_WALLPAPER_PREFERENCE)).toThrow(/壁纸设置保存失败/)
    spy.mockRestore()
  })

  it('读取自定义壁纸源时拒绝非图片文件', async () => {
    await expect(
      loadWallpaperSource(new File(['notes'], 'notes.txt', { type: 'text/plain' })),
    ).rejects.toThrow('请选择 PNG、JPG、WebP 等图片文件。')
  })

  it('允许常见大图，但拒绝超过 80 MB 的异常文件', async () => {
    const oversized = new File(['big'], 'huge.png', { type: 'image/png' })
    Object.defineProperty(oversized, 'size', { value: 81 * 1024 * 1024 })
    await expect(loadWallpaperSource(oversized)).rejects.toThrow('超过 80 MB')
  })
})

describe('computeWallpaperTransform 裁剪取景换算', () => {
  it('16:9 原图在最小缩放下完整使用整张图片', () => {
    const layout = computeWallpaperTransform(1920, 1080, 1, 0, 0)
    expect(layout.displayWidth).toBeCloseTo(1)
    expect(layout.displayHeight).toBeCloseTo(1)
    expect(layout.crop).toEqual({ x: 0, y: 0, width: 1920, height: 1080 })
    expect(layout.crop.width / layout.crop.height).toBeCloseTo(WALLPAPER_ASPECT_RATIO)
  })

  it('竖图默认居中裁出 16:9，允许上下拖动选择区域', () => {
    const center = computeWallpaperTransform(1080, 1920, 1, 0, 0)
    expect(center.crop.width).toBeCloseTo(1080)
    expect(center.crop.height).toBeCloseTo(607.5)
    expect(center.crop.x).toBeCloseTo(0)
    expect(center.crop.y).toBeCloseTo(656.25)
    expect(center.crop.width / center.crop.height).toBeCloseTo(WALLPAPER_ASPECT_RATIO)
    expect(center.maxOffsetY).toBeGreaterThan(0)

    const top = computeWallpaperTransform(1080, 1920, 1, 0, center.maxOffsetY)
    expect(top.crop.y).toBeCloseTo(0)
    const bottom = computeWallpaperTransform(1080, 1920, 1, 0, -center.maxOffsetY)
    expect(bottom.crop.y + bottom.crop.height).toBeCloseTo(1920)
  })

  it('超宽全景图可左右框选，并限制越界拖动', () => {
    const left = computeWallpaperTransform(3840, 1080, 1, 0.5, 0)
    expect(left.displayWidth).toBeCloseTo(2)
    expect(left.crop).toEqual({ x: 0, y: 0, width: 1920, height: 1080 })

    const right = computeWallpaperTransform(3840, 1080, 1, -0.5, 0)
    expect(right.crop.x).toBeCloseTo(1920)

    const clamped = computeWallpaperTransform(3840, 1080, 1, 99, 0)
    expect(clamped.offsetX).toBeCloseTo(clamped.maxOffsetX)
    expect(clamped.crop.x).toBeCloseTo(0)
  })

  it('放大后裁剪区域缩小并围绕当前中心偏移，缩放值限制在合法范围', () => {
    const zoomed = computeWallpaperTransform(1920, 1080, 2, 0, 0)
    expect(zoomed.displayWidth).toBeCloseTo(2)
    expect(zoomed.displayHeight).toBeCloseTo(2)
    expect(zoomed.crop.width).toBeCloseTo(960)
    expect(zoomed.crop.height).toBeCloseTo(540)
    expect(zoomed.crop.x).toBeCloseTo(480)
    expect(zoomed.crop.y).toBeCloseTo(270)

    const shifted = computeWallpaperTransform(1920, 1080, 2, 0.5, -0.5)
    expect(shifted.crop.x).toBeCloseTo(0)
    expect(shifted.crop.y).toBeCloseTo(540)
    expect(computeWallpaperTransform(1920, 1080, 0.2, 0, 0).displayWidth).toBeCloseTo(1)
    expect(computeWallpaperTransform(1920, 1080, 99, 0, 0).displayWidth).toBeCloseTo(MAX_WALLPAPER_ZOOM)
  })
})

describe('resolveWallpaper 主视觉解析', () => {
  const base = {
    wallpaperMode: 'auto' as const,
    customWallpaper: '',
    customWallpaperTone: 'light' as const,
  }

  it('跟随主题时按实际深浅色选择内置主视觉', () => {
    const dark = resolveWallpaper(base, 'dark')
    expect(dark.kind).toBe('dark')
    expect(dark.tone).toBe('dark')
    const light = resolveWallpaper(base, 'light')
    expect(light.kind).toBe('light')
    expect(light.tone).toBe('light')
  })

  it('固定暗色 / 亮色时不受当前主题影响', () => {
    expect(resolveWallpaper({ ...base, wallpaperMode: 'light' }, 'dark')).toMatchObject({ kind: 'light', tone: 'light' })
    expect(resolveWallpaper({ ...base, wallpaperMode: 'dark' }, 'light')).toMatchObject({ kind: 'dark', tone: 'dark' })
  })

  it('自定义壁纸返回本地图片与推断出的明暗色调', () => {
    const resolved = resolveWallpaper({
      wallpaperMode: 'custom',
      customWallpaper: 'data:image/jpeg;base64,AAAA',
      customWallpaperTone: 'dark',
    }, 'light')
    expect(resolved).toEqual({
      kind: 'custom',
      src: 'data:image/jpeg;base64,AAAA',
      tone: 'dark',
    })
  })
})
