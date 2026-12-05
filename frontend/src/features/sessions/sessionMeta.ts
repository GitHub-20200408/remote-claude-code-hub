import type { SessionState } from '../../services/api/client'

export const sessionStateLabels: Record<SessionState, string> = {
  creating: '创建中',
  running: '运行中',
  stopping: '停止中',
  stopped: '已停止',
  exited: '已退出',
  failed: '失败',
  unknown: '未知',
}

export function sessionStateTone(state: SessionState): 'neutral' | 'success' | 'warning' | 'danger' {
  if (state === 'running') return 'success'
  if (state === 'failed') return 'danger'
  if (state === 'creating' || state === 'stopping' || state === 'unknown') return 'warning'
  return 'neutral'
}

export function canOpenSession(state: SessionState): boolean {
  return state === 'running' || state === 'unknown'
}

export function canRestartSession(state: SessionState): boolean {
  return state === 'stopped' || state === 'exited' || state === 'failed'
}

export function canStopSession(state: SessionState): boolean {
  return state === 'creating' || state === 'running' || state === 'stopping' || state === 'unknown'
}
