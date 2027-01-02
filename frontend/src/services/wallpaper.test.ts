import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  DEFAULT_WALLPAPER_PREFERENCE,
  WALLPAPER_STORAGE_KEY,
  loadWallpaperPreference,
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
