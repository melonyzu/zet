import assert from 'node:assert/strict';
import { test } from 'node:test';
import { nextEvent, diffClass, duration, reviewable, terminal } from '../src/model.ts';
import type { Run, RunEvent } from '../src/types.ts';

test('run duration is derived from recorded timestamps', () => {
  assert.equal(duration({started_at:'2026-12-23T00:00:00Z',finished_at:'2026-12-23T00:01:02Z'}), '1m 2s');
  assert.equal(duration({}), '—');
  assert.equal(duration({started_at:'2026-12-23T00:00:00Z'}, Date.parse('2026-12-23T01:01:02Z')), '1h 1m');
});
test('only stopped terminal workspaces are reviewable', () => {
  assert.equal(terminal('running'), false);
  const run = { status:'interrupted', stopped:false, workspace_id:'id' } as Run;
  assert.equal(reviewable(run), false);
  assert.equal(reviewable({...run,stopped:true}), true);
  assert.equal(reviewable({...run,stopped:true,workspace_id:undefined}), false);
});
test('diff syntax keeps line headers separate from changed lines', () => {
  assert.equal(diffClass('+++ b/file'), 'meta');
  assert.equal(diffClass('@@ -1 +1 @@'), 'hunk');
  assert.equal(diffClass('+hello'), 'added');
  assert.equal(diffClass('-hello'), 'deleted');
  assert.equal(diffClass(' context'), '');
});
test('replay ignores duplicates and rejects sequence gaps', () => {
  const event = {run_id:'r',seq:1,at:'',kind:'log',text:'hi'} as RunEvent;
  assert.equal(nextEvent(0,event),true);
  assert.equal(nextEvent(1,event),false);
  assert.throws(() => nextEvent(1,{...event,seq:3}));
  assert.equal(nextEvent(1,{...event,seq:2}),true);
});
