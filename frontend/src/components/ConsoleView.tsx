import React, { useState, useRef, useEffect } from 'react';
import {
  Terminal,
  Copy,
  Trash2,
  Search,
  RefreshCw,
  Loader2,
  Check,
  AlertCircle,
  FolderOpen,
  ArrowDown
} from 'lucide-react';
import { Instance } from '../types/launcher';
import { useGameLog } from '../hooks/useGameLog';
import { useGameLogHistoryFiles, useGameLogHistoryPage } from '../hooks/useGameLogHistory';
import {
  GAME_LOG_FILTER_LEVELS,
  formatHistoryFileLabel
} from '../utils/gameLogFormat';

export interface ConsoleViewProps {
  currentInstance: Instance;
  launchId: string;
  /** 游戏是否处于活动运行流程；仅有历史 launchId 不代表正在运行。 */
  isRunning?: boolean;
  /** 打开游戏日志目录（文件管理器）；不传时隐藏对应按钮。 */
  onOpenLogFolder?: () => void;
}

export const ConsoleView: React.FC<ConsoleViewProps> = ({
  currentInstance,
  launchId,
  isRunning = false,
  onOpenLogFolder
}) => {
  const [filterLevel, setFilterLevel] = useState<string>('ALL');
  const [searchQuery, setSearchQuery] = useState('');
  const [autoScroll, setAutoScroll] = useState(true);
  /** 暂停自动滚动后新到的日志条数，显示在“回到底部”按钮上。 */
  const [unseenCount, setUnseenCount] = useState(0);
  /** 复制结果反馈：null 无反馈，copied 成功，error 失败。 */
  const [copyStatus, setCopyStatus] = useState<'copied' | 'error' | null>(null);
  const [copiedCount, setCopiedCount] = useState(0);
  const copyTimerRef = useRef<number | null>(null);
  useEffect(() => () => {
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
  }, []);

  /** 有 launchId 时看实时/最近一次运行的通道，否则回看落盘的历史日志。 */
  const liveMode = launchId !== '';
  const gameLog = useGameLog(launchId);

  const historyEnabled = !liveMode;
  const historyFiles = useGameLogHistoryFiles(historyEnabled);
  const [historyName, setHistoryName] = useState('');

  /** 历史日志列表变化后，保持选中项有效（失效时回退到最新的一份）。 */
  useEffect(() => {
    if (!historyEnabled) {
      setHistoryName('');
      return;
    }
    if (historyFiles.loading) return;
    if (historyFiles.files.length === 0) {
      setHistoryName('');
      return;
    }
    if (!historyFiles.files.some((file) => file.name === historyName)) {
      setHistoryName(historyFiles.files[0].name);
    }
  }, [historyEnabled, historyFiles.loading, historyFiles.files, historyName]);

  const historyPage = useGameLogHistoryPage(historyName, historyEnabled);

  const logs = liveMode ? gameLog.entries : historyPage.entries;
  const loading = liveMode ? gameLog.loading : historyPage.loading;
  const loadingMore = liveMode ? gameLog.loadingMore : historyPage.loadingMore;
  const error = liveMode ? gameLog.error : (historyFiles.error ?? historyPage.error);
  const droppedLines = liveMode ? gameLog.droppedLines : 0;
  const hasMore = liveMode ? gameLog.hasMore : historyPage.hasMore;
  const totalLines = liveMode ? gameLog.totalLines : historyPage.totalLines;
  const refreshBusy = liveMode ? gameLog.loading : (historyFiles.loading || historyPage.loading);

  const selectedHistoryFile = historyFiles.files.find((file) => file.name === historyName) ?? null;

  const logEndRef = useRef<HTMLDivElement>(null);
  const scrollContainerRef = useRef<HTMLDivElement>(null);
  const previousLogCountRef = useRef(0);

  /** 贴到底部；部分内嵌浏览器环境没有 scrollIntoView，调用前先判断。 */
  const scrollToBottom = () => {
    const end = logEndRef.current;
    if (end && typeof end.scrollIntoView === 'function') {
      end.scrollIntoView({ block: 'end' });
    }
  };

  /** 切换实时/历史或切换历史文件时，恢复自动滚动并清空提示。 */
  useEffect(() => {
    setAutoScroll(true);
    setUnseenCount(0);
    previousLogCountRef.current = 0;
  }, [liveMode, historyName]);

  // 新日志到达：勾选自动滚动时即时贴到底部；用户上翻暂停后改为累计新日志数。
  useEffect(() => {
    const previous = previousLogCountRef.current;
    previousLogCountRef.current = logs.length;
    if (logs.length === 0) {
      setUnseenCount(0);
      return;
    }
    if (autoScroll) {
      setUnseenCount(0);
      scrollToBottom();
      return;
    }
    const appended = logs.length - previous;
    if (appended > 0) {
      setUnseenCount((value) => value + appended);
    }
  }, [logs, autoScroll]);

  /** 用户向上翻看旧日志时暂停自动滚动，避免新日志到达后被拽回底部。 */
  const handleScroll = () => {
    const container = scrollContainerRef.current;
    if (!container || !autoScroll) return;
    const distanceToBottom = container.scrollHeight - container.scrollTop - container.clientHeight;
    if (distanceToBottom > 48) {
      setAutoScroll(false);
    }
  };

  const jumpToBottom = () => {
    setAutoScroll(true);
    setUnseenCount(0);
    scrollToBottom();
  };

  const filteredLogs = logs.filter((log) => {
    const matchesLevel = filterLevel === 'ALL' || log.level === filterLevel;
    const query = searchQuery.toLowerCase();
    const matchesSearch =
      log.message.toLowerCase().includes(query) ||
      log.source.toLowerCase().includes(query);
    return matchesLevel && matchesSearch;
  });

  const reloadLogs = () => {
    if (liveMode) {
      void gameLog.reload();
      return;
    }
    historyFiles.reload();
    historyPage.reload();
  };

  const loadOlderLogs = () => {
    if (liveMode) {
      void gameLog.loadOlder();
      return;
    }
    void historyPage.loadOlder();
  };

  const copyVisibleLogs = async () => {
    const text = filteredLogs.map(l => `[${l.timestamp}] [${l.source}/${l.level}]: ${l.message}`).join('\n');
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    try {
      await navigator.clipboard.writeText(text);
      setCopiedCount(filteredLogs.length);
      setCopyStatus('copied');
    } catch {
      setCopyStatus('error');
    }
    copyTimerRef.current = window.setTimeout(() => {
      copyTimerRef.current = null;
      setCopyStatus(null);
    }, 2000);
  };

  const loadedSuffix = totalLines > logs.length ? ` / 共 ${totalLines} 条` : '';
  const subtitle = liveMode
    ? `${currentInstance.name} · ${isRunning ? '运行中' : '最近一次运行'} · 已加载 ${logs.length} 条${loadedSuffix}`
      + (droppedLines > 0 ? ` · 已丢弃 ${droppedLines} 行` : '')
      + (error ? ` · ${error}` : '')
    : selectedHistoryFile
      ? `历史日志 · ${formatHistoryFileLabel(selectedHistoryFile)} · 已加载 ${logs.length} 条${loadedSuffix}`
        + (error ? ` · ${error}` : '')
      : `历史日志${error ? ` · ${error}` : ''}`;

  return (
    <div className="flex-1 bg-slate-100 dark:bg-neutral-950 flex flex-col overflow-hidden transition-colors duration-150">
      {/* Top Console Toolbar */}
      <div className="h-14 px-6 border-b border-slate-200 dark:border-neutral-700 flex items-center justify-between gap-4 bg-white dark:bg-neutral-900 shrink-0">
        <div className="flex items-center gap-3 min-w-0">
          <div className="w-8 h-8 rounded-lg bg-emerald-500/15 border border-emerald-500/30 flex items-center justify-center text-emerald-600 dark:text-emerald-400 shrink-0">
            <Terminal className="w-4 h-4" />
          </div>
          <div className="min-w-0">
            <h1 className="text-sm font-bold text-slate-900 dark:text-neutral-100 flex items-center gap-2">
              <span>{liveMode ? '游戏运行日志' : '游戏运行日志（历史）'}</span>
              {liveMode && (
                <span className={`w-2 h-2 rounded-full ${isRunning ? 'bg-emerald-500 animate-pulse' : 'bg-neutral-500'}`}></span>
              )}
            </h1>
            <p className="text-xs text-slate-500 dark:text-neutral-400 truncate" title={subtitle}>
              {subtitle}
            </p>
          </div>
        </div>

        {/* Action buttons */}
        <div className="flex items-center gap-2 shrink-0">
          {/* 刷新日志：重新查询后端日志子系统 / 历史日志列表 */}
          <button
            type="button"
            onClick={reloadLogs}
            disabled={refreshBusy}
            className="px-3.5 py-1.5 rounded-lg bg-emerald-500/15 hover:bg-emerald-500/25 border border-emerald-500/30 text-emerald-800 dark:text-emerald-300 font-bold text-xs flex items-center gap-1.5 transition-all shadow-xs cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${refreshBusy ? 'animate-spin' : ''}`} />
            <span>{refreshBusy ? '读取中…' : '刷新日志'}</span>
          </button>

          {onOpenLogFolder && (
            <button
              type="button"
              onClick={onOpenLogFolder}
              className="p-1.5 rounded-lg bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 text-slate-600 dark:text-neutral-300 hover:text-slate-900 dark:hover:text-white transition-colors cursor-pointer"
              title="打开游戏日志文件夹"
              aria-label="打开游戏日志文件夹"
            >
              <FolderOpen className="w-3.5 h-3.5" />
            </button>
          )}

          <div className="h-4 w-px bg-slate-200 dark:bg-neutral-800" />

          {/* Copy Logs：复制当前筛选后的列表 */}
          <button
            type="button"
            onClick={() => void copyVisibleLogs()}
            className="p-1.5 rounded-lg bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 text-slate-600 dark:text-neutral-300 hover:text-slate-900 dark:hover:text-white transition-colors cursor-pointer disabled:opacity-50"
            title={copyStatus === 'copied'
              ? `已复制 ${copiedCount} 条日志`
              : copyStatus === 'error'
                ? '复制失败，请重试'
                : `复制当前列表中的 ${filteredLogs.length} 条日志`}
            aria-label={copyStatus === 'copied'
              ? `已复制 ${copiedCount} 条日志`
              : copyStatus === 'error'
                ? '复制失败'
                : `复制当前列表中的 ${filteredLogs.length} 条日志`}
            disabled={filteredLogs.length === 0}
          >
            {copyStatus === 'copied'
              ? <Check className="w-3.5 h-3.5 text-emerald-500" />
              : copyStatus === 'error'
                ? <AlertCircle className="w-3.5 h-3.5 text-rose-500" />
                : <Copy className="w-3.5 h-3.5" />}
          </button>
          <span role="status" aria-live="polite" className={`text-xs ${copyStatus === 'error' ? 'text-rose-500' : 'text-emerald-600 dark:text-emerald-400'}`}>
            {copyStatus === 'copied' ? `已复制 ${copiedCount} 条日志` : copyStatus === 'error' ? '复制失败' : ''}
          </span>

          {/* 只清空当前界面；后端 game-*.log 不会被删除。仅实时模式可用。 */}
          {liveMode && (
            <button
              type="button"
              onClick={gameLog.clear}
              className="p-1.5 rounded-lg bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 text-slate-600 dark:text-neutral-300 hover:text-slate-900 dark:hover:text-white transition-colors cursor-pointer"
              title="清空当前显示（不会删除已保存的游戏日志）"
              aria-label="清空当前显示"
            >
              <Trash2 className="w-3.5 h-3.5" />
            </button>
          )}
        </div>
      </div>

      {/* Filter and Search Sub-bar */}
      <div className="px-6 py-2 border-b border-slate-200 dark:border-neutral-700/80 bg-slate-50 dark:bg-neutral-900/30 flex items-center justify-between gap-3 text-xs shrink-0">
        <div className="flex items-center gap-1.5 min-w-0">
          {!liveMode && historyFiles.files.length > 0 && (
            <select
              aria-label="选择历史日志文件"
              value={historyName}
              onChange={(e) => setHistoryName(e.target.value)}
              className="mr-2 max-w-56 px-2 py-1 rounded bg-white dark:bg-neutral-950 border border-slate-200 dark:border-neutral-700 text-xs text-slate-700 dark:text-neutral-200 focus:outline-none focus:border-emerald-500 cursor-pointer"
            >
              {historyFiles.files.map((file) => (
                <option key={file.name} value={file.name}>
                  {formatHistoryFileLabel(file)}
                </option>
              ))}
            </select>
          )}
          {['ALL', ...GAME_LOG_FILTER_LEVELS].map((lvl) => (
            <button
              key={lvl}
              type="button"
              onClick={() => setFilterLevel(lvl)}
              className={`px-2.5 py-1 rounded text-xs font-mono transition-colors cursor-pointer ${
                filterLevel === lvl
                  ? 'bg-slate-200 dark:bg-neutral-800 text-slate-900 dark:text-neutral-100 font-bold border border-slate-300 dark:border-neutral-700'
                  : 'text-slate-500 dark:text-neutral-400 hover:text-slate-900 dark:hover:text-neutral-300'
              }`}
            >
              {lvl}
            </button>
          ))}
        </div>

        <div className="flex items-center gap-4 shrink-0">
          <div className="relative w-48">
            <Search className="w-3 h-3 text-slate-400 dark:text-neutral-400 absolute left-2.5 top-1/2 -translate-y-1/2" />
            <input
              type="text"
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              placeholder="搜索日志文本…"
              aria-label="搜索日志文本"
              className="w-full pl-7 pr-3 py-1 bg-white dark:bg-neutral-950 border border-slate-200 dark:border-neutral-700 rounded text-xs text-slate-800 dark:text-neutral-200 focus:outline-none focus:border-emerald-500"
            />
          </div>

          <label className="flex items-center gap-1.5 text-slate-600 dark:text-neutral-400 text-xs cursor-pointer">
            <input
              type="checkbox"
              checked={autoScroll}
              onChange={(e) => setAutoScroll(e.target.checked)}
              className="accent-emerald-500"
            />
            <span>自动滚动到底部</span>
          </label>
        </div>
      </div>

      {/* Terminal Output Area */}
      <div className="relative flex-1 min-h-0 flex">
        <div
          ref={scrollContainerRef}
          onScroll={handleScroll}
          role="log"
          aria-label="游戏日志输出"
          className="flex-1 overflow-y-auto p-4 bg-neutral-950 font-mono text-xs select-text space-y-1"
        >
          {hasMore && (
            <div className="flex justify-center pb-2">
              <button
                type="button"
                onClick={loadOlderLogs}
                disabled={loadingMore}
                className="px-3 py-1.5 rounded-lg bg-neutral-900 hover:bg-neutral-800 border border-neutral-700 text-neutral-300 text-xs font-sans flex items-center gap-1.5 disabled:opacity-50 cursor-pointer"
              >
                {loadingMore && <Loader2 className="w-3 h-3 animate-spin" />}
                <span>{loadingMore ? '读取更早日志…' : '加载更早日志'}</span>
              </button>
            </div>
          )}

          {filteredLogs.map((log) => {
            let levelColor = 'text-neutral-400';
            if (log.level === 'DEBUG') levelColor = 'text-sky-400';
            if (log.level === 'INFO') levelColor = 'text-emerald-400';
            if (log.level === 'WARN') levelColor = 'text-amber-400';
            if (log.level === 'ERROR') levelColor = 'text-red-400 font-semibold';
            if (log.level === 'FATAL') levelColor = 'text-rose-500 font-bold bg-rose-500/10 px-1 rounded';

            return (
              <div key={log.id} className="leading-relaxed hover:bg-neutral-900/60 px-2 py-0.5 rounded flex items-start gap-2">
                <span className="text-neutral-400 select-none shrink-0 font-mono text-xs">
                  [{log.timestamp}]
                </span>
                <span className="text-neutral-400 shrink-0 font-mono text-xs">
                  [{log.source}/{log.level}]
                </span>
                <span className={`${levelColor} break-all flex-1`}>{log.message}</span>
              </div>
            );
          })}

          {filteredLogs.length === 0 && (
            <div className="text-center py-16 text-neutral-400">
              {loading || historyFiles.loading
                ? '正在读取游戏日志…'
                : error
                  ? error
                  : !liveMode && historyFiles.files.length === 0
                    ? '还没有保存的历史日志。启动一次游戏后，最近几次运行的日志会保留在这里。'
                    : logs.length > 0
                      ? '没有符合筛选条件的日志'
                      : '暂无日志内容'}
            </div>
          )}

          <div ref={logEndRef} />
        </div>

        {!autoScroll && logs.length > 0 && (
          <button
            type="button"
            onClick={jumpToBottom}
            className="absolute bottom-4 right-6 px-3 py-1.5 rounded-full bg-emerald-500 text-neutral-950 text-xs font-bold shadow-lg hover:bg-emerald-400 transition-colors flex items-center gap-1.5 cursor-pointer"
          >
            <ArrowDown className="w-3.5 h-3.5" />
            <span>{unseenCount > 0 ? `${unseenCount} 条新日志 · 回到底部` : '回到底部'}</span>
          </button>
        )}
      </div>
    </div>
  );
};
