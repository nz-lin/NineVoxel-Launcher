/**
 * 内容安装任务面板：展示真实阶段/进度、失败原因，并提供取消与重试入口。
 *
 * 组件本身不轮询也不订阅事件：任务状态由 useContentTasks 提供，保持展示层
 * 与传输层解耦，便于单元测试取消/重试交互。
 */
import React from 'react'
import { RotateCcw, X } from 'lucide-react'
import type { ContentTask } from '../types/content'

interface ContentTaskPanelProps {
  tasks: ContentTask[]
  /** 取消排队中或运行中的任务；最终状态由后端确认。 */
  onCancel: (task: ContentTask) => void
  /** 重试失败或已取消的任务。 */
  onRetry: (task: ContentTask) => void
}

const PHASE_LABELS: Record<string, string> = {
  resolving: '准备安装',
  checking_dependencies: '准备安装',
  downloading: '下载文件',
  verifying: '校验文件',
  writing: '安装文件',
  committing: '完成安装',
  completed: '已完成',
}

/** 把任务快照转为面向用户的一行状态说明。 */
export function taskStatusLabel(task: ContentTask): string {
  if (task.status === 'success') return '已完成'
  if (task.status === 'cancelled') return '已取消'
  if (task.status === 'failed') return '失败'
  const phase = PHASE_LABELS[task.phase] ?? task.phase
  return task.total > 0 ? `${phase} ${task.current}/${task.total}` : phase
}

export const ContentTaskPanel: React.FC<ContentTaskPanelProps> = ({ tasks, onCancel, onRetry }) => {
  if (tasks.length === 0) return null
  return (
    <div className="space-y-2" aria-label="内容安装任务">
      {tasks.slice().reverse().map((task) => {
        const active = task.status === 'queued' || task.status === 'running'
        const ratio = task.total > 0 ? Math.min(1, task.current / task.total) : 0
        return (
          <div key={task.taskId} className="p-3 rounded-xl bg-white dark:bg-neutral-900/60 border border-slate-200 dark:border-neutral-800 text-xs">
            <div className="flex items-center justify-between gap-3">
              <div className="min-w-0">
                {/* 优先显示后端解析的项目标题；解析前或失败时回退到项目 ID。 */}
                <span
                  className="font-semibold text-slate-800 dark:text-neutral-200"
                  title={task.projectTitle ? task.projectId : undefined}
                >
                  {task.projectTitle?.trim() || task.projectId}
                </span>
                <span className="ml-2 font-mono text-[11px] text-slate-500 dark:text-neutral-400">{taskStatusLabel(task)}</span>
                {task.status === 'failed' && task.error && (
                  <span className="ml-2 text-rose-600 dark:text-rose-400">{task.error}</span>
                )}
              </div>
              <div className="flex items-center gap-1.5 shrink-0">
                {active && (
                  <button
                    type="button"
                    onClick={() => onCancel(task)}
                    className="px-2 py-1 rounded-lg bg-slate-100 dark:bg-neutral-800 text-slate-600 dark:text-neutral-300 hover:bg-rose-500/10 hover:text-rose-600 text-[11px] flex items-center gap-1 cursor-pointer"
                  >
                    <X className="w-3 h-3" /> 取消
                  </button>
                )}
                {!active && task.status !== 'success' && (
                  <button
                    type="button"
                    onClick={() => onRetry(task)}
                    className="px-2 py-1 rounded-lg bg-slate-100 dark:bg-neutral-800 text-slate-600 dark:text-neutral-300 hover:bg-emerald-500/10 hover:text-emerald-700 text-[11px] flex items-center gap-1 cursor-pointer"
                  >
                    <RotateCcw className="w-3 h-3" /> 重试
                  </button>
                )}
              </div>
            </div>
            {active && (
              <div className="mt-2 h-1.5 rounded-full bg-slate-100 dark:bg-neutral-800 overflow-hidden">
                <div
                  className="h-full bg-emerald-500 transition-all"
                  style={{ width: `${Math.max(4, Math.round(ratio * 100))}%` }}
                />
              </div>
            )}
          </div>
        )
      })}
    </div>
  )
}
