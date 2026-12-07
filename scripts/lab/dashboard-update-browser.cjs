// Exercise the real dashboard update button against dashboard-update-drill.ps1's owned fixture.
// Usage: node dashboard-update-browser.cjs runtime.json playwright-module chromium-exe evidence-dir
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const assert = require('node:assert/strict');

const [runtimeFile, playwrightPath, chromiumPath, evidenceDir] = process.argv.slice(2);
assert(runtimeFile && playwrightPath && chromiumPath && evidenceDir, 'runtime, Playwright, Chromium and evidence paths are required');
const info = JSON.parse(fs.readFileSync(runtimeFile, 'utf8').replace(/^\uFEFF/, ''));
assert.equal(info.disposable_update_fixture, true, 'An owned disposable update fixture is required');
assert(info.device_id && info.baseline_version && info.candidate_version);
const {chromium} = require(playwrightPath);
const origin = `http://127.0.0.1:${info.port}`;
fs.mkdirSync(evidenceDir, {recursive:true});
const checking = 'Checking for updates…';

// Hold a response at the browser boundary so the first paint can be asserted.
function gate() {
  let release;
  const wait = new Promise(resolve => { release = resolve; });
  return {wait, release};
}

async function checkBrokerUI(page) {
  const status = page.locator('#controller-update-status');
  const bar = page.locator('#controller-update-progress');
  const button = page.locator('#controller-update');
  let receipt = {state:'ready', result:'up_to_date', attempt_id:'a'.repeat(32)};
  const requests = [];
  let slowRead, slowPost, refuse = false;
  // The local broker inbox belongs to the installed machine. Exercise the UI
  // with controlled manager receipts; no request reaches that inbox.
  await page.route('**/api/controller/update*', async route => {
    const request = route.request();
    if (request.method() === 'POST') {
      requests.push(request.postDataJSON().request_id);
      if (slowPost) await slowPost.wait;
      return refuse ? route.fulfill({status:409,json:{error:'Manager unavailable'}}) :
        route.fulfill({status:202,json:{request_id:requests.at(-1)}});
    }
    assert.equal(request.method(),'GET');
    const wanted = new URL(request.url()).searchParams.get('request_id');
    const payload = wanted && wanted !== receipt.attempt_id ? {configured:true,pending:true} :
      {configured:true, ready:receipt.state==='ready', status:{...receipt,updated:new Date().toISOString()}};
    if (slowRead) { const pending = slowRead; slowRead = null; await pending.wait; }
    return route.fulfill({json:payload});
  });
  await page.locator('[data-nav="diagnostics"]').click();
  const waitLabel = text => page.waitForFunction(label =>
    document.querySelector('#controller-update-status').textContent === label, text);
  await waitLabel('No updates found');
  await page.waitForFunction(() => !checkingController);
  const oldRead = gate();
  slowRead = oldRead;
  slowPost = gate();
  const reading = page.waitForRequest(r => r.method()==='GET' && new URL(r.url()).pathname==='/api/controller/update');
  await page.evaluate(() => { void refreshController(); });
  await reading;
  await button.click();
  assert.equal(await status.textContent(),checking);
  assert.equal(await bar.isVisible(),true);
  assert.equal(await bar.getAttribute('value'),null);
  oldRead.release();
  await page.waitForFunction(() => !checkingController && submittingController);
  assert.equal(await status.textContent(),checking,'A late poll must not restore the last receipt');
  slowPost.release();
  await page.waitForFunction(() => !submittingController && !checkingController);
  assert.equal(await status.textContent(),checking,'An accepted request still needs its own receipt');
  assert.equal(requests.length,1);
  receipt = {attempt_id:requests[0],state:'checking',result:'up_to_date',progress:{stage:'downloading',bytes_done:375,bytes_total:1000}};
  await waitLabel('Downloading 37%');
  assert.equal(await bar.getAttribute('value'),'1.375');
  receipt = {attempt_id:requests[0],state:'ready',result:'updated'};
  await waitLabel('Updated');
  assert.equal(await bar.getAttribute('value'),'6');
  await button.click();
  await page.waitForFunction(() => !submittingController && !checkingController);
  assert.equal(await status.textContent(),checking);
  assert.equal(requests.length,2);
  receipt = {attempt_id:requests[1],state:'ready',result:'up_to_date'};
  await waitLabel('No updates found');
  assert.equal(await bar.isVisible(),false);
  refuse = true;
  await button.click();
  await waitLabel('Manager unavailable');
  await page.evaluate(() => refreshController());
  assert.equal(await status.textContent(),'Manager unavailable','Refusal must survive a poll of the previous success');
  assert.equal(requests.length,3);
}

async function launchURL() {
  const key = fs.readFileSync(path.join(info.runtime, 'dashboard', `launcher-${info.port}.key`), 'utf8').trim();
  const nonce = crypto.randomBytes(32).toString('base64url');
  const proof = await fetch(origin + '/api/launch-proof', {method:'POST',headers:{'X-Tendril-Nonce':nonce},redirect:'error'});
  assert.equal(proof.status, 200);
  assert.equal((await proof.json()).proof, crypto.createHmac('sha256', key).update('tendril-launch-proof-v1:'+nonce).digest('base64url'));
  const reply = await fetch(origin + '/api/launch', {method:'POST',headers:{Authorization:'Bearer '+key},redirect:'error'});
  assert.equal(reply.status, 200);
  const url = (await reply.json()).url;
  assert.equal(new URL(url).origin, origin);
  return url;
}

(async()=>{
  const browser = await chromium.launch({headless:true, executablePath:chromiumPath});
  const context = await browser.newContext({viewport:{width:1360,height:1000},serviceWorkers:'block'});
  const page = await context.newPage();
  const posts = [];
  const pageErrors = [];
  let loseNextUpdateReply = false;
  let detailGate, postGate;
  page.on('pageerror', error => pageErrors.push(error.message));
  await context.route('**/*', async route => {
    const request = route.request();
    const url = new URL(request.url());
    if (url.origin !== origin) return route.abort('blockedbyclient');
    if (detailGate && url.pathname === '/api/device-detail') await detailGate.wait;
    if (request.method() === 'POST') {
      const body = request.postDataJSON() || {};
      if (url.pathname === '/api/session' || url.pathname === '/api/session/activity') return route.continue();
      // This allowlist makes power, wake, command/exec, and other state-changing dispatch impossible.
      assert.equal(url.pathname, '/api/device-update', `Forbidden POST path: ${url.pathname}`);
      assert.equal(body.device_id, info.device_id, 'Update must target the exact enrolled fixture device');
      assert.equal(body.route, 'native');
      assert.equal(body.profile, 'operator');
      assert.match(body.request_id, /^[A-Za-z0-9_-]{1,128}$/);
      assert(body.identity_key);
      const record = {path:url.pathname, device_id:body.device_id, route:body.route, profile:body.profile, request_id:body.request_id};
      posts.push(record);
      if (postGate) await postGate.wait;
      const response = await route.fetch();
      record.status = response.status();
      if (loseNextUpdateReply) {
        loseNextUpdateReply = false;
        assert(response.ok(), 'The fixture must accept the update before the browser response is intentionally lost');
        return route.abort('failed');
      }
      return route.fulfill({response});
    }
    await route.continue();
  });
  try {
    await page.goto(await launchURL());
    await page.waitForFunction(() => state.connected && state.devices.some(d => d.device_id));
    const openButton = page.getByRole('button', {name:'Open Dashboard update fixture details via native', exact:true});
    await openButton.click();
    await page.waitForFunction(() => devicePanel.data && !devicePanel.loading && devicePanel.data.device.device_id);
    assert.equal(await page.locator('#device-detail-title').textContent(), 'Dashboard update fixture');

    await page.waitForFunction(() => devicePanel.data?.device?.updater?.result === 'up_to_date' && devicePanel.data?.update_action?.enabled, null, {timeout:60000});
    assert.equal(await page.locator('#device-update').isDisabled(), false, 'Baseline up-to-date check must enable the real control');
    assert.equal(await page.locator('#device-update-info').isVisible(),false,'Technical details start collapsed');
    await page.locator('[aria-label="Update information"]').press('Enter');
    assert.equal(await page.locator('#device-update-info').isVisible(),true);
    await page.keyboard.press('Escape');
    assert.equal(await page.locator('#device-update-info').isVisible(),false);
    assert.equal(await page.locator('#device-dialog').evaluate(n=>n.open),true,'Closing help must leave the device panel open');
    await page.locator('[data-close="device-dialog"]').first().click();
    detailGate = gate();
    await page.getByRole('button',{name:'Update agent on Dashboard update fixture via native',exact:true}).click();
    assert.equal(await page.locator('#device-update-status').textContent(),checking,'Show discovery before the details request returns');
    assert.equal(await page.locator('#device-update-progress').isVisible(),true);
    assert.equal(await page.locator('#device-update-bar').getAttribute('value'),null);
    assert.equal(posts.length,0);
    detailGate.release();
    detailGate = null;
    await page.waitForFunction(()=>devicePanel.job?.job_id && !devicePanel.busy);
    const originalJob=await page.evaluate(()=>devicePanel.job.job_id);
    assert.equal(posts.length,1,'One Update click must submit exactly once');
    assert.equal(await page.locator('#device-confirm-dialog').evaluate(n=>n.open),false);
    await page.waitForFunction(()=>document.getElementById('device-update-bar').value===3,null,{timeout:25000});
    assert.match(await page.locator('#device-update-status').textContent(),/Waiting for active work/);
    await page.screenshot({path:path.join(evidenceDir,'agent-update-progress.png')});
    await page.reload();
    await page.waitForFunction(()=>state.connected);
    await page.getByRole('button',{name:'Open Dashboard update fixture details via native',exact:true}).click();
    await page.waitForFunction(id=>devicePanel.job?.job_id===id,originalJob);
    assert.equal(posts.length,1,'Reload must recover the original update without another POST');
    await page.waitForFunction(() => devicePanel.jobAction === 'agent-update' && devicePanel.job?.state === 'succeeded' && devicePanel.data?.device?.updater?.result === 'updated' && devicePanel.data.device.updater.attempt_id === devicePanel.job.job_id, null, {timeout:90000});
    assert.equal(await page.locator('#device-update-status').textContent(),'Updated');
    assert.equal(await page.locator('#device-update-bar').getAttribute('value'),'6');
    assert.equal(posts.length, 1, 'The install action must produce exactly one update POST');
    const install = await page.evaluate(() => ({job_id:devicePanel.job.job_id, state:devicePanel.job.state, attempt_id:devicePanel.data.device.updater.attempt_id, result:devicePanel.data.device.updater.result, version:devicePanel.data.device.build?.version || devicePanel.data.device.version, commit:devicePanel.data.device.build?.commit}));
    assert.equal(install.state, 'succeeded', 'Durable update job must succeed');
    assert.equal(install.job_id, install.attempt_id, 'Supervisor attempt must match retained dashboard job');
    assert.equal(install.result, 'updated');
    assert.equal(install.version, info.candidate_version);
    assert.equal(install.commit, info.candidate_commit, 'Installed candidate must report the signed source commit');
    await page.waitForFunction(() => !devicePanel.busy && !devicePanel.pending);

    // Installed candidate is now the latest signed release. Lose only the browser's HTTP reply,
    // then recover by retained history; no second update POST is allowed.
    loseNextUpdateReply = true;
    postGate = gate();
    await page.locator('#device-update').click();
    assert.equal(await page.locator('#device-update-status').textContent(),checking,'A second check must immediately replace the first install result');
    assert.equal(await page.locator('#device-update-bar').getAttribute('value'),null);
    assert.equal(await page.locator('#device-update').isDisabled(),true);
    postGate.release();
    postGate = null;
    await page.waitForFunction(() => !!devicePanel.pending && !devicePanel.busy);
    assert.equal(posts.length, 2, 'Lost response must correspond to one accepted update request');
    const lostRequestID = await page.evaluate(() => devicePanel.pending.request_id);
    page.once('dialog',dialog=>dialog.accept());
    await page.reload();
    await page.waitForFunction(()=>state.connected);
    await page.getByRole('button',{name:'Open Dashboard update fixture details via native',exact:true}).click();
    await page.waitForFunction(() => !devicePanel.pending && !devicePanel.busy && devicePanel.job?.state === 'succeeded' && devicePanel.data?.device?.updater?.result === 'up_to_date' && devicePanel.data.device.updater.attempt_id === devicePanel.job.job_id, null, {timeout:60000});
    assert.equal(posts.length, 2, 'Read-only recovery must not send another update POST');
    const recovered = await page.evaluate(() => ({job_id:devicePanel.job.job_id, request_id:devicePanel.job.request?.request_id, state:devicePanel.job.state, attempt_id:devicePanel.data.device.updater.attempt_id, result:devicePanel.data.device.updater.result, version:devicePanel.data.device.build?.version || devicePanel.data.device.version}));
    assert.equal(recovered.request_id, lostRequestID);
    assert.equal(recovered.state, 'succeeded');
    assert.equal(recovered.job_id, recovered.attempt_id);
    assert.equal(recovered.result, 'up_to_date');
    assert.equal(recovered.version, info.candidate_version);
    assert.deepEqual(pageErrors, []);
    assert.equal(await page.locator('#device-update-status').textContent(),'No updates found');
    assert.equal(await page.locator('#device-update-progress').isVisible(),false);
    await page.screenshot({path:path.join(evidenceDir,'agent-update-desktop.png')});
    await page.setViewportSize({width:390,height:844});
    assert(await page.locator('#device-dialog').evaluate(n=>n.scrollWidth<=n.clientWidth));
    await page.screenshot({path:path.join(evidenceDir,'agent-update-mobile.png')});
    await page.locator('[data-close="device-dialog"]').first().click();
    await page.setViewportSize({width:1360,height:1000});
    // The inventory snapshot can be older than the route's current grant.
    const detailRoute = '**/api/device-detail?*';
    await page.route(detailRoute, async route => {
      const response = await route.fetch();
      const data = await response.json();
      data.update_action = {enabled:false,reason:'Update permission unavailable'};
      await route.fulfill({json:data});
    });
    await page.getByRole('button',{name:'Update agent on Dashboard update fixture via native',exact:true}).click();
    await page.waitForFunction(() => document.querySelector('#device-update-status').textContent === 'Update permission unavailable');
    assert.equal(posts.length,2,'A disabled grant must not dispatch or show the old no-update result');
    await page.unroute(detailRoute);
    await page.locator('[data-close="device-dialog"]').first().click();
    await checkBrokerUI(page);
    assert.deepEqual(pageErrors, []);
    fs.writeFileSync(path.join(evidenceDir, 'browser-result.json'), JSON.stringify({target_device_id:info.device_id, baseline_version:info.baseline_version, candidate_version:info.candidate_version, installed:{job_id:install.job_id,attempt_id:install.attempt_id,result:install.result,version:install.version,commit:install.commit},lost_reply_recovery:{request_id:lostRequestID,job_id:recovered.job_id,attempt_id:recovered.attempt_id,result:recovered.result,version:recovered.version,second_post_sent:false},posts,page_errors:pageErrors,power_device_action_exec_wake_dispatches:0}, null, 2));
    console.log('Signed device update, no-update receipt and lost-reply recovery verified. Broker UI verified with controlled receipts.');
  } catch(error) {
    // Only owned-fixture state; never launcher URLs, credentials or page HTML.
    const failure = await page.evaluate(() => ({
      connected:typeof state !== 'undefined' && state.connected,
      updater:typeof devicePanel !== 'undefined' ? devicePanel.data?.device?.updater : null,
      job:typeof devicePanel !== 'undefined' && devicePanel.job ? {job_id:devicePanel.job.job_id,state:devicePanel.job.state} : null,
      status:document.getElementById('device-update-status')?.textContent,
      bar:document.getElementById('device-update-bar')?.getAttribute('value')
    })).catch(()=>({}));
    fs.writeFileSync(path.join(evidenceDir,'failure.json'),JSON.stringify({message:error.message,posts,page_errors:pageErrors,...failure},null,2));
    throw error;
  } finally {
    await browser.close();
  }
})().catch(error => {
  console.error(String(error.message).replace(/([?#](?:launch|connect)=)[^\s"']+/g, '$1<redacted>'));
  process.exitCode = 1;
});
