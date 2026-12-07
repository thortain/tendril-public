"use strict";

const devicePanel = { target: null, data: null, generation: 0, restoredGeneration: -1, loading: false, busy: false, pending: null, job: null, diagnostic: null, confirmation: null, observed: 0, updateOpening:false, updateSubmitting:false, updateError:"" };

// Opaque recovery references only: no credentials, commands, output or feed URLs.
function updateReferenceKey(d) { return operatorStorageKey("tendril.update."+encodeURIComponent(targetKey(d)+"/"+d.profile)); }
function rememberDeviceUpdate(envelope, jobID) {
  try { localStorage.setItem(updateReferenceKey(envelope),JSON.stringify({...envelope,job_id:jobID||""})); } catch (_) { }
}
function clearDeviceUpdateReference(d, requestID) {
  try {
    const key = updateReferenceKey(d);
    if (requestID && JSON.parse(localStorage.getItem(key))?.request_id === requestID) localStorage.removeItem(key);
  } catch (_) { }
}
async function restoreDeviceUpdate() {
  const generation=devicePanel.generation, data=devicePanel.data;
  if (!data || devicePanel.restoredGeneration===generation) return;
  devicePanel.restoredGeneration=generation;
  let saved;
  try { saved=JSON.parse(localStorage.getItem(updateReferenceKey(data.device))||"null"); } catch (_) { return; }
  if (!saved || saved.action!=="agent-update" || !saved.request_id || saved.identity_key!==data.identity_key) return;
  try {
    let id=saved.job_id;
    if (!id) {
      const page=await api("/api/jobs?"+new URLSearchParams({device_id:saved.device_id,route:saved.route,limit:"100"}));
      id=(page.jobs||[]).find(j=>j.request_id===saved.request_id && j.profile===saved.profile)?.job_id;
    }
    if (!id) throw new Error("Update outcome unknown. Check history before trying again.");
    const job=await api("/api/jobs/"+encodeURIComponent(id));
    if (generation===devicePanel.generation) { acceptDeviceActionJob(job,"agent-update"); renderDeviceActions(); }
    return !settledDeviceUpdate(job,data.device.updater);
  } catch(error) {
    if (generation===devicePanel.generation) { devicePanel.pending=saved; deviceError(error); renderDeviceActions(); }
  }
  return true;
}

function deviceEnvelope(data = devicePanel.data) {
  const d = data.device;
  return { device_id: d.device_id, route: d.route, profile: d.profile, identity_key: data.identity_key };
}
function deviceError(error) {
  $("device-detail-error").textContent = error.message || String(error);
  $("device-detail-error").hidden = false;
}
async function openDeviceDetails(device, checkForUpdate = false) {
  if (devicePanel.busy) { toast("Wait for the current device action reply."); return; }
  // Keep an uncertain request available even if a different device is opened.
  if (devicePanel.pending && (targetKey(device) !== targetKey(devicePanel.target) || device.profile !== devicePanel.target.profile)) {
    toast("Resolve or save the pending device action before changing devices.");
    showDialog("device-dialog");
    return;
  }
  const changed = !devicePanel.target || targetKey(device) !== targetKey(devicePanel.target) || device.profile !== devicePanel.target.profile;
  if (!changed && checkForUpdate && devicePanel.updateOpening && $("device-dialog").open) return;
  devicePanel.target = device;
  const generation = ++devicePanel.generation;
  devicePanel.updateOpening = checkForUpdate;
  devicePanel.updateError = "";
  devicePanel.previousIdentity = changed ? null : devicePanel.data?.identity_key || devicePanel.previousIdentity;
  devicePanel.data = null;
  devicePanel.loading = false;
  devicePanel.observed = 0;
  if (changed) { devicePanel.job = null; devicePanel.diagnostic = null; $("device-action-status").hidden = true; resetNotificationForm(); }
  $("device-detail-title").textContent = device.name;
  $("device-detail-route").textContent = identityText(device);
  $("device-overview").replaceChildren(element("p", "muted", "Loading current device information…"));
  $("device-detail-error").hidden = true;
  $("device-wake-form").hidden = true;
  $("device-primary-actions").replaceChildren();
  $("device-power-actions").replaceChildren();
  $("device-recent-jobs").replaceChildren();
  $("device-collect").disabled = true;
  $("device-update").disabled = true;
  $("device-update-info").replaceChildren();
  renderDeviceUpdateProgress(checkForUpdate ? checkingForUpdates() : {label:"Loading updater status…",value:null,idle:true});
  $("device-notification-compose").disabled = true;
  $("device-notification-send").disabled = true;
  $("device-wake-send").disabled = true;
  renderDeviceDiagnostic();
  showDialog("device-dialog");
  if (checkForUpdate) $("device-update-title").scrollIntoView({block:"nearest"});
  const recoveringUpdate = await loadDeviceDetails(true);
  if (!checkForUpdate || generation !== devicePanel.generation) return;
  devicePanel.updateOpening = false;
  if (!devicePanel.data) {
    renderDeviceUpdateProgress({label:"Update check unavailable",value:null,kind:"warning"});
    return;
  }
  if (!$("device-dialog").open) return;
  if (!recoveringUpdate && !devicePanel.updateError && !devicePanel.pending) {
    if (canRequestDeviceUpdate()) return requestDeviceUpdate();
    const data = devicePanel.data;
    if (!state.connected || !devicePanel.observed) devicePanel.updateError = "Update check unavailable";
    else if (!data.update_action?.enabled && !deviceUpdating(data.device)) devicePanel.updateError = data.update_action?.reason || "Updater unavailable";
    else if (devicePanel.jobAction !== "agent-update" && deviceBlocked()) devicePanel.updateError = "Device is busy";
  }
  renderDeviceUpdate();
}
async function loadDeviceDetails(resetWake = false) {
  if (!devicePanel.target || devicePanel.loading) return;
  const generation = devicePanel.generation;
  const d = devicePanel.target;
  devicePanel.loading = true;
  try {
    const query = new URLSearchParams({device_id:d.device_id,route:d.route,profile:d.profile});
    const data = await api("/api/device-detail?" + query);
    if (generation !== devicePanel.generation) return;
    if ((devicePanel.data?.identity_key || devicePanel.previousIdentity) && (devicePanel.data?.identity_key || devicePanel.previousIdentity) !== data.identity_key) {
      devicePanel.diagnostic = null;
      devicePanel.job = null;
      if (devicePanel.updateOpening) devicePanel.updateError = "Device identity changed. Check again.";
      deviceError(new Error("The route identity changed. Previous diagnostic data has been cleared."));
      resetWake = true;
    }
    devicePanel.data = data;
    devicePanel.previousIdentity = data.identity_key;
    devicePanel.observed = Date.now();
    renderDeviceOverview();
    renderDeviceActions();
    renderDeviceWake(resetWake);
    renderDeviceRecent();
    return await restoreDeviceUpdate();
  } catch (error) {
    if (generation === devicePanel.generation) {
      deviceError(error);
      // Retain the snapshot as visibly stale, but disable action forms.
      devicePanel.observed = 0;
      renderDeviceActions();
      $("device-wake-send").disabled = true;
      $("device-wake-save").disabled = true;
      $("device-observed-at").textContent = "Refresh failed · showing last known information";
    }
  } finally { if (generation === devicePanel.generation) devicePanel.loading = false; }
}
function renderDeviceOverview() {
  const {device:d,observed_at} = devicePanel.data;
  const i = d.identity || {};
  $("device-detail-title").textContent = d.name;
  $("device-detail-route").textContent = [d.route,d.profile,i.account].filter(Boolean).join(" · ");
  const status = element("div", "device-quick-actions");
  status.append(badge(deviceStatusLabel(d)), element("span", "muted", [i.os,i.arch,d.version].filter(Boolean).join(" · ")));
  const caps = element("div", "capability-row");
  for (const cap of d.capabilities || []) caps.append(element("span", "capability", cap));
  const technical=infoDisclosure("Agent identity and capabilities", detailGrid([
    ["Last seen",formatDate(d.last_seen)],
    ["Host", i.hostname || "Not reported"], ["UID", i.uid || "Not reported",true],
    ["Source revision", d.build?.source_known ? d.build.commit + (d.build.modified ? " (modified)" : " (clean)") : "Not reported", true],
    ["Certificate expires", d.cert_not_after ? formatDate(d.cert_not_after) : "Not reported"],
    ["Supervision", i.supervision || "Not reported"], ["Device ID", d.device_id, true],
  ]),caps);
  technical.id="device-identity-details";
  technical.open=!!$("device-identity-details")?.open;
  status.append(technical);
  $("device-overview").replaceChildren(status);
  $("device-observed-at").textContent = "Inventory checked " + formatDate(observed_at);
}
function deviceBlocked() { return devicePanel.busy || !!devicePanel.pending || !devicePanel.observed || !state.connected || (devicePanel.jobAction!=="diagnostics" && !!devicePanel.job && (!terminalStates.has(devicePanel.job.state) || devicePanel.job.recovery_pending)); }
function renderDeviceActions() {
  const data = devicePanel.data;
  if (!data) return;
  renderDeviceUpdate();
  renderDeviceNotification();
  const d = data.device;
  const focused = document.activeElement?.dataset.deviceAction;
  const command = button("Command", "button secondary", () => { $("device-dialog").close(); openCommand(d); }, "terminal");
  command.dataset.deviceAction = "command";
  command.disabled = deviceBlocked() || !d.online || !supports(d,"exec");
  const files = button("Files", "button secondary", () => { $("device-dialog").close(); openFiles(d); }, "folder");
  files.dataset.deviceAction = "files";
  files.disabled = deviceBlocked() || !d.online || !["files.list","files.read","files.stat"].some(c => supports(d,c));
  $("device-primary-actions").replaceChildren(command,files);
  const cards = [];
  for (const action of data.actions) {
    if (action.id === "diagnostics") {
      $("device-collect").disabled = deviceBlocked() || !action.enabled || (!!devicePanel.job && !terminalStates.has(devicePanel.job.state));
      $("device-collect").title = action.reason || "Collect a fresh read-only snapshot";
      continue;
    }
    // Show the relevant family; Termux gets a clear power limitation.
    if (d.identity?.os === "android" ? ["restart","shutdown"].includes(action.id) : action.id.endsWith("screen")) continue;
    const card = element("div", "device-action-card");
    const control = button(action.label,"button secondary",() => confirmDeviceAction(action.id,action.label),action.id==="restart"?"refresh":"power");
    control.dataset.deviceAction = action.id;
    control.disabled = deviceBlocked() || !action.enabled;
    if (action.reason) { card.title=action.reason; control.setAttribute("aria-description",action.reason); }
    card.append(control);
    cards.push(card);
  }
  $("device-power-actions").replaceChildren(...cards);
  if (d.identity?.os === "android" && d.route !== "adb") $("device-power-actions").append(infoDisclosure("Android power controls",element("p","","Termux cannot restart, shut down or wake Android. Display controls require a separately enrolled ADB route.")));
  $("device-action-recovery").hidden = !devicePanel.pending;
  if (devicePanel.pending) $("device-recovery-id").textContent = "Request " + devicePanel.pending.request_id;
  if (focused) [...document.querySelectorAll("[data-device-action]")].find(n => n.dataset.deviceAction===focused)?.focus({preventScroll:true});
}
function renderDeviceRecent() {
  const data = devicePanel.data;
  if (data.jobs_unavailable) { $("device-recent-jobs").replaceChildren(element("p","muted","Recent history is unavailable from this broker.")); return; }
  const rows = (data.recent_jobs || []).map(job => {
    const row = element("div","device-recent-row");
    row.append(button(human(job.operation) + " · " + formatDate(job.created),"button ghost",() => openJob(job.job_id)),badge(job.state));
    return row;
  });
  $("device-recent-jobs").replaceChildren(...(rows.length ? rows : [element("p","muted","No retained jobs on this route.")]));
}
function renderDeviceWake(reset) {
  const wake = devicePanel.data.wake;
  $("device-wake-section").hidden = !wake.eligible;
  $("device-wake-reason").textContent = wake.reason || "Ready to request a wake, including while this route is offline.";
  $("device-wake-send").disabled = deviceBlocked() || !wake.enabled;
  $("device-wake-save").disabled = deviceBlocked() || !wake.networks.length;
  $("device-wake-remove").disabled = deviceBlocked() || !wake.configured;
  $("device-wake-form").hidden = !wake.eligible;
  if (reset) {
    $("device-wake-mac").value = wake.setting.mac || "";
    const options = wake.networks.map(n => { const o = element("option","",n.label); o.value=n.id; return o; });
    $("device-wake-network").replaceChildren(...options);
    if (wake.setting.network) $("device-wake-network").value = wake.setting.network;
  }
}
async function saveDeviceWake(remove = false) {
  if (deviceBlocked() || !devicePanel.data) return;
  const generation = devicePanel.generation;
  devicePanel.busy = true;
  try {
    await api("/api/device-wake",{method:"POST",body:{...deviceEnvelope(),mac:remove?"":$("device-wake-mac").value.trim(),network:remove?"":$("device-wake-network").value}});
    if (generation !== devicePanel.generation) return;
    $("device-detail-error").hidden = true;
    await loadDeviceDetails(true);
    toast(remove ? "Wake settings removed" : "Wake settings saved locally");
  } catch(error) { if (generation===devicePanel.generation) deviceError(error); }
  finally { devicePanel.busy=false; if (devicePanel.data) { renderDeviceActions(); renderDeviceWake(false); } }
}
async function confirmDeviceAction(action,label) {
  if (deviceBlocked() || !devicePanel.data) return;
  const data = devicePanel.data, d = data.device;
  devicePanel.confirmation = {...deviceEnvelope(data),action,request_id:uuid(),confirmed:true};
  $("device-confirm-title").textContent = label + " " + d.name + "?";
  $("device-confirm-target").textContent = identityText(d);
  $("device-confirm-warning").textContent = action === "wake" ? "Send a Wake-on-LAN packet to the saved Ethernet MAC on the selected private LAN. Hardware and firmware must already support wake." : action.endsWith("screen") ? "This changes the display state of this Android device. It does not power on or shut down the device." : "This affects the entire device, including other users. Running jobs, terminals, transfers and unsaved work may be interrupted. A successful command reply does not prove the power transition completed.";
  $("device-confirm-activity").textContent = "Checking active jobs…";
  $("device-confirm-send").textContent = label;
  showDialog("device-confirm-dialog");
  try {
    const result = await api("/api/jobs?"+new URLSearchParams({device_id:d.device_id,state:"active",limit:"1"}));
    if (devicePanel.confirmation?.action===action && devicePanel.confirmation?.identity_key===data.identity_key) $("device-confirm-activity").textContent = `${result.total || 0} active job(s) reported across this device's routes. Interactive sessions, transfers and other applications may also be running.`;
  } catch { $("device-confirm-activity").textContent = "Active jobs could not be checked. Other work may be running."; }
}
async function sendDeviceAction(envelope) {
  if (deviceBlocked() || !devicePanel.data) return;
  if (!["diagnostics","wake","agent-update","notification"].includes(envelope.action) && !envelope.valid_until) envelope.valid_until=Math.floor(Date.now()/1000)+25;
  devicePanel.busy=true;
  if (envelope.action==="agent-update") { devicePanel.updateSubmitting=true; devicePanel.updateError=""; devicePanel.job=null; devicePanel.jobAction="agent-update"; rememberDeviceUpdate(envelope); }
  $("device-detail-error").hidden=true;
  renderDeviceActions(); renderDeviceWake(false);
  try {
    const updating = envelope.action === "agent-update";
    const notifying = envelope.action === "notification";
    const {action, ...typedBody} = envelope;
    const result = await api(notifying ? "/api/device-notification" : updating ? "/api/device-update" : "/api/device-action",{method:"POST",body:updating || notifying ? typedBody : envelope});
    if (envelope.action === "wake") {
      $("device-action-status").textContent = result.message;
      $("device-action-status").hidden = false;
    } else {
      if (!result.job_id) throw new Error("No recoverable job ID was returned.");
      acceptDeviceActionJob(result,envelope.action);
    }
  } catch(error) {
    if (error.uncertain || ![400,401,403,404,409,413].includes(error.status)) {
      devicePanel.pending=envelope;
      $("device-action-status").hidden=true;
    } else if(envelope.action==="agent-update") {
      clearDeviceUpdateReference(envelope,envelope.request_id);
      devicePanel.updateError="Update request declined";
    }
    deviceError(error);
  } finally {
    devicePanel.busy=false;
    devicePanel.updateSubmitting=false;
    renderDeviceActions(); renderDeviceWake(false);
    await loadDeviceDetails();
  }
}
function acceptDeviceActionJob(job,action) {
  if (devicePanel.pending?.request_id===job.request?.request_id) devicePanel.pending=null;
  devicePanel.job=job;
  devicePanel.jobAction=action;
  if (action==="diagnostics") { devicePanel.diagnostic=job; renderDeviceDiagnostic(); }
  else if (action==="agent-update") {
    $("device-action-status").hidden=true;
    if(job.request?.request_id) rememberDeviceUpdate({...deviceEnvelope(),action,request_id:job.request.request_id,recover:!!job.request.recover},job.job_id);
    renderDeviceUpdate();
  }
  else if (action==="notification") { $("device-action-status").hidden=true; resetNotificationForm(); renderDeviceNotification(); }
  else {
    $("device-action-status").replaceChildren(element("span","","Request retained · "+human(job.state)+". This is not confirmation of a power transition. "),button("View action result","button ghost",()=>openJob(job.job_id)));
    $("device-action-status").hidden=false;
  }
}
function updateProgressElement(model, compact=false) {
  const wrap=element("div","update-progress-summary"+(compact?" compact":""));
  wrap.append(element("span","",model.label));
  const bar=element("progress");
  setUpdateBar(bar,model);
  bar.setAttribute("aria-label","Agent update progress");
  wrap.append(bar); return wrap;
}
function renderDeviceUpdateProgress(model) {
  const status=$("device-update-status"), signature=JSON.stringify([model.label,model.kind]);
  if(status.dataset.signature!==signature) {
    status.replaceChildren(icon(model.kind==="success"?"check":model.kind==="warning"?"alert":model.active?"refresh":"download"),element("span","",model.label));
    status.dataset.signature=signature;
  }
  status.className="update-status "+(model.kind||"");
  const progress=$("device-update-progress");
  progress.hidden=!model.active && model.value===null;
  progress.classList.toggle("active",!!model.active);
  progress.setAttribute("aria-busy",String(!!model.active));
  setUpdateBar($("device-update-bar"),model);
}
function canRequestDeviceUpdate() {
  const data = devicePanel.data;
  if (!data?.update_action?.enabled || deviceBlocked() || deviceUpdating(data.device)) return false;
  const job = devicePanel.jobAction === "agent-update" ? devicePanel.job : null;
  return job?.state !== "succeeded" || data.device.updater?.attempt_id === job.job_id;
}
function settledDeviceUpdate(job, updater) {
  if (!job || !terminalStates.has(job.state) || job.recovery_pending || job.state === "outcome_unknown") return false;
  return job.state !== "succeeded" || (updater?.attempt_id === job.job_id && updater.state === "ready" && ["updated","up_to_date","failed"].includes(updater.result));
}
function renderDeviceUpdate() {
  const data=devicePanel.data;
  if(!data) return;
  const d=data.device,u=d.updater,action=data.update_action;
  const job=devicePanel.jobAction==="agent-update"?devicePanel.job:null;
  const control=$("device-update");
  control.disabled=devicePanel.updateOpening || !canRequestDeviceUpdate();
  control.replaceChildren(icon("download"),document.createTextNode("Update"));
  control.title=action?.reason || (d.online?"Update agent":"Recover and update agent");
  let model=updateProgressModel(u,job);
  if(devicePanel.updateOpening || devicePanel.updateSubmitting) model=checkingForUpdates();
  else if(devicePanel.pending?.action==="agent-update") model={label:"Outcome unknown — check history",value:null,kind:"warning"};
  else if(devicePanel.updateError) model={label:devicePanel.updateError,value:null,kind:"warning"};
  else if(model.idle && !action?.enabled) model.label=d.online?"Updater unavailable":"Offline";
  else if(model.idle && !d.online) model.label="Recovery ready";
  renderDeviceUpdateProgress(model);
  const info=$("device-update-info");
  info.replaceChildren(detailGrid([
    ["Version",d.build?.version||d.version||"Not reported"],
    ["Updater",u?.independent?"Connected independently":d.online&&u?.available?"Through the agent":"Unavailable"],
    ["Policy",u?.manual_only?"Manual":"Automatic checks"],
    ["Last check",u?.checked_at&&!u.checked_at.startsWith("0001-")?formatDate(u.checked_at):"Not reported"],
  ]));
  if(action?.reason) info.append(element("p","",action.reason));
  if(u?.error_code) info.append(element("p","mono",u.error_code));
  const id=job?.job_id || u?.attempt_id;
  if(id) info.append(button("History","button ghost",()=>openJob(id),"jobs"));
  if(settledDeviceUpdate(job,u)) clearDeviceUpdateReference(d,job.request?.request_id);
}
async function requestDeviceUpdate() {
  if(devicePanel.updateOpening || !canRequestDeviceUpdate()) return;
  await sendDeviceAction({...deviceEnvelope(),action:"agent-update",request_id:uuid(),recover:!devicePanel.data.device.online});
}
function renderDeviceDiagnostic() {
  const job = devicePanel.diagnostic;
  if (!job) {
    $("device-diagnostic-time").textContent="";
    $("device-diagnostic-result").replaceChildren(); return;
  }
  $("device-diagnostic-time").textContent = human(job.state)+" · "+formatDate(job.finished_at || job.updated || job.created)+" · "+(job.identity?.account || "execution account not yet reported");
  const nodes=[];
  if (job.result?.error) nodes.push(element("p","inline-error",job.result.error));
  if (job.result?.truncated) nodes.push(element("p","job-message warning","Output was truncated. This is a partial snapshot."));
  for (const field of ["stdout","stderr"]) {
    if (!job.result?.[field]) continue;
    try {
      const text = new TextDecoder("utf-8").decode(decodeBytes(job.result[field]));
      if (field==="stderr") { nodes.push(element("pre","device-diagnostic-output",text)); continue; }
      for (const part of text.split(/^TENDRIL_SECTION /m)) {
        if (!part.trim()) continue;
        const first = part.indexOf("\n");
        const section = element("section","device-diagnostic-card");
        section.append(element("h4","",first<0?"Observation":part.slice(0,first).trim()),element("pre","device-diagnostic-output",first<0?part:part.slice(first+1).trim()));
        nodes.push(section);
      }
    } catch(error) { nodes.push(element("p","inline-error",error.message)); }
  }
  if (!nodes.length) nodes.push(element("p","muted",terminalStates.has(job.state)?"No diagnostic output was recorded.":"Waiting for the endpoint's read-only snapshot…"));
  nodes.push(button("View retained diagnostic job","button ghost",()=>openJob(job.job_id)));
  $("device-diagnostic-result").replaceChildren(...nodes);
}
async function recoverDeviceAction() {
  const pending = devicePanel.pending;
  if (!pending || devicePanel.busy) return;
  devicePanel.busy=true;
  try {
    if (pending.action==="wake") {
      const receipt=await api("/api/device-wake?"+new URLSearchParams({device_id:pending.device_id,route:pending.route,profile:pending.profile,identity_key:pending.identity_key,request_id:pending.request_id}));
      devicePanel.pending=null;
      $("device-action-status").textContent=receipt.message;
      $("device-action-status").hidden=false;
      $("device-detail-error").hidden=true;
      return;
    }
    const result=await api("/api/jobs?"+new URLSearchParams({device_id:pending.device_id,route:pending.route,limit:"100"}));
    const summary=(result.jobs||[]).find(j=>j.request_id===pending.request_id && j.profile===pending.profile);
    if (!summary) throw new Error("Not found in the most recent 100 jobs. This does not prove the request was rejected. Keep the reference and inspect history before further action.");
    const job=await api("/api/jobs/"+encodeURIComponent(summary.job_id));
    acceptDeviceActionJob(job,pending.action);
    $("device-detail-error").hidden=true;
  } catch(error) { deviceError(error); }
  finally { devicePanel.busy=false; renderDeviceActions(); renderDeviceWake(false); }
}

$("device-collect").addEventListener("click",()=>sendDeviceAction({...deviceEnvelope(),action:"diagnostics",request_id:uuid()}));
$("device-update").addEventListener("click",requestDeviceUpdate);
$("device-refresh").addEventListener("click",()=>loadDeviceDetails(true));
$("device-wake-form").addEventListener("submit",e=>{e.preventDefault();saveDeviceWake();});
$("device-wake-remove").addEventListener("click",()=>saveDeviceWake(true));
$("device-wake-send").addEventListener("click",()=>confirmDeviceAction("wake","Send wake packet to"));
$("device-confirm-send").addEventListener("click",()=>{ const envelope=devicePanel.confirmation; $("device-confirm-dialog").close(); if(envelope) sendDeviceAction(envelope); });
$("device-recover").addEventListener("click",recoverDeviceAction);
$("device-save-reference").addEventListener("click",()=>{ if(devicePanel.pending) downloadBytes(JSON.stringify(devicePanel.pending,null,2),"tendril-device-action-"+devicePanel.pending.request_id+".json","application/json"); });
window.addEventListener("beforeunload",event=>{if(devicePanel.pending || devicePanel.busy){event.preventDefault();event.returnValue="";}});
let deviceTickBusy=false;
setInterval(async()=>{
  if(document.hidden || !$("device-dialog").open || deviceTickBusy || !devicePanel.data) return;
  deviceTickBusy=true;
  const generation=devicePanel.generation;
  const job=devicePanel.job, action=devicePanel.jobAction;
  const stillCurrent=()=>generation===devicePanel.generation && devicePanel.job?.job_id===job?.job_id && devicePanel.jobAction===action;
  try {
    if(job && (!terminalStates.has(job.state) || job.recovery_pending)) {
      const next=await api("/api/jobs/"+encodeURIComponent(job.job_id));
      // A newer action can replace a diagnostic while this read is in flight.
      // Its reply must keep its own job identity and action classification.
      if(stillCurrent()) {acceptDeviceActionJob(next,action);renderDeviceActions();}
    }
    if(generation===devicePanel.generation && Date.now()-devicePanel.observed>(deviceUpdating(devicePanel.data.device)||devicePanel.jobAction==="agent-update"?1000:10000)) await loadDeviceDetails();
  } catch(error) { if(stillCurrent()) deviceError(error); }
  finally {deviceTickBusy=false;}
},2500);
