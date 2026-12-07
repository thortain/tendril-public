// One explicitly selected test notification, through the real dashboard form.
// info JSON: {port,state_dir,device_id,route,profile,evidence_dir,lose_reply?}
// Browser POSTs are restricted to session creation and notification delivery.
const fs=require('node:fs'), path=require('node:path'), crypto=require('node:crypto'), assert=require('node:assert/strict');
const [infoFile,playwrightPath,chromiumPath]=process.argv.slice(2);
const info=JSON.parse(fs.readFileSync(infoFile,'utf8').replace(/^\uFEFF/,''));
const origin=`http://127.0.0.1:${info.port}`;
assert(info.device_id&&info.route&&info.profile&&info.state_dir&&info.evidence_dir);
async function launchURL(){
 const key=fs.readFileSync(path.join(info.state_dir,`launcher-${info.port}.key`),'utf8').trim(),nonce=crypto.randomBytes(32).toString('base64url');
 const p=await fetch(origin+'/api/launch-proof',{method:'POST',headers:{'X-Tendril-Nonce':nonce},redirect:'error'});assert.equal(p.status,200);assert.equal((await p.json()).proof,crypto.createHmac('sha256',key).update('tendril-launch-proof-v1:'+nonce).digest('base64url'));
 const r=await fetch(origin+'/api/launch',{method:'POST',headers:{Authorization:'Bearer '+key},redirect:'error'});assert.equal(r.status,200);const u=(await r.json()).url;assert.equal(new URL(u).origin,origin);return u;
}
(async()=>{
 const {chromium}=require(playwrightPath), browser=await chromium.launch({headless:true,executablePath:chromiumPath});
 const context=await browser.newContext({viewport:{width:1360,height:1000},serviceWorkers:'block'}),page=await context.newPage(),posts=[],errors=[];
 fs.mkdirSync(info.evidence_dir,{recursive:true});page.on('pageerror',e=>errors.push(e.message));
 await context.route('**/*',async route=>{
  const r=route.request(),u=new URL(r.url());if(u.origin!==origin)return route.abort('blockedbyclient');
  if(r.method()==='POST'&&u.pathname!=='/api/session'){
   assert.equal(u.pathname,'/api/device-notification','Only a notification may be dispatched');
   const b=r.postDataJSON();assert.equal(b.device_id,info.device_id);assert.equal(b.route,info.route);assert.equal(b.profile,info.profile);assert(b.identity_key&&b.notification_session);assert.equal(posts.length,0,'Never resend a notification during recovery');
   posts.push({request_id:b.request_id});const reply=await route.fetch();posts[0].status=reply.status();assert.equal(reply.status(),202);
   if(info.lose_reply)return route.abort('failed');return route.fulfill({response:reply});
  }
  return route.continue();
 });
 try{
  await page.goto(await launchURL());
  await page.waitForFunction(id=>state.connected&&state.devices.some(d=>d.device_id===id),info.device_id);
  const target=await page.evaluate(i=>state.devices.find(d=>d.device_id===i.device_id&&d.route===i.route&&d.profile===i.profile),info);
  await page.getByRole('button',{name:`Open ${target.name} details via ${info.route}`,exact:true}).click();
  await page.waitForFunction(()=>devicePanel.data?.notification_action?.enabled&&!devicePanel.loading,null,{timeout:30000});
  await page.locator('#device-notification-compose').click();
  await page.locator('#device-notification-message').fill('Draft that is cancelled.');
  await page.locator('#device-notification-cancel').click();assert.equal(posts.length,0);
  await page.locator('#device-notification-compose').click();
  await page.locator('#device-notification-title').fill('Tendril notification check');
  await page.locator('#device-notification-message').fill('Notifications are connected. No action is required.');
  assert.equal(posts.length,0,'Opening/typing must not dispatch');
  await page.locator('#device-notification-form').screenshot({path:path.join(info.evidence_dir,'compose.png')});
  await page.locator('#device-notification-send').click();
  if(info.lose_reply){
   await page.waitForFunction(()=>devicePanel.pending&&!devicePanel.busy);
   await page.locator('#device-recover').click();
  }
  await page.waitForFunction(()=>devicePanel.jobAction==='notification'&&devicePanel.job&&terminalStates.has(devicePanel.job.state)&&!devicePanel.pending,null,{timeout:45000});
  const job=await page.evaluate(()=>devicePanel.job);assert.equal(job.request.request_id,posts[0].request_id);assert.equal(job.state,'succeeded',JSON.stringify(job.result));assert.equal(posts.length,1);assert.deepEqual(errors,[]);
  await page.locator('#device-notification-status').screenshot({path:path.join(info.evidence_dir,'result.png')});
  await page.setViewportSize({width:390,height:844});assert(await page.locator('#device-dialog').evaluate(n=>n.scrollWidth<=n.clientWidth));
  await page.locator('#device-notification-compose').click();
  await page.locator('#device-notification-form').screenshot({path:path.join(info.evidence_dir,'mobile-compose.png')});
  // A simulated availability change checks the draft fence; it does not dispatch.
  await page.evaluate(()=>{devicePanel.data.device.notification.session_id='f'.repeat(32);renderDeviceNotification();});
  assert(await page.locator('#device-notification-send').isDisabled());
  await page.locator('#device-notification-cancel').click();
  const evidence={job_id:job.job_id,request_id:job.request.request_id,state:job.state,identity:job.identity,operation:job.request.operation,provider_message:Buffer.from(job.result.stdout||'','base64').toString(),notification_posts:posts.length,lost_reply_recovered:!!info.lose_reply,forbidden_dispatches:0,page_errors:errors};
  fs.writeFileSync(path.join(info.evidence_dir,'result.json'),JSON.stringify(evidence,null,2));console.log(JSON.stringify(evidence));
 }catch(e){fs.writeFileSync(path.join(info.evidence_dir,'failure.json'),JSON.stringify({error:e.message,posts,observed:await page.evaluate(()=>typeof devicePanel==='undefined'?null:{action:devicePanel.data?.notification_action,notification:devicePanel.data?.device?.notification,job:devicePanel.job,pending:!!devicePanel.pending}).catch(()=>null)},null,2));throw e;}
 finally{await browser.close();}
})().catch(e=>{console.error(String(e.message).replace(/([?#](?:launch|connect)=)[^\s"']+/g,'$1<redacted>'));process.exitCode=1;});
