import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { LauncherSettings } from '../../types/launcher';

const processWallpaperFile = vi.fn();
vi.mock('../../services/wallpaper', () => ({
  processWallpaperFile: (...args: unknown[]) => processWallpaperFile(...args),
}));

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
    inGameOverlayHotkey: 'Shift+Tab',
    wallpaperMode: 'auto',
    customWallpaper: '',
    customWallpaperName: '',
    customWallpaperTone: 'light',
    ...overrides,
  };
}

describe('AppearanceSection 自定义壁纸', () => {
  beforeEach(() => {
    processWallpaperFile.mockReset();
  });

  it('选择图片后压缩处理并切换为自定义壁纸', async () => {
    processWallpaperFile.mockResolvedValue({
      dataUrl: 'data:image/jpeg;base64,NEW',
      tone: 'dark',
    });
    const onSave = vi.fn();
    render(
      <AppearanceSection
        settings={settingsFixture()}
        onSave={onSave}
        saving={false}
        unsupported={new Set()}
      />,
    );

    const file = new File(['image-bytes'], 'sunset.png', { type: 'image/png' });
    fireEvent.change(screen.getByLabelText('选择自定义壁纸文件'), { target: { files: [file] } });

    await waitFor(() => expect(onSave).toHaveBeenCalled());
    expect(processWallpaperFile).toHaveBeenCalledWith(file);
    expect(onSave).toHaveBeenCalledWith(expect.objectContaining({
      wallpaperMode: 'custom',
      customWallpaper: 'data:image/jpeg;base64,NEW',
      customWallpaperName: 'sunset.png',
      customWallpaperTone: 'dark',
    }));
  });

  it('图片不符合要求时显示可读错误且不覆盖原壁纸', async () => {
    processWallpaperFile.mockRejectedValue(new Error('请选择 PNG、JPG、WebP 等图片文件。'));
    const onSave = vi.fn();
    render(
      <AppearanceSection
        settings={settingsFixture()}
        onSave={onSave}
        saving={false}
        unsupported={new Set()}
      />,
    );

    const file = new File(['not-image'], 'notes.txt', { type: 'text/plain' });
    fireEvent.change(screen.getByLabelText('选择自定义壁纸文件'), { target: { files: [file] } });

    expect((await screen.findByRole('alert')).textContent).toContain('请选择 PNG、JPG、WebP 等图片文件。');
    expect(onSave).not.toHaveBeenCalled();
  });
});
