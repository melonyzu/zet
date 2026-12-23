import { useEffect, useState, type FormEvent } from 'react';
import { api, APIError, errorMessage, listTasks, post } from './api';
import { Brand, Empty, ErrorNote, StatusLabel } from './components';
import { AddSource, NewTask } from './forms';
import { useLoad } from './hooks';
import { Comparison, RunPanel } from './review';
import type { Profile, Session, Source, TaskDetail } from './types';

export function App() {
  const [session, setSession] = useState<Session | null>();
  const [error, setError] = useState('');
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const ctrl = new AbortController();
    api<Session>('/auth/session', { signal: ctrl.signal }).then(setSession).catch(err => {
      if (ctrl.signal.aborted) return;
      if (err instanceof APIError && err.status === 401) setSession(null);
      else setError(errorMessage(err));
    });
    const ended = () => setSession(null);
    window.addEventListener('zet-session-ended', ended);
    return () => { ctrl.abort(); window.removeEventListener('zet-session-ended', ended); };
  }, [revision]);
  if (session === undefined) return <main className="login-wrap"><Brand /><ErrorNote message={error} retry={() => {setError('');setRevision(n=>n+1);}} />{!error && <p>Connecting to Zet…</p>}</main>;
  if (!session) return <Login onLogin={setSession} />;
  return <Workspace session={session} logout={() => setSession(null)} />;
}
function Login({ onLogin }: { onLogin: (session: Session) => void }) {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');
  const login = async (e: FormEvent) => {
    e.preventDefault(); setPending(true); setError('');
    try {
      const { csrf_token } = await api<{ csrf_token: string }>('/auth/csrf');
      onLogin(await api<Session>('/auth/login', { method:'POST', csrf: csrf_token, body: { username, password } }));
    } catch (err) { setError(errorMessage(err)); } finally { setPending(false); }
  };
  return <main className="login-wrap"><Brand /><form className="login-form form" onSubmit={login}>
    <h1>Sign in to Zet</h1>
    <label>Username<input autoFocus autoComplete="username" required value={username} onChange={e => setUsername(e.target.value)} /></label>
    <label>Password<input type="password" autoComplete="current-password" required value={password} onChange={e => setPassword(e.target.value)} /></label>
    <ErrorNote message={error} /><button className="primary" disabled={pending}>{pending ? 'Signing in…' : 'Sign in'}</button>
    <p className="hint">Initial accounts are created locally with <code>zet init-user</code>.</p>
  </form></main>;
}
function Workspace({ session, logout }: { session: Session; logout: () => void }) {
  const sources = useLoad('sources', signal => api<Source[]>('/sources', { signal }));
  const profiles = useLoad('profiles', signal => api<Profile[]>('/agents', { signal }));
  const tasks = useLoad('tasks', listTasks, 3000);
  const [sourceId, setSourceId] = useState('');
  const [taskId, setTaskId] = useState('');
  const [runId, setRunId] = useState('');
  const [compare, setCompare] = useState(false);
  const [dialog, setDialog] = useState<'source' | 'task'>();
  const [navOpen, setNavOpen] = useState(false);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const source = sources.value?.find(s => s.id === sourceId);
  const filtered = (tasks.value ?? []).filter(t => !sourceId || t.source_id === sourceId);
  const effectiveTask = taskId || filtered[0]?.id || '';
  const detail = useLoad(effectiveTask, signal => effectiveTask ? api<TaskDetail>(`/tasks/${effectiveTask}`,{signal}) : Promise.resolve(null), 1000);
  const focusedRun = detail.value?.runs.find(r => r.id === runId) ?? detail.value?.runs[0];
  const activeSource = sources.value?.find(s => s.id === detail.value?.task.source_id) ?? source;
  const selectTask = (id: string) => { setTaskId(id); setRunId(''); setCompare(false); setNavOpen(false); };
  const selectRun = (id: string) => { setRunId(id); setCompare(false); };
  const refresh = () => { detail.refresh(); tasks.refresh(); };
  const fetchSource = async () => {
    if (!source) return;
    setBusy(true); setError('');
    try { await post(session, `/sources/${source.id}/fetch`); sources.refresh(); } catch (err) { setError(errorMessage(err)); } finally { setBusy(false); }
  };
  const signout = async () => { try { await post(session, '/auth/logout'); logout(); } catch (err) { setError(errorMessage(err)); } };
  return <div className="shell">
    <header className="topbar"><div className="top-left"><button className="mobile-menu" aria-expanded={navOpen} onClick={() => setNavOpen(v=>!v)} aria-label="Toggle workspace navigation">☰</button><Brand /><span className="top-separator" /><span className="top-context">Workspace</span></div><div className="top-actions"><span className="account">{session.user.username}</span><button className="quiet" onClick={() => void signout()}>Sign out</button></div></header>
    <div className="workspace-shell">
      <aside className={'sidebar' + (navOpen ? ' mobile-open' : '')} aria-label="Workspace navigation">
        <div className="sidebar-head"><span>Sources</span><button aria-label="Add source" title="Add source" onClick={() => setDialog('source')}>+</button></div>
        <div className="source-list">
          <button className={'side-item ' + (!sourceId ? 'active' : '')} onClick={() => { setSourceId(''); selectTask(''); }}>All sources</button>
          {sources.value?.map(s => <button key={s.id} className={'side-item ' + (sourceId===s.id ? 'active' : '')} onClick={() => {setSourceId(s.id);selectTask('');}}><span className="source-symbol">{s.kind==='git'?'⑂':s.kind==='folder'?'▱':'□'}</span><span>{s.name}</span><small>{s.kind}</small></button>)}
          {!sources.value?.length && <p className="hint side-hint">{sources.value ? 'No sources added' : 'Loading sources…'}</p>}
          <ErrorNote message={sources.error} retry={sources.refresh} />
        </div>
        <div className="sidebar-head task-head"><span>Tasks <span className="muted">{filtered.length}</span></span><button className="primary" onClick={() => setDialog(sources.value?.length ? 'task' : 'source')}>+ New</button></div>
        <div className="task-list">{filtered.map(t => <button key={t.id} className={'task-item ' + (effectiveTask === t.id ? 'active' : '')} onClick={() => selectTask(t.id)}>
          <strong>{t.title}</strong><small>{sources.value?.find(s => s.id===t.source_id)?.name ?? 'Source'} · {new Date(t.created_at).toLocaleDateString(undefined,{month:'short',day:'numeric'})}</small>
        </button>)}
        {!filtered.length && <p className="hint side-hint">{tasks.value ? 'No tasks' : 'Loading tasks…'}</p>}
        <ErrorNote message={tasks.error} retry={tasks.refresh} /></div>
        <div className="sidebar-footer"><span className="small-dot" /> {profiles.value?.filter(p=>!p.test_only).length ?? '—'} configured agents</div>
      </aside>
      <main className="content" id="main">
        <div className="workspace-header"><div className="breadcrumb"><span>{activeSource?.name ?? 'All sources'}</span>{detail.value?.task.branch && <><span>/</span><span className="mono">{detail.value.task.branch}</span></>}</div><div className="header-actions">{source?.kind==='git' && <button onClick={() => void fetchSource()} disabled={busy}>{busy?'Fetching…':'Fetch'}</button>}<button className="primary" onClick={() => setDialog(sources.value?.length ? 'task' : 'source')}>+ New task</button></div></div>
        <ErrorNote message={error} /><ErrorNote message={profiles.error} retry={profiles.refresh} /><ErrorNote message={detail.error} retry={detail.refresh} />
        {detail.value ? <>
          <section className="task-heading"><div><h1>{detail.value.task.title}</h1><p className="task-meta">{activeSource?.kind ?? 'Source'}{detail.value.task.base_commit ? <> · <span className="mono">{detail.value.task.base_commit.slice(0,10)}</span></> : ''} · {detail.value.runs.filter(r=>r.kind==='agent').length} agent attempt{detail.value.runs.filter(r=>r.kind==='agent').length===1?'':'s'}</p></div><button aria-pressed={compare} onClick={() => setCompare(v=>!v)}>{compare?'Show run':'Compare results'}</button>
            {detail.value.task.prompt && <details className="prompt"><summary>Task instructions</summary><p>{detail.value.task.prompt}</p></details>}
          </section>
          <div className="run-strip" aria-label="Execution attempts">{detail.value.runs.map(r => <button key={r.id} className={'run-tab ' + (!compare && focusedRun?.id===r.id ? 'active' : '')} onClick={() => selectRun(r.id)}><span className="run-tab-name">{r.kind==='test'?'Test · ':''}{r.profile_name}</span><StatusLabel status={r.status} /></button>)}</div>
          {compare ? <Comparison detail={detail.value} selectRun={selectRun} /> : focusedRun && <RunPanel key={focusedRun.id} run={focusedRun} session={session} detail={detail.value} profiles={profiles.value??[]} refresh={refresh} selectRun={selectRun} />}
        </> : effectiveTask ? <Empty title="Loading task…" /> : <Empty title={sources.value?.length ? 'No tasks yet' : 'No sources yet'}>
          <p>{sources.value?.length ? 'Run a configured CLI against a source.' : 'Add a Git repository, personal folder or empty workspace to begin.'}</p>
          <button className="primary" onClick={() => setDialog(sources.value?.length ? 'task' : 'source')}>{sources.value?.length ? 'Create task' : 'Add source'}</button>
        </Empty>}
      </main>
    </div>
    {dialog==='source' && <AddSource session={session} close={() => setDialog(undefined)} created={s => {sources.refresh();setSourceId(s.id);selectTask('');}} />}
    {dialog==='task' && <NewTask session={session} sources={sources.value??[]} profiles={profiles.value??[]} initialSource={activeSource?.id??''} close={() => setDialog(undefined)} created={d => {setSourceId(d.task.source_id);selectTask(d.task.id);tasks.refresh();}} />}
  </div>;
}
