import { test, expect, type Page } from '@playwright/test';
import { spawn, execFileSync, type ChildProcess } from 'node:child_process';
import { mkdtempSync, mkdirSync, writeFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { createServer } from 'node:net';

let root: string, origin: string, server: ChildProcess;
const password = 'fixture-password-2026';

async function freePort(): Promise<number> {
  const listener = createServer();
  return new Promise((res, rej) => {
    listener.once('error',rej);
    listener.listen(0,'127.0.0.1',() => {
      const address = listener.address();
      if (!address || typeof address === 'string') { listener.close(); rej(new Error('No port')); return; }
      listener.close(() => res(address.port));
    });
  });
}
test.beforeAll(async () => {
  root = mkdtempSync(join(tmpdir(),'zet-web-'));
  const fixture = join(root,'fixture');
  writeFileSync(fixture, '#!/bin/sh\nset -eu\necho "starting fixture $1"\ncat >/dev/null\nsleep 1\nprintf "%s\\n" "$1" > answer.txt\necho "fixture complete"\n', {mode:0o700});
  const tests = join(root,'test-fixture');
  writeFileSync(tests,'#!/bin/sh\nset -eu\ntest -s answer.txt\necho "test passed"\n',{mode:0o700});
  const repo = join(root,'repo'); mkdirSync(repo);
  execFileSync('git',['init','--initial-branch=main'],{cwd:repo});
  writeFileSync(join(repo,'base.txt'),'base\n');
  execFileSync('git',['add','.'],{cwd:repo});
  execFileSync('git',['-c','user.name=Fixture','-c','user.email=fixture@example.invalid','commit','-m','base'],{cwd:repo});
  const port = await freePort(); origin = `http://127.0.0.1:${port}`;
  const config = join(root,'zet.json');
  writeFileSync(config,JSON.stringify({listen:`127.0.0.1:${port}`,public_origin:origin,data_dir:join(root,'data'),development_http:true,local_sources:{repo:{kind:'git',path:repo}},agents:{allow_trusted_local:true,max_concurrent:2,profiles:[
    ...['Alpha','Beta'].map(name=>({id:name.toLowerCase(),name,provider:'custom',execution:'local',executable:fixture,args:[name],prompt_mode:'stdin',timeout:'10s'})),
    {id:'verify',name:'Verify',provider:'custom',execution:'local',executable:tests,prompt_mode:'stdin',test_only:true,timeout:'5s'}
  ]}}),{mode:0o600});
  const binary = resolve('../bin/zet');
  execFileSync(binary,['init-user','--config',config,'--username','admin','--password-stdin'],{input:password+'\n'});
  server=spawn(binary,['serve','--config',config],{stdio:'ignore'});
  for(let i=0;i<100;i++){
    try{if((await fetch(origin+'/readyz')).ok)return;}catch{}
    await new Promise(r=>setTimeout(r,100));
  }
  throw new Error('Controller did not start');
});
test.afterAll(async () => {
  if(server && server.exitCode===null){ server.kill('SIGTERM'); await new Promise<void>(r=>server.once('exit',()=>r())); }
  if(root) rmSync(root,{recursive:true,force:true});
});
async function login(page:Page){
  await page.goto(origin);
  await page.getByLabel('Username').fill('admin');
  await page.getByLabel('Password').fill(password);
  await page.getByRole('button',{name:'Sign in',exact:true}).click();
  await expect(page.getByRole('button',{name:'Sign out'})).toBeVisible();
}
async function addSource(page:Page,name:string,kind:'blank'|'git'){
  await page.getByRole('button',{name:'Add source',exact:true}).first().click();
  await page.getByRole('dialog').getByLabel('Name').fill(name);
  await page.getByRole('dialog').getByLabel('Source',{exact:true}).selectOption({label:kind==='git'?'git · repo':'Empty workspace'});
  await page.getByRole('dialog').getByRole('button',{name:'Add source'}).click();
  await expect(page.getByRole('dialog')).not.toBeVisible();
  await expect(page.getByRole('button',{name:new RegExp(name)}).first()).toBeVisible();
}
async function createTask(page:Page,title:string,multiple:boolean,source:string){
  await page.getByRole('button',{name:'+ New task',exact:true}).click();
  const dialog=page.getByRole('dialog');
  await dialog.getByLabel('Source',{exact:true}).selectOption({label:source});
  await dialog.getByLabel('Title').fill(title);
  await dialog.getByLabel('Instructions').fill('Generate an answer.');
  await dialog.getByText('Alpha',{exact:true}).click();
  if(multiple)await dialog.getByText('Beta',{exact:true}).click();
  await expect(dialog.getByRole('button',{name:/Run \d agent/})).toBeDisabled();
  await dialog.getByText('I trust these local tools.',{exact:false}).click();
  await dialog.getByRole('button',{name:/Run \d agent/}).click();
  await expect(page.getByRole('heading',{name:title,exact:true})).toBeVisible();
}
test('desktop task, live output, diff, comparison, frozen export and tests',async ({page})=>{
  await page.setViewportSize({width:1440,height:900});
  await login(page);
  await addSource(page,'Scratch','blank');
  await createTask(page,'Compare variants',true,'Scratch · blank');
  await expect(page.getByLabel('Execution output')).toContainText('fixture complete');
  await expect(page.getByRole('button',{name:/Alpha succeeded/})).toBeVisible();
  await expect(page.getByRole('button',{name:/Beta succeeded/})).toBeVisible();
  if(process.env.ZET_SCREENSHOTS)await page.screenshot({path:join(process.env.ZET_SCREENSHOTS,'zet-output.png')});
  await page.getByRole('button',{name:'Compare results'}).click();
  await expect(page.getByRole('table')).toContainText('Alpha');
  await expect(page.getByRole('table')).toContainText('Beta');
  if(process.env.ZET_SCREENSHOTS)await page.screenshot({path:join(process.env.ZET_SCREENSHOTS,'zet-compare.png')});
  await page.getByRole('table').getByRole('button',{name:'Alpha'}).click();
  await page.getByRole('button',{name:'Files',exact:true}).click();
  await expect(page.locator('.patch')).toContainText('+Alpha');
  await page.getByRole('button',{name:'Result',exact:true}).click();
  await page.getByRole('button',{name:'Freeze result'}).click();
  await expect(page.getByRole('link',{name:'Download result ZIP'})).toBeVisible();
  const download=page.waitForEvent('download');
  await page.getByRole('link',{name:'Download result ZIP'}).click();
  expect((await download).suggestedFilename()).toMatch(/^zet-.*\.zip$/);
  await page.getByRole('button',{name:'Tests',exact:true}).click();
  await page.getByText('Trust this local test process.').click();
  await page.getByRole('button',{name:'Run test',exact:true}).click();
  // Newly queued test can appear on next refresh.
  await expect(page.getByRole('button',{name:/Test · Verify succeeded/})).toBeVisible();
  await page.getByRole('button',{name:/Test · Verify succeeded/}).click();
  await expect(page.getByLabel('Execution output')).toContainText('test passed');
  await page.getByRole('button',{name:/Alpha succeeded/}).click();
  await page.getByRole('button',{name:'Files',exact:true}).click();
  await expect(page.locator('.patch')).toContainText('+Alpha');
  if(process.env.ZET_SCREENSHOTS)await page.screenshot({path:join(process.env.ZET_SCREENSHOTS,'zet-desktop.png')});
});
test('Git freeze and explicit merge approval',async ({page})=>{
  await login(page);
  await addSource(page,'Repository','git');
  await createTask(page,'Git solution',false,'Repository · git');
  await expect(page.getByRole('button',{name:/Alpha succeeded/})).toBeVisible();
  await page.getByRole('button',{name:'Result',exact:true}).click();
  await page.getByRole('button',{name:'Freeze result'}).click();
  await expect(page.getByRole('button',{name:'Preview merge'})).toBeVisible();
  await page.getByRole('button',{name:'Preview merge'}).click();
  await expect(page.getByText('No merge conflict detected.')).toBeVisible();
  await page.getByRole('button',{name:'Approve merge…'}).click();
  await expect(page.getByRole('dialog')).toContainText('refs/zet/integration/main');
  await page.getByRole('button',{name:'Approve exact result'}).click();
  await expect(page.getByText('Approved ·',{exact:false})).toBeVisible();
});
test('phone navigation and real persisted task review',async ({page})=>{
  await page.setViewportSize({width:390,height:844});
  await login(page);
  await page.getByRole('button',{name:'Toggle workspace navigation'}).click();
  await expect(page.getByRole('button',{name:'All sources'})).toBeVisible();
  await page.getByRole('button',{name:'Toggle workspace navigation'}).click();
  await page.getByRole('button',{name:'Toggle workspace navigation'}).click();
  const dialog=page.getByRole('dialog');
  await page.getByRole('button',{name:'Add source',exact:true}).first().click();
  await dialog.getByLabel('Name').fill('Phone scratch');
  await dialog.getByLabel('Source',{exact:true}).selectOption({label:'Empty workspace'});
  await dialog.getByRole('button',{name:'Add source',exact:true}).click();
  await expect(dialog).not.toBeVisible();
  await page.getByRole('button',{name:'Toggle workspace navigation'}).click();
  await expect(page.getByRole('button',{name:/Phone scratch/})).toBeVisible();
  await page.getByRole('button',{name:/Phone scratch/}).click();
  await createTask(page,'Phone task',false,'Phone scratch · blank');
  await expect(page.getByRole('button',{name:/Alpha succeeded/})).toBeVisible();
  await page.reload();
  await expect(page.getByRole('heading',{name:'Phone task'})).toBeVisible();
  await page.getByRole('button',{name:/Alpha succeeded/}).click();
  await expect(page.getByLabel('Execution output')).toContainText('fixture complete');
  expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  if(process.env.ZET_SCREENSHOTS)await page.screenshot({path:join(process.env.ZET_SCREENSHOTS,'zet-mobile.png'),fullPage:true});
});
