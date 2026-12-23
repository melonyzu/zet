import type { Session, Task } from './types';

export class APIError extends Error {
  constructor(public status: number, public code: string, message: string) {
    super(message);
  }
}
export async function api<T>(path: string, options: { method?: 'POST'; body?: unknown; csrf?: string; signal?: AbortSignal } = {}): Promise<T> {
  const headers = new Headers({ Accept: 'application/json' });
  if (options.body !== undefined) headers.set('Content-Type', 'application/json');
  if (options.csrf) headers.set('X-CSRF-Token', options.csrf);
  const response = await fetch('/api/v1' + path, {
    method: options.method ?? 'GET', headers, credentials: 'same-origin', signal: options.signal,
    body: options.body === undefined ? undefined : JSON.stringify(options.body),
    cache: 'no-store',
  });
  const payload = await response.json().catch(() => null);
  if (!response.ok) {
    if (response.status === 401 && !path.startsWith('/auth/')) window.dispatchEvent(new Event('zet-session-ended'));
    throw new APIError(response.status, payload?.error?.code ?? 'request_failed', payload?.error?.message ?? `Request failed (${response.status})`);
  }
  return payload.data as T;
}
export function post<T>(session: Session, path: string, body?: unknown): Promise<T> {
  return api<T>(path, { method: 'POST', csrf: session.csrf_token, body });
}
export async function listTasks(signal: AbortSignal): Promise<Task[]> {
  const first = await api<Task[]>('/tasks?limit=100', { signal });
  if (first.length < 100) return first;
  return first.concat(await api<Task[]>('/tasks?limit=100&offset=100', { signal }));
}
export const errorMessage = (err: unknown) => err instanceof Error ? err.message : 'Request failed';
