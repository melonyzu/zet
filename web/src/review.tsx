import { useEffect, useRef, useState } from 'react';
import { api, APIError, errorMessage, post } from './api';
import { Dialog, Elapsed, Empty, ErrorNote, StatusLabel } from './components';
import { useLoad, useLogs } from './hooks';
import { diffClass, reviewable, terminal } from './model';
import type { Change, Commit, Diff, FilePage, MergePreview, Preview, Profile, Result, Run, Session, TaskDetail, Workspace } from './types';

export function Output({ run, session }: { run: Run; session: Session }) {
  const { events, connection } = useLogs(run.id, session);
  const [follow, setFollow] = useState(true);
  const [visible, setVisible] = useState(300);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => { if (follow && ref.current) ref.current.scrollTop = ref.current.scrollHeight; }, [events, follow]);
  const earlier = events.length > visible;
  return <section className="output-panel">
    <header className="panel-head"><span>Execution output</span><span className="output-controls"><span className="connection">{connection}</span><label className="check-inline"><input type="checkbox" checked={follow} onChange={e => setFollow(e.target.checked)} /> Follow</label></span></header>
    <div className="terminal" ref={ref} aria-label="Execution output" tabIndex={0}>
      {earlier && <button className="terminal-button" onClick={() => { setFollow(false); setVisible(v => v + 300); }}>Show earlier events ({events.length - visible})</button>}
      {!events.length && <p className="terminal-muted">{connection.includes('Offline') ? 'Waiting to reconnect…' : 'Waiting for output…'}</p>}
      {events.slice(-visible).map(event => event.kind === 'state' ? <div key={event.seq} className="terminal-state"><time>{new Date(event.at).toLocaleTimeString()}</time> {event.status}{event.text && event.text !== event.status ? ` · ${event.text}` : ''}</div> : <span className={event.stream ?? 'stdout'} key={event.seq}>{event.text}</span>)}
      {run.logs_truncated && <p className="terminal-state">Stored output reached its limit.</p>}
    </div>
    <footer className="panel-foot"><span>{run.exit_code === undefined ? 'Exit code —' : `Exit code ${run.exit_code}`}</span><span><Elapsed run={run} /></span></footer>
  </section>;
}
function Patch({ diff }: { diff: Diff }) {
  if (diff.binary) return <Empty title="Binary file">No text diff available.</Empty>;
  if (!diff.patch) return <Empty title="No text changes">The file may be unchanged or have a mode-only change.</Empty>;
  return <pre className="patch" tabIndex={0}>{diff.patch.split('\n').map((line, i) => <span key={i} className={diffClass(line)}>{line}{'\n'}</span>)}</pre>;
}
export function Files({ run, revision }: { run: Run; revision: number }) {
  const base = `/workspaces/${run.workspace_id}`;
  const [mode, setMode] = useState<'changes' | 'all'>('changes');
  const [page, setPage] = useState(0);
  const [query, setQuery] = useState('');
  const [selected, setSelected] = useState('');
  const [view, setView] = useState<'diff' | 'file'>('diff');
  const changes = useLoad(base + '/changes/' + revision, signal => api<Change[]>(base + '/changes', { signal }));
  const files = useLoad(base + '/files/' + page + '/' + mode + '/' + revision, signal => mode === 'all' ? api<FilePage>(base + '/files?offset=' + page, { signal }) : Promise.resolve({ items: [], total: 0, next_offset: 0 }));
  const list = mode === 'changes' ? changes.value ?? [] : files.value?.items.map(f => ({ path: f.path, kind: changes.value?.find(c => c.path === f.path)?.kind ?? 'unchanged' })) ?? [];
  const visible = list.filter(f => f.path.toLowerCase().includes(query.toLowerCase()));
  const path = visible.some(f => f.path === selected) ? selected : visible[0]?.path ?? '';
  const deleted = list.find(f => f.path === path)?.kind === 'deleted';
  const currentView = deleted ? 'diff' : view;
  const content = useLoad(base + '/' + currentView + '/' + path + '/' + revision, signal => path ? api<Diff | Preview>(base + (currentView === 'diff' ? '/diff' : '/file') + '?path=' + encodeURIComponent(path), { signal }) : Promise.resolve(null));
  const workspace = useLoad(base + '/' + revision, signal => api<Workspace>(base, { signal }));
  if (workspace.value?.cleaned_at) return <Empty title="Workspace removed">The run history is retained.</Empty>;
  return <section className="files-panel">
    <div className="file-list">
      <div className="file-switch"><button aria-pressed={mode === 'changes'} onClick={() => { setMode('changes'); setPage(0); }}>{changes.value?.length ?? '—'} change{changes.value?.length===1?'':'s'}</button><button aria-pressed={mode === 'all'} onClick={() => setMode('all')}>All files</button></div>
      <input type="search" aria-label="Filter paths" placeholder="Filter paths" value={query} onChange={e => setQuery(e.target.value)} />
      <ErrorNote message={changes.error ?? files.error} retry={() => { changes.refresh(); files.refresh(); }} />
      <div className="paths">{visible.map(f => <button key={f.path} className={'path ' + (f.path === path ? 'selected' : '')} title={f.path} onClick={() => setSelected(f.path)}>
        <span className={'change-kind ' + f.kind}>{f.kind === 'unchanged' ? '·' : f.kind[0].toUpperCase()}</span><span>{f.path}</span>
      </button>)}
      {!visible.length && <p className="hint">{changes.value || files.value ? 'No matching files' : 'Loading files…'}</p>}</div>
      {mode === 'all' && files.value && <div className="pagination"><button disabled={!page} onClick={() => setPage(p => Math.max(0,p-200))}>Previous</button><span>{page + files.value.items.length}/{files.value.total}</span><button disabled={files.value.next_offset >= files.value.total} onClick={() => setPage(files.value!.next_offset)}>Next</button></div>}
    </div>
    <div className="file-content">
      {path ? <><header className="panel-head"><span className="mono overflow">{path}</span><span className="file-switch"><button aria-pressed={currentView === 'diff'} onClick={() => setView('diff')}>Diff</button><button aria-pressed={currentView === 'file'} disabled={deleted} onClick={() => setView('file')}>File</button></span></header>
      <ErrorNote message={content.error} retry={content.refresh} />
      {!content.error && (content.value ? ('patch' in content.value ? <Patch diff={content.value} /> : content.value.binary ? <Empty title="Binary file" /> : <pre className="file-preview" tabIndex={0}>{content.value.text}</pre>) : <p className="hint padded">Loading file…</p>)}</> : <Empty title="Select a file" />}
    </div>
  </section>;
}
export function TestPanel({ run, detail, profiles, session, refresh, selectRun, eligible }: { run: Run; detail: TaskDetail; profiles: Profile[]; session: Session; refresh: () => void; selectRun: (id: string) => void; eligible: boolean }) {
  const presets = profiles.filter(p => p.test_only);
  const [profile, setProfile] = useState('');
  const selected = presets.find(p => p.id === profile) ?? presets[0];
  const [consent, setConsent] = useState(false);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const launch = async () => {
    if (!selected) return;
    setBusy(true); setError('');
    try { const test = await post<Run>(session, `/runs/${run.id}/tests`, { profile_id: selected.id, confirm_local: consent }); refresh(); selectRun(test.id); }
    catch (err) { setError(errorMessage(err)); } finally { setBusy(false); }
  };
  return <section className="stack padded">
    <h3>Test attempts</h3>
    {detail.runs.filter(r => r.parent_run_id === run.id).map(t => <button className="test-row" key={t.id} onClick={() => selectRun(t.id)}><strong>{t.profile_name}</strong><StatusLabel status={t.status} /><Elapsed run={t} /><span>{t.exit_code === undefined ? '—' : `Exit ${t.exit_code}`}</span></button>)}
    {!detail.runs.some(r => r.parent_run_id === run.id) && <p className="hint">No tests run against this result.</p>}
    <div className="section-rule" />
    {eligible ? presets.length ? <form className="stack" onSubmit={e => { e.preventDefault(); void launch(); }}><label>Test profile<select value={selected?.id ?? ''} onChange={e => {setProfile(e.target.value); setConsent(false);}}>{presets.map(p => <option key={p.id} value={p.id}>{p.name} · {p.execution}</option>)}</select></label>
      {selected?.execution === 'local' && <label className="consent"><input type="checkbox" checked={consent} onChange={e => setConsent(e.target.checked)} /> Trust this local test process.</label>}
      <p className="hint">Tests run in a separate copy. Freeze the result first to test the exact captured files.</p>
      <button className="primary self-start" disabled={busy || (selected?.execution === 'local' && !consent)}>{busy ? 'Queuing…' : 'Run test'}</button>
    </form> : <p className="hint">Configure a test_only custom profile in zet.json to run tests.</p> : <p className="hint">Tests become available after execution has stopped.</p>}
    <ErrorNote message={error} />
  </section>;
}
export function ResultPanel({ run, session, revision, onCaptured }: { run: Run; session: Session; revision: number; onCaptured: () => void }) {
  const base = `/runs/${run.id}`;
  const result = useLoad(base + '/result/' + revision, async signal => {
    try { return await api<Result>(base + '/result', { signal }); }
    catch (err) { if (err instanceof APIError && err.status === 404) return null; throw err; }
  });
  const [preview, setPreview] = useState<MergePreview>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [confirm, setConfirm] = useState(false);
  const [approved, setApproved] = useState('');
  const commits = useLoad(result.value?.commit ?? '', signal => result.value?.commit ? api<Commit[]>(base + '/commits', { signal }) : Promise.resolve([]));
  const action = async (fn: () => Promise<void>) => {
    setBusy(true); setError('');
    try { await fn(); } catch (err) { setError(errorMessage(err)); } finally { setBusy(false); }
  };
  return <section className="stack padded result-panel">
    <h3>Result snapshot</h3>
    <ErrorNote message={result.error} retry={result.refresh} />
    {result.value === undefined && !result.error && <p className="hint">Loading result…</p>}
    {result.value === null && <><p className="hint">Freeze the stopped working tree to review, test, export or approve a fixed set of files. Git results become a controller-authored commit.</p><button disabled={busy} className="primary self-start" onClick={() => void action(async () => { await post<Result>(session, base + '/capture'); onCaptured(); result.refresh(); })}>{busy ? 'Capturing…' : 'Freeze result'}</button></>}
    {result.value && <>
      <dl className="metadata"><dt>Files</dt><dd>{result.value.file_count}</dd><dt>Captured</dt><dd>{new Date(result.value.captured_at).toLocaleString()}</dd><dt>SHA-256</dt><dd className="mono wrap">{result.value.digest}</dd>{result.value.commit && <><dt>Commit</dt><dd className="mono wrap">{result.value.commit}</dd></>}</dl>
      <a className="button self-start" href={'/api/v1' + base + '/export'} download>Download result ZIP</a>
      {result.value.commit && <>
        <div className="section-rule" /><h3>Git integration</h3>
        <p className="hint">Approval updates a Zet-managed integration ref only. It never pushes or changes the original checkout.</p>
        <button className="self-start" disabled={busy} onClick={() => void action(async () => { setPreview(await post<MergePreview>(session, base + '/merge-preview')); })}>{busy ? 'Working…' : 'Preview merge'}</button>
        {preview && <div className="merge-preview">
          <dl className="metadata"><dt>Target</dt><dd className="mono wrap">{preview.target_ref}</dd><dt>Target commit</dt><dd className="mono wrap">{preview.target}</dd><dt>Candidate</dt><dd className="mono wrap">{preview.candidate}</dd></dl>
          {approved || preview.approved_commit ? <p className="notice">Approved · <span className="mono wrap">{approved || preview.approved_commit}</span></p> : preview.conflict ? <p className="notice error">Merge conflict. No ref was updated.</p> : <><p className="notice">No merge conflict detected.</p><button className="primary" onClick={() => setConfirm(true)} disabled={busy}>Approve merge…</button></>}
        </div>}
        <div className="section-rule" /><h3>Captured history</h3>
        <ErrorNote message={commits.error} retry={commits.refresh} />
        {commits.value?.map(c => <div className="commit-row" key={c.id}><span className="mono">{c.id.slice(0,8)}</span><span>{c.subject}</span><time>{new Date(c.committed_at).toLocaleDateString()}</time></div>)}
      </>}
    </>}
    <ErrorNote message={error} />
    {confirm && preview && <Dialog title="Approve this merge?" close={() => setConfirm(false)}><div className="form">
      <p>Only the managed ref <code>{preview.target_ref}</code> will be updated, provided the target and candidate still match this preview.</p>
      <footer className="form-actions"><button onClick={() => setConfirm(false)}>Cancel</button><button className="primary" disabled={busy} onClick={() => { setConfirm(false); void action(async () => { const reply = await post<{commit:string}>(session, base + '/approve', { confirm: true, candidate: preview.candidate, target: preview.target, tree: preview.tree }); setApproved(reply.commit); }); }}>Approve exact result</button></footer>
    </div></Dialog>}
  </section>;
}
export function RunPanel({ run, session, detail, profiles, refresh, selectRun }: { run: Run; session: Session; detail: TaskDetail; profiles: Profile[]; refresh: () => void; selectRun: (id: string) => void }) {
  const [tab, setTab] = useState('Output');
  const [revision, setRevision] = useState(0);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [cleanup, setCleanup] = useState(false);
  const [removed, setRemoved] = useState(false);
  const workspace = useLoad(run.workspace_id ?? "", signal => run.workspace_id ? api<Workspace>(`/workspaces/${run.workspace_id}`, { signal }) : Promise.resolve(null));
  const canReview = reviewable(run) && !removed && !workspace.value?.cleaned_at;
  const tabs = run.kind === 'agent' ? ['Output','Files','Tests','Result'] : ['Output','Files'];
  const change = async (fn: () => Promise<void>) => { setBusy(true); setError(''); try { await fn(); refresh(); } catch (err) { setError(errorMessage(err)); } finally { setBusy(false); } };
  return <div className="run-panel">
    <header className="run-title"><div><h2>{run.profile_name}</h2><span className="hint">{run.provider}{run.model ? ` / ${run.model}` : ''} · {run.execution} · {run.kind}</span></div><div className="run-actions"><StatusLabel status={run.status} /><Elapsed run={run} />
      {!terminal(run.status) && <button disabled={busy || run.status === 'cancelling'} onClick={() => void change(async () => { await post<Run>(session, `/runs/${run.id}/cancel`); })}>Cancel run</button>}
    </div></header>
    {run.reason && run.status !== 'succeeded' && <p className="reason">{run.reason.replaceAll('_',' ')}{!run.stopped && terminal(run.status) ? ' · Stop not confirmed. Queue may be paused.' : ''}</p>}
    <nav className="tabs" aria-label="Run details">{tabs.map(t => <button key={t} aria-pressed={tab === t} onClick={() => setTab(t)}>{t}</button>)}
      {canReview && <button className="cleanup" onClick={() => setCleanup(true)}>Clean workspace…</button>}</nav>
    <ErrorNote message={error} />
    {tab === 'Output' && <Output run={run} session={session} />}
    {tab === 'Files' && (canReview ? <Files run={run} revision={revision}/> : <Empty title="Files unavailable">{removed || workspace.value?.cleaned_at ? "Workspace files were removed." : "Review becomes available after the run has stopped."}</Empty>)}
    {tab === 'Tests' && <TestPanel run={run} detail={detail} profiles={profiles} session={session} refresh={refresh} selectRun={selectRun} eligible={canReview} />}
    {tab === 'Result' && (canReview ? <ResultPanel run={run} session={session} revision={revision} onCaptured={() => setRevision(n => n+1)} /> : <Empty title="Result unavailable">{removed || workspace.value?.cleaned_at ? "Workspace files were removed." : "Wait for a confirmed stop."}</Empty>)}
    {cleanup && <Dialog title="Remove workspace?" close={() => setCleanup(false)}><div className="form"><p>This deletes the generated working files and any captured export. The execution history and managed Git refs remain. The original source is not affected.</p><footer className="form-actions"><button onClick={() => setCleanup(false)}>Keep workspace</button><button className="danger" onClick={() => { setCleanup(false); void change(async () => { await post(session,`/workspaces/${run.workspace_id}/cleanup`,{confirm:true}); setRemoved(true); setTab('Output'); }); }}>Remove files</button></footer></div></Dialog>}
  </div>;
}
export function Comparison({ detail, selectRun }: { detail: TaskDetail; selectRun: (id: string) => void }) {
  const runs = detail.runs.filter(r => r.kind === 'agent');
  const summary = useLoad(runs.map(r => r.id + r.status + r.stopped).join(','), async signal => {
    const counts: Record<string, number | string> = {};
    for (const r of runs) {
      if (!reviewable(r)) { counts[r.id] = '—'; continue; }
      try { counts[r.id] = (await api<Change[]>(`/workspaces/${r.workspace_id}/changes`,{signal})).length; }
      catch (err) { counts[r.id] = errorMessage(err); }
    }
    return counts;
  });
  return <section className="padded stack"><header className="panel-head no-pad"><h2>Compare results</h2><button onClick={summary.refresh}>Refresh</button></header>
    <div className="table-scroll"><table><thead><tr><th>Agent</th><th>State</th><th>Duration</th><th>Exit</th><th>Changed files</th><th>Tests</th></tr></thead><tbody>
    {runs.map(r => { const tests = detail.runs.filter(t => t.parent_run_id === r.id); return <tr key={r.id}><td><button className="text-button" onClick={() => selectRun(r.id)}>{r.profile_name}</button></td><td><StatusLabel status={r.status}/></td><td><Elapsed run={r} /></td><td className="mono">{r.exit_code ?? '—'}</td><td>{summary.value?.[r.id] ?? '—'}</td><td>{tests.length ? `${tests.filter(t => t.status==='succeeded').length} passed / ${tests.length} attempts` : 'Not run'}</td></tr> })}
    </tbody></table></div>
    <p className="hint">Exit codes and test attempts are recorded results, not a quality score. Open a candidate to inspect its files before approving.</p>
  </section>;
}
