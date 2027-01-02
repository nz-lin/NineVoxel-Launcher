import React, { useEffect, useRef, useState } from 'react';
import { AlertTriangle, Cpu, Gamepad2, Monitor } from 'lucide-react';
import { DEFAULT_OVERLAY_HOTKEY, isValidOverlayHotkey } from '../../services/settings';
import { ConfirmDialog } from '../ConfirmDialog';
import type { SettingsSectionBaseProps } from './types';

const MIN_MEMORY_MB = 2048;
const FALLBACK_MAX_MEMORY_MB = 8192;

/** 选择前需要额外说明的高级回收器提示。 */
const JVM_PRESET_NOTICES: Partial<Record<'zgc' | 'shenandoah', { title: string; message: string; confirmLabel: string }>> = {
  zgc: {
    title: '启用 ZGC',
    message: 'ZGC 只在 Java 11 及以上版本生效。使用 Java 8 的实例会自动改用默认回收方式，游戏启动不受影响。',
    confirmLabel: '使用 ZGC',
  },
  shenandoah: {
    title: '启用 Shenandoah',
    message: 'Shenandoah 只在 Java 12 及以上、且包含该功能的 OpenJDK 中生效。较低版本的 Java 会自动改用默认回收方式；如果当前 Java 不包含 Shenandoah，启动游戏时可能提示无法识别该选项。',
    confirmLabel: '使用 Shenandoah',
  },
};

/** 把 KeyboardEvent.code 映射成后端认的快捷键主键 token；不支持返回 null。 */
function hotkeyTokenFromCode(code: string): string | null {
  if (/^Key[A-Z]$/.test(code)) return code.slice(3);
  if (/^Digit[0-9]$/.test(code)) return code.slice(5);
  if (/^F([1-9]|1[0-2])$/.test(code)) return code;
  const named: Record<string, string> = {
    Tab: 'Tab',
    Space: 'Space',
    Enter: 'Enter',
    Backquote: '`',
    Minus: '-',
    Equal: '=',
    BracketLeft: '[',
    BracketRight: ']',
    Semicolon: ';',
    Quote: "'",
    Comma: ',',
    Period: '.',
    Slash: '/',
    Backslash: '\\',
  };
  return named[code] ?? null;
}

/** 把 Shift+Tab 这类快捷键渲染成一组键帽。 */
const HotkeyKeys: React.FC<{ hotkey: string }> = ({ hotkey }) => (
  <span className="inline-flex flex-wrap items-center gap-1">
    {hotkey.split('+').map((part, index) => (
      <React.Fragment key={`${part}-${index}`}>
        {index > 0 && <span className="text-[11px] text-slate-400 dark:text-neutral-400">+</span>}
        <kbd className="min-w-6 text-center px-1.5 py-0.5 rounded-md bg-slate-100 dark:bg-neutral-950 border border-slate-300 dark:border-neutral-700 font-mono text-xs text-slate-800 dark:text-neutral-100 shadow-xs">
          {part === 'Space' ? 'Space' : part}
        </kbd>
      </React.Fragment>
    ))}
  </span>
);

/** 物理内存向下取整到整 GB 作为滑块上限，避免滑到顶超过真实可用内存。 */
function resolveMemoryCeilingMb(physicalMb?: number): number {
  if (!physicalMb || physicalMb <= 0) return FALLBACK_MAX_MEMORY_MB;
  const wholeGb = Math.floor(physicalMb / 1024) * 1024;
  return Math.max(MIN_MEMORY_MB, wholeGb);
}

/** 25%/50%/75%/100% 刻度对齐到 4 GB，按比例百分比定位。 */
function buildMemoryTicks(maxMb: number): Array<{ mb: number; label: string }> {
  const safeMax = Number.isFinite(maxMb) && maxMb > 0 ? maxMb : FALLBACK_MAX_MEMORY_MB;
  const granularity = 4 * 1024;
  const ratios = [0.25, 0.5, 0.75, 1];
  const points = ratios.map((ratio) => Math.round((safeMax * ratio) / granularity) * granularity);
  const unique = Array.from(new Set([MIN_MEMORY_MB, ...points]))
    .map((mb) => Math.min(Math.max(mb, MIN_MEMORY_MB), safeMax))
    .sort((left, right) => left - right);
  return unique.map((mb) => ({
    mb,
    label: mb % 1024 === 0 ? `${mb / 1024} GB` : `${(mb / 1024).toFixed(1)} GB`,
  }));
}

interface LaunchSectionProps extends SettingsSectionBaseProps {
  totalMemoryMb?: number;
  saveError?: string | null;
}

/** 「运行与启动」子菜单：内存与 JVM + 启动选项。 */
export const LaunchSection: React.FC<LaunchSectionProps> = ({
  settings,
  onSave,
  unsupported,
  totalMemoryMb,
  saveError = null,
}) => {
  const [maxMemoryDraft, setMaxMemoryDraft] = useState(String(settings.maxMemoryMb));
  const savedMaxMemoryRef = useRef(settings.maxMemoryMb);
  const memoryKeySaveTimerRef = useRef<number | null>(null);
  const [minMemoryDraft, setMinMemoryDraft] = useState(String(settings.minMemoryMb));
  const savedMinMemoryRef = useRef(settings.minMemoryMb);
  const [memoryError, setMemoryError] = useState('');
  const [resolutionDraft, setResolutionDraft] = useState({
    width: String(settings.resolutionWidth),
    height: String(settings.resolutionHeight),
  });
  const [resolutionError, setResolutionError] = useState('');
  const [listeningHotkey, setListeningHotkey] = useState(false);
  const [hotkeyError, setHotkeyError] = useState('');
  const [pendingPreset, setPendingPreset] = useState<'zgc' | 'shenandoah' | null>(null);
  const [pendingOverlayEnable, setPendingOverlayEnable] = useState(false);
  /** 只有开关与风险确认标记同时为真，启动器才会在下次启动游戏时注入覆盖层。 */
  const overlayActive = settings.inGameOverlay && settings.inGameOverlayAcknowledged;

  useEffect(() => {
    if (!listeningHotkey) return undefined;
    const onKeyDown = (event: KeyboardEvent) => {
      event.preventDefault();
      event.stopPropagation();
      if (event.key === 'Escape') {
        setListeningHotkey(false);
        setHotkeyError('');
        return;
      }
      // 纯修饰键按下时继续等待主键，不报错也不结束监听。
      if (['Control', 'Alt', 'Shift', 'Meta'].includes(event.key)) return;
      if (event.metaKey) {
        setHotkeyError('不支持 Win / Command 键，请使用 Ctrl / Alt / Shift');
        return;
      }
      const token = hotkeyTokenFromCode(event.code);
      if (!token) {
        setHotkeyError('不支持该按键，请换一个键位（支持字母、数字、F1-F12 及常见符号）');
        return;
      }
      if (!event.ctrlKey && !event.altKey && !event.shiftKey) {
        setHotkeyError('请至少使用一个修饰键（Ctrl / Alt / Shift）');
        return;
      }
      const parts: string[] = [];
      if (event.ctrlKey) parts.push('Ctrl');
      if (event.altKey) parts.push('Alt');
      if (event.shiftKey) parts.push('Shift');
      parts.push(token);
      const chord = parts.join('+');
      if (!isValidOverlayHotkey(chord)) {
        setHotkeyError('该组合键不可用，请换一个键位');
        return;
      }
      setListeningHotkey(false);
      setHotkeyError('');
      void onSave({ ...settings, inGameOverlayHotkey: chord });
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, [listeningHotkey, onSave, settings]);

  useEffect(() => {
    setListeningHotkey(false);
    setHotkeyError('');
  }, [settings.inGameOverlayHotkey]);

  useEffect(() => () => {
    if (memoryKeySaveTimerRef.current !== null) window.clearTimeout(memoryKeySaveTimerRef.current);
  }, []);

  useEffect(() => {
    setMaxMemoryDraft(String(settings.maxMemoryMb));
    savedMaxMemoryRef.current = settings.maxMemoryMb;
    setMinMemoryDraft(String(settings.minMemoryMb));
    savedMinMemoryRef.current = settings.minMemoryMb;
    setResolutionDraft({ width: String(settings.resolutionWidth), height: String(settings.resolutionHeight) });
    setResolutionError('');
  }, [settings]);

  useEffect(() => {
    if (!saveError) return;
    savedMaxMemoryRef.current = settings.maxMemoryMb;
    savedMinMemoryRef.current = settings.minMemoryMb;
  }, [saveError, settings.maxMemoryMb, settings.minMemoryMb]);

  const memoryCeilingMb = resolveMemoryCeilingMb(totalMemoryMb);
  const memoryTicks = buildMemoryTicks(memoryCeilingMb);
  const previewMemoryMb = Number(maxMemoryDraft);
  const storedMemoryMb = Number.isInteger(previewMemoryMb) && previewMemoryMb >= MIN_MEMORY_MB && previewMemoryMb <= memoryCeilingMb
    ? previewMemoryMb
    : Number.isFinite(settings.maxMemoryMb) ? settings.maxMemoryMb : FALLBACK_MAX_MEMORY_MB;
  const memoryValueMb = Math.min(Math.max(storedMemoryMb, MIN_MEMORY_MB), memoryCeilingMb);

  const saveResolution = (field: 'width' | 'height', raw: string) => {
    const bounds = field === 'width' ? { min: 320, max: 7680, label: '宽度' } : { min: 240, max: 4320, label: '高度' };
    const value = Number(raw);
    if (raw.trim() === '' || !Number.isInteger(value) || value < bounds.min || value > bounds.max) {
      setResolutionDraft((prev) => ({ ...prev, [field]: String(settings[field === 'width' ? 'resolutionWidth' : 'resolutionHeight']) }));
      setResolutionError(`${bounds.label}必须是 ${bounds.min}–${bounds.max} 之间的整数，已改回上一次的有效值。`);
      return;
    }
    setResolutionError('');
    setResolutionDraft((prev) => ({ ...prev, [field]: String(value) }));
    const key = field === 'width' ? 'resolutionWidth' : 'resolutionHeight';
    if (settings[key] === value) return;
    onSave(field === 'width' ? { ...settings, resolutionWidth: value } : { ...settings, resolutionHeight: value });
  };

  const saveMaxMemory = (raw: string) => {
    const value = Number(raw);
    const lowerBound = Math.max(MIN_MEMORY_MB, settings.minMemoryMb);
    if (!Number.isInteger(value) || value < lowerBound || value > memoryCeilingMb) {
      setMaxMemoryDraft(String(savedMaxMemoryRef.current));
      setMemoryError(`最大内存必须在 ${lowerBound}–${memoryCeilingMb} MB 之间。`);
      return;
    }
    setMemoryError('');
    setMaxMemoryDraft(String(value));
    if (value === savedMaxMemoryRef.current) return;
    savedMaxMemoryRef.current = value;
    onSave({ ...settings, maxMemoryMb: value });
  };

  const saveMinMemory = (raw: string) => {
    const value = Number(raw);
    const upperBound = Math.min(memoryCeilingMb, settings.maxMemoryMb);
    if (!Number.isInteger(value) || value < 512 || value > upperBound) {
      setMinMemoryDraft(String(savedMinMemoryRef.current));
      setMemoryError(`内存下限必须在 512–${upperBound} MB 之间。`);
      return;
    }
    setMemoryError('');
    setMinMemoryDraft(String(value));
    if (value === savedMinMemoryRef.current) return;
    savedMinMemoryRef.current = value;
    onSave({ ...settings, minMemoryMb: value });
  };

  const selectJvmPreset = (preset: typeof settings.jvmPreset) => {
    if ((preset === 'zgc' || preset === 'shenandoah') && settings.jvmPreset !== preset) {
      setPendingPreset(preset);
      return;
    }
    void onSave({ ...settings, jvmPreset: preset });
  };

  return (
    <>
    <div className="space-y-6">
      <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 space-y-4 shadow-xs">
        <div className="flex items-center gap-2.5">
          <Cpu className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
          <div>
            <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">内存与 JVM</h2>
            <p className="text-xs text-slate-500 dark:text-neutral-400">
              {totalMemoryMb && totalMemoryMb > 0
                ? `本机内存：${(totalMemoryMb / 1024).toFixed(1)} GB`
                : '本机内存：未知（按 8 GB 保守上限显示）'}
            </p>
          </div>
        </div>

        <div className="space-y-2">
          <div className="flex items-center justify-between">
            <label htmlFor="global-max-memory" className="text-sm text-slate-700 dark:text-neutral-300 font-semibold">最大内存</label>
            <div className="flex items-center gap-2">
              <input
                id="global-max-memory"
                type="number"
                min={MIN_MEMORY_MB}
                max={memoryCeilingMb}
                step={1}
                inputMode="numeric"
                value={maxMemoryDraft}
                onChange={(event) => setMaxMemoryDraft(event.currentTarget.value)}
                onBlur={(event) => saveMaxMemory(event.currentTarget.value)}
                onKeyDown={(event) => {
                  if (event.key === 'Enter') {
                    event.preventDefault();
                    saveMaxMemory(event.currentTarget.value);
                    event.currentTarget.blur();
                  }
                }}
                aria-label="最大内存（MB）"
                className="w-28 px-2 py-1 rounded-lg bg-slate-50 dark:bg-neutral-950 border border-slate-300 dark:border-neutral-600 font-mono text-slate-800 dark:text-neutral-200"
              />
              <span className="font-mono text-xs text-slate-500 dark:text-neutral-400">MB / {(memoryValueMb / 1024).toFixed(1)} GB</span>
            </div>
          </div>

          <input
            type="range"
            aria-label="调整最大内存"
            min={MIN_MEMORY_MB}
            max={memoryCeilingMb}
            step={256}
            value={memoryValueMb}
            onChange={(e) => setMaxMemoryDraft(e.currentTarget.value)}
            onPointerDown={(e) => {
              try { e.currentTarget.setPointerCapture(e.pointerId); } catch { /* 合成事件无真实指针时忽略 */ }
            }}
            onPointerUp={(e) => saveMaxMemory(e.currentTarget.value)}
            onBlur={(e) => {
              if (memoryKeySaveTimerRef.current !== null) {
                window.clearTimeout(memoryKeySaveTimerRef.current);
                memoryKeySaveTimerRef.current = null;
              }
              saveMaxMemory(e.currentTarget.value);
            }}
            onKeyUp={(e) => {
              const value = e.currentTarget.value;
              if (memoryKeySaveTimerRef.current !== null) window.clearTimeout(memoryKeySaveTimerRef.current);
              memoryKeySaveTimerRef.current = window.setTimeout(() => {
                memoryKeySaveTimerRef.current = null;
                saveMaxMemory(value);
              }, 300);
            }}
            className="w-full accent-emerald-500 cursor-pointer"
          />

          <div className="relative h-4">
            {memoryTicks.map((tick, index) => {
              const ratio = (tick.mb - MIN_MEMORY_MB) / Math.max(1, memoryCeilingMb - MIN_MEMORY_MB);
              const shift = index === 0 ? 'translateX(0)' : index === memoryTicks.length - 1 ? 'translateX(-100%)' : 'translateX(-50%)';
              return (
                <span key={tick.mb} className="absolute top-0 text-[11px] text-slate-400 dark:text-neutral-400 font-mono whitespace-nowrap" style={{ left: `${ratio * 100}%`, transform: shift }}>
                  {tick.label}
                </span>
              );
            })}
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-slate-100 dark:border-neutral-800 text-xs">
          <div>
            <label htmlFor="global-min-memory" className="text-sm text-slate-700 dark:text-neutral-200 font-semibold">内存分配下限（MB）</label>
            <p className="text-slate-500 dark:text-neutral-400">低于此值的内存设置会在启动时提高至此值。</p>
          </div>
          <input
            id="global-min-memory"
            type="number"
            min={512}
            max={Math.min(memoryCeilingMb, settings.maxMemoryMb)}
            step={1}
            value={minMemoryDraft}
            disabled={unsupported.has('minMemoryMb')}
            onChange={(event) => setMinMemoryDraft(event.currentTarget.value)}
            onBlur={(event) => saveMinMemory(event.currentTarget.value)}
            onKeyDown={(event) => { if (event.key === 'Enter') event.currentTarget.blur(); }}
            className="w-28 px-2 py-1 rounded-lg bg-slate-50 dark:bg-neutral-950 border border-slate-300 dark:border-neutral-600 font-mono text-slate-800 dark:text-neutral-200 disabled:opacity-50"
          />
        </div>
        {memoryError && <p role="alert" className="text-xs text-rose-600 dark:text-rose-400">{memoryError}</p>}

        <div className="space-y-2 pt-2 border-t border-slate-100 dark:border-neutral-800">
          <label className="text-sm font-semibold text-slate-700 dark:text-neutral-300 block">
            JVM 预设
            {unsupported.has('jvmPreset') && <span className="ml-2 font-normal text-amber-600 dark:text-amber-400">尚未支持（重启后不保留）</span>}
          </label>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
            {[
              { id: 'aikar' as const, name: "Aikar's Flags", desc: 'G1 调优，适合大内存与模组实例' },
              { id: 'zgc' as const, name: 'ZGC', desc: 'Java 11+；21~22 自动启用分代，低停顿' },
              { id: 'shenandoah' as const, name: 'Shenandoah', desc: 'Java 12+，需包含该 GC 的 OpenJDK' },
              { id: 'standard' as const, name: 'JVM 默认', desc: '不追加 GC 参数（Java 9+ 默认 G1）' },
            ].map((preset) => (
              <button key={preset.id} type="button" disabled={unsupported.has('jvmPreset')} onClick={() => selectJvmPreset(preset.id)}
                className={`p-3 rounded-xl border text-left transition-all cursor-pointer ${settings.jvmPreset === preset.id ? 'bg-emerald-500/15 border-emerald-500/50 text-emerald-800 dark:text-emerald-300 ring-1 ring-emerald-500/20 font-semibold' : 'bg-slate-50 dark:bg-neutral-950/40 border-slate-200 dark:border-neutral-700 hover:border-slate-300 dark:hover:border-neutral-700 text-slate-700 dark:text-neutral-300'}`}>
                <div className="text-xs font-bold">{preset.name}</div>
                <div className="text-[11px] text-slate-500 dark:text-neutral-400 mt-1">{preset.desc}</div>
              </button>
            ))}
          </div>
        </div>

        <div className="space-y-2 pt-2 border-t border-slate-100 dark:border-neutral-800">
          <label className="text-sm font-semibold text-slate-700 dark:text-neutral-300 block">旧版本 ARM 兼容（macOS）</label>
          <div className="grid grid-cols-3 gap-2">
            {[
              { id: 'auto' as const, name: '自动', desc: '按目标 Java 架构' },
              { id: 'on' as const, name: '强制开启', desc: '非 arm64 Java 拒绝启动' },
              { id: 'off' as const, name: '关闭', desc: '使用官方组件' },
            ].map((mode) => (
              <button key={mode.id} type="button" onClick={() => onSave({ ...settings, lwjgl2Arm64Mode: mode.id })}
                className={`p-3 rounded-xl border text-left transition-all cursor-pointer ${settings.lwjgl2Arm64Mode === mode.id ? 'bg-emerald-500/15 border-emerald-500/50 text-emerald-800 dark:text-emerald-300 ring-1 ring-emerald-500/20 font-semibold' : 'bg-slate-50 dark:bg-neutral-950/40 border-slate-200 dark:border-neutral-700 hover:border-slate-300 dark:hover:border-neutral-700 text-slate-700 dark:text-neutral-300'}`}>
                <div className="text-xs font-bold">{mode.name}</div>
                <div className="text-[11px] text-slate-500 dark:text-neutral-400 mt-1">{mode.desc}</div>
              </button>
            ))}
          </div>
          <p className="text-xs text-slate-500 dark:text-neutral-400">
            为 1.12.2 及更早版本补充 ARM 兼容组件（仅 macOS），文件存放在独立目录，不修改实例游戏文件。
          </p>
        </div>
      </div>

      <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 space-y-4 shadow-xs">
        <div className="flex items-center gap-2.5">
          <Monitor className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
          <div>
            <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">启动选项</h2>
            <p className="text-xs text-slate-500 dark:text-neutral-400">设置游戏窗口和启动器行为</p>
          </div>
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-2 gap-4 text-xs">
          {[
            { field: 'fullscreen' as const, label: '启动游戏时自动全屏模式运行' },
            { field: 'closeOnLaunch' as const, label: '游戏成功启动后最小化启动器主窗口' },
          ].map((item) => (
            <label key={item.field} className="flex items-center gap-2.5 text-slate-700 dark:text-neutral-300 cursor-pointer">
              <input type="checkbox" checked={settings[item.field]} disabled={unsupported.has(item.field)} onChange={(e) => onSave({ ...settings, [item.field]: e.target.checked })} className="accent-emerald-500" />
              <span>{item.label}{unsupported.has(item.field) && <em className="ml-1 not-italic text-amber-600 dark:text-amber-400">（尚未支持）</em>}</span>
            </label>
          ))}

          <label className="flex items-center gap-2.5 text-slate-700 dark:text-neutral-300 cursor-pointer">
            <input type="checkbox" checked={settings.skipFileCheck} disabled={unsupported.has('skipFileCheck')} onChange={(e) => onSave({ ...settings, skipFileCheck: e.target.checked })} className="accent-emerald-500" />
            <span title="开启后不再在启动前检查当前实例文件是否存在/大小不符，直接尝试启动；异常退出后的完整校验仍会执行">
              启动前跳过实例文件检查，直接尝试启动{unsupported.has('skipFileCheck') && <em className="ml-1 not-italic text-amber-600 dark:text-amber-400">（尚未支持）</em>}
            </span>
          </label>

          <div className="sm:col-span-2 flex flex-wrap items-center gap-3 pt-1 text-xs text-slate-700 dark:text-neutral-300">
            <span className="font-semibold">游戏窗口分辨率</span>
            <label className="flex items-center gap-1.5">
              <span className="text-slate-500 dark:text-neutral-400">宽</span>
              <input type="number" aria-label="游戏窗口宽度" min={320} max={7680} step={1} value={resolutionDraft.width} disabled={unsupported.has('resolutionWidth')} onChange={(e) => setResolutionDraft((prev) => ({ ...prev, width: e.target.value }))} onBlur={(e) => saveResolution('width', e.currentTarget.value)} className="w-24 px-2 py-1 rounded-lg bg-slate-50 dark:bg-neutral-950 border border-slate-300 dark:border-neutral-600 font-mono disabled:opacity-50" />
            </label>
            <label className="flex items-center gap-1.5">
              <span className="text-slate-500 dark:text-neutral-400">高</span>
              <input type="number" aria-label="游戏窗口高度" min={240} max={4320} step={1} value={resolutionDraft.height} disabled={unsupported.has('resolutionHeight')} onChange={(e) => setResolutionDraft((prev) => ({ ...prev, height: e.target.value }))} onBlur={(e) => saveResolution('height', e.currentTarget.value)} className="w-24 px-2 py-1 rounded-lg bg-slate-50 dark:bg-neutral-950 border border-slate-300 dark:border-neutral-600 font-mono disabled:opacity-50" />
            </label>
            {resolutionError && <p role="alert" className="w-full text-xs text-rose-500">{resolutionError}</p>}
          </div>

          <label className="flex items-center gap-2.5 text-slate-700 dark:text-neutral-300 cursor-pointer">
            <input type="checkbox" checked={settings.enableDiscordRPC} disabled={unsupported.has('enableDiscordRPC')} onChange={(e) => onSave({ ...settings, enableDiscordRPC: e.target.checked })} className="accent-emerald-500" />
            <span>启用 Discord Rich Presence 状态同步{unsupported.has('enableDiscordRPC') && <em className="ml-1 not-italic text-amber-600 dark:text-amber-400">（尚未支持）</em>}</span>
          </label>
        </div>
      </div>

      <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 space-y-4 shadow-xs">
        <div className="flex items-center gap-2.5">
          <Gamepad2 className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
          <div>
            <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">游戏内覆盖</h2>
            <p className="text-xs text-slate-500 dark:text-neutral-400">在游戏内显示悬浮面板，并集中设置开关与快捷键</p>
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="min-w-0 flex-1">
            <div className="text-xs font-semibold text-slate-800 dark:text-neutral-100 flex items-center gap-2">
              启用游戏内覆盖层
              {unsupported.has('inGameOverlay') && <em className="not-italic text-amber-600 dark:text-amber-400">（尚未支持）</em>}
            </div>
            <p className="text-xs text-slate-500 dark:text-neutral-400 mt-0.5">
              启动游戏后可在游戏内打开悬浮面板；支持 1.7.10 等 LWJGL2 旧版以及 1.13 及以上版本，26.4 及以上版本采用新的合成方式（实验性）。
            </p>
          </div>
          <button
            type="button"
            role="switch"
            aria-label="启用游戏内覆盖层"
            aria-checked={overlayActive}
            disabled={unsupported.has('inGameOverlay')}
            onClick={() => {
              if (overlayActive) {
                void onSave({ ...settings, inGameOverlay: false });
                return;
              }
              if (settings.inGameOverlayAcknowledged) {
                void onSave({ ...settings, inGameOverlay: true });
                return;
              }
              setPendingOverlayEnable(true);
            }}
            className={`relative inline-flex h-6 w-11 shrink-0 items-center rounded-full border transition-colors cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed ${
              overlayActive
                ? 'bg-emerald-500/85 border-emerald-400/60'
                : 'bg-slate-200 dark:bg-neutral-800 border-slate-300 dark:border-neutral-700'
            }`}
          >
            <span
              className={`inline-block h-4 w-4 rounded-full bg-white shadow transition-transform ${
                overlayActive ? 'translate-x-[22px]' : 'translate-x-[3px]'
              }`}
            />
          </button>
        </div>

        <div className="flex items-start gap-2 rounded-xl border border-amber-400/40 dark:border-amber-500/30 bg-amber-50/70 dark:bg-amber-500/5 px-3 py-2.5 text-xs leading-relaxed text-amber-800 dark:text-amber-200">
          <AlertTriangle className="w-4 h-4 shrink-0 mt-0.5" aria-hidden="true" />
          <p>
            开启后，启动器会在启动 Minecraft 时向游戏进程注入覆盖层组件（Java Agent），仅在内存中处理画面与快捷键，不会修改磁盘上的游戏文件。部分服务器规则或反作弊可能禁止此类修改，与部分模组也可能冲突；联机前请确认服务器规则。
          </p>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-3 pt-3 border-t border-slate-100 dark:border-neutral-800">
          <div className="min-w-0 flex-1">
            <div className="text-xs font-semibold text-slate-800 dark:text-neutral-100">打开 / 收起快捷键</div>
            <p className="text-xs text-slate-500 dark:text-neutral-400 mt-0.5">
              点击「修改快捷键」后按下新组合键，至少包含一个 Ctrl / Alt / Shift；Esc 取消。
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <HotkeyKeys hotkey={settings.inGameOverlayHotkey} />
            <button
              type="button"
              onClick={() => {
                setHotkeyError('');
                setListeningHotkey(true);
              }}
              aria-pressed={listeningHotkey}
              className={`px-3 py-1.5 rounded-lg text-xs font-semibold border transition-colors cursor-pointer ${
                listeningHotkey
                  ? 'bg-emerald-500/15 border-emerald-500/60 text-emerald-700 dark:text-emerald-300 ring-1 ring-emerald-500/30'
                  : 'bg-slate-50 dark:bg-neutral-950/60 border-slate-300 dark:border-neutral-700 text-slate-700 dark:text-neutral-200 hover:border-emerald-500/60 hover:text-emerald-700 dark:hover:text-emerald-300'
              }`}
            >
              {listeningHotkey ? '请按下新的快捷键…' : '修改快捷键'}
            </button>
            {settings.inGameOverlayHotkey !== DEFAULT_OVERLAY_HOTKEY && !listeningHotkey && (
              <button
                type="button"
                onClick={() => {
                  setHotkeyError('');
                  void onSave({ ...settings, inGameOverlayHotkey: DEFAULT_OVERLAY_HOTKEY });
                }}
                className="px-2 py-1.5 rounded-lg text-xs text-slate-500 dark:text-neutral-400 hover:text-emerald-700 dark:hover:text-emerald-300 cursor-pointer"
              >
                恢复默认
              </button>
            )}
          </div>
        </div>
        {hotkeyError && (
          <p role="alert" className="text-xs text-rose-600 dark:text-rose-400">
            {hotkeyError}
          </p>
        )}
      </div>
    </div>
    {pendingPreset && JVM_PRESET_NOTICES[pendingPreset] && (
      <ConfirmDialog
        title={JVM_PRESET_NOTICES[pendingPreset]!.title}
        message={JVM_PRESET_NOTICES[pendingPreset]!.message}
        confirmLabel={JVM_PRESET_NOTICES[pendingPreset]!.confirmLabel}
        cancelLabel="取消"
        onConfirm={() => {
          const preset = pendingPreset;
          setPendingPreset(null);
          void onSave({ ...settings, jvmPreset: preset });
        }}
        onCancel={() => setPendingPreset(null)}
      />
    )}
    {pendingOverlayEnable && (
      <ConfirmDialog
        title="启用游戏内覆盖层"
        message="开启后，启动器会在启动 Minecraft 时向游戏进程注入覆盖层组件（Java Agent），仅在内存中处理画面与快捷键，不会修改磁盘上的游戏文件。部分服务器规则或反作弊可能禁止此类修改，与部分模组也可能冲突。确认开启后，下次启动游戏时生效，可随时在设置中关闭。"
        confirmLabel="同意并启用"
        cancelLabel="暂不启用"
        onConfirm={() => {
          setPendingOverlayEnable(false);
          void onSave({ ...settings, inGameOverlay: true, inGameOverlayAcknowledged: true });
        }}
        onCancel={() => setPendingOverlayEnable(false)}
      />
    )}
    </>
  );
};
