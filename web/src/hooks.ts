import { useCallback, useEffect, useState } from 'react';
import { api, errorMessage } from './api';
import { nextEvent, terminal } from './model';
import type { EventPage, RunEvent, Session, StreamMessage } from './types';

export function useLoad<T>(key: string, load: (signal: AbortSignal) => Promise<T>, interval = 0) {
  const [state, setState] = useState<{ key: string; value?: T; error?: string }>({ key });
  const [revision, setRevision] = useState(0);
  const refresh = useCallback(() => setRevision(n => n + 1), []);
  useEffect(() => {
    const ctrl = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    const fetchValue = async () => {
      try {
        const value = await load(ctrl.signal);
        if (!ctrl.signal.aborted) setState({ key, value });
      } catch (err) {
        if (!ctrl.signal.aborted) setState(s => ({ key, value: s.key === key ? s.value : undefined, error: errorMessage(err) }));
      } finally {
        if (interval && !ctrl.signal.aborted) timer = setTimeout(fetchValue, interval);
      }
    };
    void fetchValue();
    return () => { ctrl.abort(); clearTimeout(timer); };
    // The caller changes key when any loader input changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, revision, interval]);
  return { ...(state.key === key ? state : { key }), refresh };
}

export function useLogs(id: string, session: Session) {
  const [state, setState] = useState<{ id: string; events: RunEvent[]; connection: string }>({ id, events: [], connection: 'Connecting' });
  useEffect(() => {
    let cursor = 0, done = false, complete = false;
    let buffer: RunEvent[] = [];
    let socket: WebSocket | undefined;
    let timer: ReturnType<typeof setTimeout>;
    const ctrl = new AbortController();
    const publish = (connection: string) => {
      if (!done) setState({ id, events: buffer.slice(), connection });
    };
    const ingest = (event: RunEvent) => {
      if (!nextEvent(cursor, event)) return;
      cursor = event.seq;
      buffer.push(event);
    };
    const poll = async () => {
      if (done || complete) return;
      try {
        const page = await api<EventPage>(`/runs/${id}/events?after=${cursor}`, { signal: ctrl.signal });
        for (const event of page.items) ingest(event);
        complete = terminal(page.run.status) && cursor >= page.run.last_seq;
        publish(complete ? 'Complete' : 'Polling');
        if (!complete) timer = setTimeout(poll, page.items.length === 100 ? 30 : 1000);
      } catch {
        if (!done) { publish('Offline · retrying'); timer = setTimeout(poll, 1800); }
      }
    };
    setState({ id, events: [], connection: 'Connecting' });
    const scheme = location.protocol === 'https:' ? 'wss:' : 'ws:';
    try {
      socket = new WebSocket(`${scheme}//${location.host}/api/v1/runs/${id}/stream?after=0`);
      socket.onopen = () => { socket?.send(JSON.stringify({ csrf_token: session.csrf_token })); publish('Live'); };
      socket.onmessage = ({ data }) => {
        if (done) return;
        try {
          const message = JSON.parse(String(data)) as StreamMessage;
          if (message.type === 'event') ingest(message.event);
          if (message.type === 'run' && terminal(message.run.status) && cursor >= message.run.last_seq) complete = true;
          publish(complete ? 'Complete' : 'Live');
        } catch { socket?.close(); }
      };
      socket.onerror = () => socket?.close();
      socket.onclose = () => { if (!done && !complete) { publish('Reconnecting'); void poll(); } };
    } catch { void poll(); }
    return () => { done = true; ctrl.abort(); clearTimeout(timer); socket?.close(); };
  }, [id, session.csrf_token]);
  return state.id === id ? state : { id, events: [], connection: 'Connecting' };
}
