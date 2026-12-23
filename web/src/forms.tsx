import { useEffect, useState, type FormEvent } from 'react';
import { api, errorMessage, post } from './api';
import { Dialog, ErrorNote } from './components';
import { useLoad } from './hooks';
import type { Branch, Commit, Profile, Session, Source, SourceOption, TaskDetail } from './types';

export function AddSource({ session, close, created }: { session: Session; close: () => void; created: (source: Source) => void }) {
  const options = useLoad('options', signal => api<SourceOption[]>('/source-options', { signal }));
  const [name, setName] = useState('');
  const [index, setIndex] = useState('0');
  const [error, setError] = useState('');
  const [pending, setPending] = useState(false);
  const submit = async (e: FormEvent) => {
    e.preventDefault(); const selected = options.value?.[Number(index)]; if (!selected) return;
    setPending(true); setError('');
    try { created(await post<Source>(session, '/sources', { name, ...selected })); close(); }
    catch (err) { setError(errorMessage(err)); } finally { setPending(false); }
  };
  return <Dialog title="Add source" close={close}><form className="form" onSubmit={submit}>
    <label>Name<input autoFocus required maxLength={100} value={name} onChange={e => setName(e.target.value)} placeholder="Project or scratch space" /></label>
    <label>Source<select aria-label="Source" value={index} onChange={e => setIndex(e.target.value)} disabled={!options.value}>
      {options.value?.map((o, i) => <option key={i} value={i}>{o.kind === 'blank' ? 'Empty workspace' : `${o.kind} · ${o.location}`}</option>)}
    </select></label>
    <p className="hint">Local folders and Git URLs must be authorized in zet.json. An empty workspace needs no Git.</p>
    <ErrorNote message={options.error ?? error} retry={options.error ? options.refresh : undefined} />
    <footer className="form-actions"><button type="button" onClick={close}>Cancel</button><button className="primary" disabled={pending || !options.value}>{pending ? 'Importing…' : 'Add source'}</button></footer>
  </form></Dialog>;
}
export function NewTask({ session, sources, profiles, initialSource, close, created }: { session: Session; sources: Source[]; profiles: Profile[]; initialSource: string; close: () => void; created: (detail: TaskDetail) => void }) {
  const [sourceId, setSourceId] = useState(initialSource || sources[0]?.id || '');
  const source = sources.find(s => s.id === sourceId);
  const [branch, setBranch] = useState('');
  const [commit, setCommit] = useState('');
  const [title, setTitle] = useState('');
  const [prompt, setPrompt] = useState('');
  const [selected, setSelected] = useState<string[]>([]);
  const [consent, setConsent] = useState(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');
  const branches = useLoad(sourceId, signal => source?.kind === 'git' ? api<Branch[]>(`/sources/${sourceId}/branches`, { signal }) : Promise.resolve([]));
  const commits = useLoad(sourceId + '/' + branch, signal => branch && source?.kind === 'git' ? api<Commit[]>(`/sources/${sourceId}/commits?branch=${encodeURIComponent(branch)}`, { signal }) : Promise.resolve([]));
  useEffect(() => { if (branches.value?.length && !branches.value.some(b => b.name === branch)) setBranch(branches.value[0].name); }, [branches.value, branch]);
  const candidates = profiles.filter(p => !p.test_only);
  const local = candidates.some(p => selected.includes(p.id) && p.execution === 'local');
  const submit = async (e: FormEvent) => {
    e.preventDefault(); setPending(true); setError('');
    try {
      const detail = await post<TaskDetail>(session, '/tasks', { source_id: sourceId, title, prompt, profile_ids: selected, confirm_local: local && consent, ...(source?.kind === 'git' ? { branch, base_commit: commit } : {}) });
      created(detail); close();
    } catch (err) { setError(errorMessage(err)); } finally { setPending(false); }
  };
  return <Dialog title="New task" close={close}><form className="form" onSubmit={submit}>
    <label>Source<select aria-label="Source" required value={sourceId} onChange={e => { setSourceId(e.target.value); setBranch(''); setCommit(''); }}>{sources.map(s => <option value={s.id} key={s.id}>{s.name} · {s.kind}</option>)}</select></label>
    {source?.kind === 'git' && <div className="field-pair">
      <label>Branch<select aria-label="Branch" required value={branch} onChange={e => { setBranch(e.target.value); setCommit(''); }}>{branches.value?.map(b => <option key={b.name}>{b.name}</option>)}</select></label>
      <label>Base commit<select aria-label="Base commit" value={commit} onChange={e => setCommit(e.target.value)}><option value="">Current branch tip</option>{commits.value?.map(c => <option key={c.id} value={c.id}>{c.id.slice(0, 8)} · {c.subject}</option>)}</select></label>
    </div>}
    <ErrorNote message={branches.error ?? commits.error} retry={branches.error ? branches.refresh : commits.error ? commits.refresh : undefined} />
    <label>Title<input autoFocus required maxLength={100} value={title} onChange={e => setTitle(e.target.value)} placeholder="Describe the task" /></label>
    <label>Instructions<textarea required rows={6} maxLength={16384} value={prompt} onChange={e => setPrompt(e.target.value)} placeholder="What should the agents do?" /></label>
    <fieldset className="profile-picker"><legend>Agents <span className="muted">{selected.length}/8</span></legend>
      {candidates.length ? candidates.map(p => <label className="profile-option" key={p.id}>
        <input type="checkbox" checked={selected.includes(p.id)} disabled={selected.length >= 8 && !selected.includes(p.id)} onChange={e => setSelected(v => e.target.checked ? [...v,p.id] : v.filter(id => id !== p.id))} />
        <span><strong>{p.name}</strong><small>{p.provider}{p.model ? ` / ${p.model}` : ''}</small></span><span className="tag">{p.execution}</span>
      </label>) : <p className="hint">No agent profiles configured. Add a profile in zet.json and restart Zet.</p>}
    </fieldset>
    {local && <label className="consent"><input type="checkbox" checked={consent} onChange={e => setConsent(e.target.checked)} /> I trust these local tools. They can access host files and are not sandboxed.</label>}
    <ErrorNote message={error} />
    <footer className="form-actions"><button type="button" onClick={close}>Cancel</button><button className="primary" disabled={pending || !source || !selected.length || (local && !consent) || (source.kind === 'git' && !branch)}>{pending ? 'Queuing…' : `Run ${selected.length || ''} agent${selected.length === 1 ? '' : 's'}`}</button></footer>
  </form></Dialog>;
}
