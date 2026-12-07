// Run against an owned disposable fixture, never an installed operator session.
// Usage: node device-details-browser.cjs runtime.json playwright-module chromium-exe evidence-dir
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const assert = require('node:assert/strict');
const [runtimeFile, playwrightPath, chromiumPath, evidenceDir] = process.argv.slice(2);
const info = JSON.parse(fs.readFileSync(runtimeFile, 'utf8').replace(/^\uFEFF/, ''));
const {chromium} = require(playwrightPath);
const origin = 'http://127.0.0.1:' + info.port;
const primary = info.devices.find(d => d.role === 'primary');
assert.equal(info.disposable_device_fixture,true,'An owned disposable device fixture is required');
assert(primary && info.devices.every(d => ['primary','readonly','offline','revoked'].includes(d.role)));
fs.mkdirSync(evidenceDir, {recursive:true});

async function launchURL() {
  const key = fs.readFileSync(path.join(info.runtime, 'dashboard', `launcher-${info.port}.key`), 'utf8').trim();
  const nonce = crypto.randomBytes(32).toString('base64url');
  const proof = await fetch(origin + '/api/launch-proof', {method:'POST',headers:{'X-Tendril-Nonce':nonce},redirect:'error'});
  assert.equal(proof.status,200);
  assert.equal((await proof.json()).proof, crypto.createHmac('sha256',key).update('tendril-launch-proof-v1:'+nonce).digest('base64url'));
  const reply = await fetch(origin+'/api/launch',{method:'POST',headers:{Authorization:'Bearer '+key},redirect:'error'});
  assert.equal(reply.status,200);
  const url = (await reply.json()).url;
  assert.equal(new URL(url).origin,origin);
  return url;
}

(async()=>{
  const browser=await chromium.launch({headless:true,executablePath:chromiumPath});
  const context=await browser.newContext({viewport:{width:1360,height:1000},serviceWorkers:'block'});
  const page=await context.newPage();
  const errors=[],dispatches=[];
  let loseReply=false,simulatePowerAvailability=false;
  page.on('pageerror',e=>errors.push(e.message));
  await context.route('**/*',async route=>{
    const req=route.request(),u=new URL(req.url());
    if(u.origin!==origin) return route.abort('blockedbyclient');
    if(req.method()==='POST') {
      const body=req.postDataJSON()||{};
      if(u.pathname==='/api/device-action') {
        // No power operation can leave this browser, even if a test clicks one.
        assert.equal(body.action,'diagnostics');
        assert.equal(body.device_id,primary.id);
        dispatches.push(body.request_id);
        const response=await route.fetch();
        if(loseReply && response.ok()){loseReply=false;return route.abort('failed');}
        return route.fulfill({response});
      }
      if(!['/api/session','/api/device-wake','/api/diagnostics/browser'].includes(u.pathname)) return route.abort('blockedbyclient');
      if(u.pathname==='/api/device-wake') assert(info.devices.some(d=>d.id===body.device_id));
    }
    if(u.pathname==='/api/device-detail' && simulatePowerAvailability) {
      const response=await route.fetch(),data=await response.json();
      for(const a of data.actions) if(['restart','shutdown'].includes(a.id)){a.enabled=true;a.reason='';}
      return route.fulfill({response,json:data});
    }
    await route.continue();
  });
  try {
    await page.goto(await launchURL());
    await page.waitForFunction(()=>state.connected && state.devices.length===4);
    await page.getByRole('button',{name:'Open QA primary details via native',exact:true}).click();
    await page.waitForFunction(()=>devicePanel.data && !devicePanel.loading);
    assert.equal(dispatches.length,0,'Opening details ran a command');
    assert.equal(await page.locator('#device-detail-title').textContent(),'QA primary');
    await page.locator('#device-collect').click();
    await page.waitForFunction(()=>devicePanel.diagnostic?.state==='succeeded',null,{timeout:45000});
    assert((await page.locator('#device-diagnostic-result').innerText()).includes('TotalMemoryMiB'));
    assert((await page.locator('#device-diagnostic-result').innerText()).includes('Storage'));
    const actualJob=await page.evaluate(()=>devicePanel.diagnostic.job_id);
    await page.screenshot({path:path.join(evidenceDir,'device-desktop.png')});
    await page.setViewportSize({width:390,height:844});
    await page.screenshot({path:path.join(evidenceDir,'device-mobile.png')});
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
    assert(await page.locator('#device-dialog').evaluate(n=>n.scrollWidth<=n.clientWidth));
    await page.setViewportSize({width:1360,height:1000});

    loseReply=true;
    await page.locator('#device-collect').click();
    await page.waitForFunction(()=>!!devicePanel.pending && !devicePanel.busy);
    const before=dispatches.length;
    // Controlled race: a stale poll for the previous job must not clear the
    // uncertain reference for the newer request.
    await page.evaluate(()=>{devicePanel.job.state='running';});
    await page.waitForFunction(()=>devicePanel.job.state==='succeeded');
    assert(await page.evaluate(()=>!!devicePanel.pending),'An older job poll cleared the newer uncertain request');
    await page.locator('#device-recover').click();
    await page.waitForFunction(()=>!devicePanel.pending && !devicePanel.busy);
    assert.equal(dispatches.length,before,'Read-only recovery redispatched diagnostics');
    await page.waitForFunction(()=>devicePanel.diagnostic?.state==='succeeded');

    // Controlled UI-only supported-power preview. The guard above forbids dispatch.
    simulatePowerAvailability=true;
    await page.locator('#device-refresh').click();
    await page.waitForFunction(()=>devicePanel.data.actions.find(a=>a.id==='shutdown').enabled);
    await page.locator('[data-device-action="shutdown"]').click();
    assert((await page.locator('#device-confirm-title').textContent()).includes('QA primary'));
    assert((await page.locator('#device-confirm-warning').textContent()).includes('entire device'));
    await page.locator('#device-confirm-dialog [data-close]').click();
    assert.equal(dispatches.length,before);
    simulatePowerAvailability=false;
    await page.locator('#device-dialog > .dialog-footer [data-close]').click();

    for(const role of ['offline','revoked','readonly']) {
      await page.getByRole('button',{name:`Open QA ${role} details via native`,exact:true}).click();
      await page.waitForFunction(()=>devicePanel.data && !devicePanel.loading);
      assert(await page.locator('#device-collect').isDisabled());
      assert(await page.locator('[data-device-action="shutdown"]').isDisabled());
      if(role==='offline') {
        const choices=await page.locator('#device-wake-network option').count();
        assert(choices>0,'Fixture requires a private LAN interface');
        await page.locator('#device-wake-mac').fill('02:11:22:33:44:55');
        await page.locator('#device-wake-save').click();
        await page.waitForFunction(()=>devicePanel.data.wake.configured && !devicePanel.busy);
        assert(await page.locator('#device-wake-send').isEnabled());
        await page.locator('#device-dialog > .dialog-footer [data-close]').click();
        await page.reload();
        await page.waitForFunction(()=>state.connected);
        await page.getByRole('button',{name:'Open QA offline details via native',exact:true}).click();
        await page.waitForFunction(()=>devicePanel.data && !devicePanel.loading);
        assert.equal(await page.locator('#device-wake-mac').inputValue(),'02:11:22:33:44:55');
        await page.locator('#device-wake-remove').click();
        await page.waitForFunction(()=>!devicePanel.data.wake.configured && !devicePanel.busy);
      } else assert(await page.locator('#device-wake-section').isHidden());
      await page.locator('#device-dialog > .dialog-footer [data-close]').click();
    }
    // A delayed diagnostic response must not replace a newer action. The newer
    // job exists only in browser state; the guard forbids any power dispatch.
    await page.getByRole('button',{name:'Open QA primary details via native',exact:true}).click();
    await page.waitForFunction(()=>devicePanel.data && !devicePanel.loading);
    await page.evaluate(async id=>{
      const old=await api('/api/jobs/'+encodeURIComponent(id));
      old.state='running'; devicePanel.job=old; devicePanel.jobAction='diagnostics';
    },actualJob);
    let releasePoll,sawPoll;
    const pollSeen=new Promise(resolve=>sawPoll=resolve);
    const pollReleased=new Promise(resolve=>releasePoll=resolve);
    const oldPollRoute=async route=>{
      const response=await route.fetch(); sawPoll(); await pollReleased;
      await route.fulfill({response});
    };
    await context.route('**/api/jobs/'+actualJob,oldPollRoute);
    await Promise.race([pollSeen,new Promise((_,reject)=>setTimeout(()=>reject(new Error('Diagnostic poll not observed')),12000))]);
    await page.evaluate(()=>{
      acceptDeviceActionJob({job_id:'synthetic-action-job',state:'running',request:{request_id:'synthetic-request'}},'shutdown');
      renderDeviceActions();
    });
    assert(await page.evaluate(()=>deviceBlocked()),'Synthetic action did not block controls');
    releasePoll();
    await page.waitForFunction(()=>!deviceTickBusy);
    assert.deepEqual(await page.evaluate(()=>({job:devicePanel.job.job_id,action:devicePanel.jobAction,state:devicePanel.job.state,blocked:deviceBlocked()})),
      {job:'synthetic-action-job',action:'shutdown',state:'running',blocked:true},'Old diagnostic poll replaced the newer action');
    assert(await page.locator('#device-collect').isDisabled());
    await context.unroute('**/api/jobs/'+actualJob,oldPollRoute);
    await page.locator('#device-dialog > .dialog-footer [data-close]').click();
    assert.equal(dispatches.length,before,'Synthetic race check dispatched an action');
    assert.deepEqual(errors,[]);
    fs.writeFileSync(path.join(evidenceDir,'browser-result.json'),JSON.stringify({realWindowsDiagnosticJob:actualJob,readOnlyRequests:dispatches.length,lostReplyRecoveredWithoutDispatch:true,wakeSettingsPersisted:true,disruptiveActionsExecuted:false,consoleErrors:errors},null,2));
    console.log('Real Windows diagnostics, lost-reply recovery, stale-poll protection, wake settings persistence and desktop/mobile workflow verified. No power actions dispatched.');
  } finally {await browser.close();}
})().catch(e=>{console.error(String(e.message).replace(/([?#](?:launch|connect)=)[^\s"']+/g,'$1<redacted>'));process.exitCode=1;});
