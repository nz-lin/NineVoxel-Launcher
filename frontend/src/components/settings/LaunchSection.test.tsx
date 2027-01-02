import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { LauncherSettings } from '../../types/launcher';
import { LaunchSection } from './LaunchSection';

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
    inGameOverlay: false,
    inGameOverlayAcknowledged: false,
    inGameOverlayHotkey: 'Shift+Tab',
    wallpaperMode: 'auto',
    customWallpaper: '',
    customWallpaperName: '',
    customWallpaperTone: 'light',
    ...overrides,
  };
}

function renderSection(settings = settingsFixture(), onSave = vi.fn()) {
  render(
    <LaunchSection
      settings={settings}
      onSave={onSave}
      saving={false}
      unsupported={new Set()}
    />,
  );
  return onSave;
}

describe('LaunchSection 游戏内覆盖层披露', () => {
  it('默认关闭，并展示注入机制、风险说明与正确的版本范围', () => {
    renderSection();
    const toggle = screen.getByRole('switch', { name: '启用游戏内覆盖层' });
    expect(toggle.getAttribute('aria-checked')).toBe('false');
    expect(screen.getByText(/注入覆盖层组件（Java Agent）/)).toBeTruthy();
    expect(screen.getByText(/不会修改磁盘上的游戏文件/)).toBeTruthy();
    expect(screen.getByText(/部分服务器规则或反作弊可能禁止此类修改/)).toBeTruthy();
    expect(screen.getByText(/支持 1\.7\.10 等 LWJGL2 旧版以及 1\.13 及以上版本/)).toBeTruthy();
  });

  it('首次开启先弹确认框，取消不保存', () => {
    const onSave = renderSection();
    fireEvent.click(screen.getByRole('switch', { name: '启用游戏内覆盖层' }));
    expect(screen.getByRole('dialog')).toBeTruthy();
    expect(onSave).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '暂不启用' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(onSave).not.toHaveBeenCalled();
  });

  it('首次开启确认后同时保存开关与确认标记', () => {
    const onSave = renderSection();
    fireEvent.click(screen.getByRole('switch', { name: '启用游戏内覆盖层' }));
    fireEvent.click(screen.getByRole('button', { name: '同意并启用' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(onSave).toHaveBeenCalledWith(expect.objectContaining({
      inGameOverlay: true,
      inGameOverlayAcknowledged: true,
    }));
  });

  it('旧配置只有开关为 true 时仍显示关闭，并要求确认', () => {
    renderSection(settingsFixture({ inGameOverlay: true, inGameOverlayAcknowledged: false }));
    const toggle = screen.getByRole('switch', { name: '启用游戏内覆盖层' });
    expect(toggle.getAttribute('aria-checked')).toBe('false');
    fireEvent.click(toggle);
    expect(screen.getByRole('dialog')).toBeTruthy();
  });

  it('已确认用户再次开启不弹确认框，已开启时点击直接关闭', () => {
    const onEnable = renderSection(settingsFixture({ inGameOverlay: false, inGameOverlayAcknowledged: true }));
    fireEvent.click(screen.getByRole('switch', { name: '启用游戏内覆盖层' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(onEnable).toHaveBeenCalledWith(expect.objectContaining({ inGameOverlay: true }));

    const onDisable = renderSection(settingsFixture({ inGameOverlay: true, inGameOverlayAcknowledged: true }));
    const toggles = screen.getAllByRole('switch', { name: '启用游戏内覆盖层' });
    fireEvent.click(toggles[toggles.length - 1]!);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(onDisable).toHaveBeenCalledWith(expect.objectContaining({ inGameOverlay: false }));
  });
});
