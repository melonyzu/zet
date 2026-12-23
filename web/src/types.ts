export interface Session {
  user: { id: string; username: string };
  csrf_token: string;
  expires_at: string;
}
export interface Source {
  id: string; name: string; kind: 'blank' | 'folder' | 'git';
  location?: string; created_at: string; updated_at: string;
}
export interface SourceOption { kind: Source['kind']; location: string }
export interface Profile {
  id: string; name: string; provider: string; model?: string;
  execution: 'docker' | 'local'; timeout: string; test_only: boolean;
}
export interface Task {
  id: string; source_id: string; title: string; prompt?: string;
  branch?: string; base_commit?: string; created_at: string;
}
export type Status = 'queued' | 'starting' | 'running' | 'cancelling' | 'cancelled' | 'succeeded' | 'failed' | 'interrupted';
export interface Run {
  id: string; task_id: string; parent_run_id?: string; kind: 'agent' | 'test';
  profile_id: string; profile_name: string; provider: string; model?: string;
  execution: 'docker' | 'local'; status: Status; reason?: string;
  exit_code?: number; stopped: boolean; logs_truncated: boolean; last_seq: number;
  workspace_id?: string; queued_at: string; started_at?: string; finished_at?: string;
}
export interface TaskDetail { task: Task; runs: Run[] }
export interface RunEvent {
  run_id: string; seq: number; at: string; kind: 'state' | 'log';
  stream?: 'stdout' | 'stderr' | 'system'; text?: string; status?: Status;
}
export interface EventPage { items: RunEvent[]; next_after: number; run: Run }
export type StreamMessage = { type: 'run'; run: Run } | { type: 'event'; event: RunEvent };
export interface Branch { name: string; commit: string }
export interface Commit { id: string; committed_at: string; subject: string }
export interface Change { path: string; kind: 'added' | 'modified' | 'deleted'; before_size?: number; after_size?: number }
export interface FileRecord { path: string; size: number; executable: boolean }
export interface FilePage { items: FileRecord[]; total: number; next_offset: number }
export interface Diff { path: string; kind: string; binary: boolean; patch: string }
export interface Preview { path: string; size: number; binary: boolean; text?: string }
export interface Result { digest: string; commit?: string; captured_at: string; file_count: number }
export interface MergePreview { candidate: string; target: string; target_ref: string; tree?: string; conflict: boolean; approved_commit?: string }
export interface Workspace { id: string; cleaned_at?: string }
