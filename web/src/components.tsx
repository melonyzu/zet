import { useEffect, useRef, useState, type ReactNode } from 'react';
import { duration } from './model';
import type { Run, Status } from './types';

export function Brand() { return <span className="brand"><span className="brand-mark" aria-hidden="true">Z</span> Zet</span> }
export function StatusLabel({ status }: { status: Status }) {
  return <span className={'status status-' + status}><span className="status-dot" aria-hidden="true" />{status}</span>;
}
export function Elapsed({ run }: { run: Run }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => { if (run.finished_at || !run.started_at) return; const id = setInterval(() => setNow(Date.now()), 1000); return () => clearInterval(id); }, [run.started_at, run.finished_at]);
  return <span className="mono">{duration(run, now)}</span>;
}
export function ErrorNote({ message, retry }: { message?: string; retry?: () => void }) {
  if (!message) return null;
  return <div className="notice error" role="alert">{message}{retry && <button type="button" onClick={retry}>Retry</button>}</div>;
}
export function Empty({ title, children }: { title: string; children?: ReactNode }) {
  return <div className="empty"><h2>{title}</h2>{children && <div>{children}</div>}</div>;
}
export function Dialog({ title, close, children }: { title: string; close: () => void; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => { ref.current?.showModal(); return () => { ref.current?.close(); }; }, []);
  return <dialog ref={ref} onCancel={e => { e.preventDefault(); close(); }} aria-label={title}>
    <header className="dialog-head"><h2>{title}</h2><button type="button" className="quiet" onClick={close} aria-label="Close dialog">×</button></header>
    {children}
  </dialog>;
}
