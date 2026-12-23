import type { Run, RunEvent, Status } from './types.ts';

export const terminal = (status: Status) => ['cancelled', 'succeeded', 'failed', 'interrupted'].includes(status);
export const reviewable = (run: Run) => terminal(run.status) && run.stopped && !!run.workspace_id;
export function duration(run: Pick<Run, 'started_at' | 'finished_at'>, now = Date.now()): string {
  if (!run.started_at) return '—';
  const seconds = Math.max(0, Math.floor(((run.finished_at ? Date.parse(run.finished_at) : now) - Date.parse(run.started_at)) / 1000));
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor(seconds / 60) % 60;
  return hours ? `${hours}h ${minutes}m` : minutes ? `${minutes}m ${seconds % 60}s` : `${seconds}s`;
}
export function nextEvent(last: number, event: RunEvent): boolean {
  if (event.seq <= last) return false;
  if (event.seq !== last + 1) throw new Error('Event sequence gap');
  return true;
}
export function diffClass(line: string): string {
  if (line.startsWith('@@')) return 'hunk';
  if (line.startsWith('+++ ') || line.startsWith('--- ')) return 'meta';
  if (line.startsWith('+')) return 'added';
  if (line.startsWith('-')) return 'deleted';
  return '';
}
