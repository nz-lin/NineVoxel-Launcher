import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { LauncherSettings } from '../../types/launcher';

const mocks = vi.hoisted(() => ({
  loadWallpaperSource: vi.fn(),
  cropWallpaperSource: vi.fn(),
}));

vi.mock('../../services/wallpaper', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../services/wallpaper')>();
  return {
    ...actual,
    loadWallpaperSource: mocks.loadWallpaperSource,
    cropWallpaperSource: mocks.cropWallpaperSource,
  };
});

import { AppearanceSection } from './AppearanceSection';

function settingsFixture(overrides: Partial<LauncherSettings> = {}): LauncherSettings {
  return {
    settingsNavMode: 'tabs',
    downloadSource: 'official',
    javaPath: '',
    maxMemoryMb: 8192,
    minMemoryMb: 2048,
    autoDownloadJava: false,
    instancesDirectory: 'Ninevoxel/instances/',
    javaRuntimeDirectory: 'Ninevoxel/javaruntime/',
    theme: 'dark',
    accentTheme: 'emerald',
    fullscreen: false,
    resolutionWidth: 854,
    resolutionHeight: 480,
    jvmPreset: 'standard',
    lwjgl2Arm64Mode: 'auto',
    enableDiscordRPC: false,
    closeOnLaunch: false,
    skipFileCheck: false,
    inGameOverlay: true,
    inGameOverlayAcknowledged: true,
    inGameOverlayHotkey: 'Shift+Tab',
    wallpaperMode: 'auto',
    customWallpaper: '',
    customWallpaperName: '',
    customWallpaperTone: 'light',
    ...overrides,
  };
}

function renderSection(onSave = vi.fn(), settings = settingsFixture()) {
  render(
    <AppearanceSection
      settings={settings}
      onSave={onSave}
      saving={false}
      unsupported={new Set()}
    />,
  );
  return onSave;
}

describe('AppearanceSection 自定义壁纸裁剪', () => {
  const source = {
    previewUrl: 'data:image/png;base64,SRC',
    width: 1920,
    height: 1080,
    fileName: 'sunset.png',
  };

  beforeEach(() => {
    mocks.loadWallpaperSource.mockReset();
    mocks.cropWallpaperSource.mockReset();
  });

  it('选择图片后打开裁剪弹窗，按缩放后的取景区域裁剪并保存', async () => {
    mocks.loadWallpaperSource.mockResolvedValue(source);
    mocks.cropWallpaperSource.mockResolvedValue({
      dataUrl: 'data:image/jpeg;base64,NEW',
      tone: 'dark',
    });
    const onSave = renderSection();

    const file = new File(['image-bytes'], 'sunset.png', { type: 'image/png' });
    fireEvent.change(screen.getByLabelText('选择自定义壁纸文件'), { target: { files: [file] } });

    const dialog = await screen.findByRole('dialog', { name: '裁剪壁纸' });
    expect(dialog).toBeTruthy();
    expect(screen.getByAltText('待裁剪壁纸预览').getAttribute('src')).toBe(source.previewUrl);
    expect(onSave).not.toHaveBeenCalled();

    // 放大到 200% 后取景框应裁出原图中心 960×540 的区域。
    fireEvent.change(screen.getByLabelText('缩放比例'), { target: { value: '2' } });
    fireEvent.click(screen.getByRole('button', { name: '应用为壁纸' }));

    await waitFor(() => expect(onSave).toHaveBeenCalled());
    expect(mocks.cropWallpaperSource).toHaveBeenCalledWith(
      source,
      expect.objectContaining({ x: 480, y: 270, width: 960, height: 540 }),
    );
    expect(onSave).toHaveBeenCalledWith(expect.objectContaining({
      wallpaperMode: 'custom',
      customWallpaper: 'data:image/jpeg;base64,NEW',
      customWallpaperName: 'sunset.png',
      customWallpaperTone: 'dark',
    }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '裁剪壁纸' })).toBeNull());
  });

  it('取消裁剪不保存图片', async () => {
    mocks.loadWallpaperSource.mockResolvedValue(source);
    const onSave = renderSection();

    fireEvent.change(screen.getByLabelText('选择自定义壁纸文件'), {
      target: { files: [new File(['x'], 'sunset.png', { type: 'image/png' })] },
    });
    await screen.findByRole('dialog', { name: '裁剪壁纸' });
    fireEvent.click(screen.getByRole('button', { name: '取消' }));

    expect(screen.queryByRole('dialog', { name: '裁剪壁纸' })).toBeNull();
    expect(mocks.cropWallpaperSource).not.toHaveBeenCalled();
    expect(onSave).not.toHaveBeenCalled();
  });

  it('图片不符合要求时显示可读错误且不打开裁剪弹窗', async () => {
    mocks.loadWallpaperSource.mockRejectedValue(new Error('请选择 PNG、JPG、WebP 等图片文件。'));
    const onSave = renderSection();

    fireEvent.change(screen.getByLabelText('选择自定义壁纸文件'), {
      target: { files: [new File(['not-image'], 'notes.txt', { type: 'text/plain' })] },
    });

    expect((await screen.findByRole('alert')).textContent).toContain('请选择 PNG、JPG、WebP 等图片文件。');
    expect(screen.queryByRole('dialog', { name: '裁剪壁纸' })).toBeNull();
    expect(onSave).not.toHaveBeenCalled();
  });
});
