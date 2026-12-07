"use strict";

function checkingForUpdates() {
  return {label:"Checking for updates…", value:null, active:true};
}

// The manager reports installation phases only after selecting a signed candidate.
function updateProgressModel(updater, job = null, now = Date.now()) {
  const u = updater;
  const matched = !job || u?.attempt_id === job.job_id;
  const fresh = u && now - Date.parse(u.updated) >= -1000 && now - Date.parse(u.updated) < 20000;
  if (job && ["failed", "cancelled", "timed_out", "expired", "outcome_unknown"].includes(job.state))
    return {label:job.state === "outcome_unknown" ? "Outcome unknown" : "Update " + job.state.replaceAll("_", " "), value:null, kind:"warning"};
  if (!matched) {
    if (job.state === "succeeded" && now - Date.parse(job.finished_at) >= 20000)
      return {label:"Waiting for confirmation",value:null,active:true};
    return checkingForUpdates();
  }
  if (u?.state === "checking") {
    if (!fresh) return {label:"Waiting for connection", value:null, kind:"warning", active:true};
    const p = u.progress;
    const stages = {downloading:["Downloading",1], verifying:["Verifying",2], waiting:["Waiting for active work",3], installing:["Installing",4], reconnecting:["Reconnecting",5], rolling_back:["Restoring previous version",5]};
    if (!p || !Object.hasOwn(stages, p.stage)) return checkingForUpdates();
    let [label,value] = stages[p.stage];
    if (p.stage === "downloading" && p.bytes_total > 0 && p.bytes_done >= 0 && p.bytes_done <= p.bytes_total) {
      const fraction = p.bytes_done / p.bytes_total;
      label += " " + Math.floor(fraction*100) + "%";
      value += fraction;
    }
    return {label,value,active:true,kind:p.stage === "rolling_back" ? "warning" : "normal"};
  }
  if (job && job.state !== "succeeded") {
    if (u?.result === "up_to_date") return checkingForUpdates();
    return {label:"Waiting for confirmation",value:null,active:true};
  }
  if (u?.state === "ready" && u.result === "updated") return {label:"Updated",value:6,kind:"success"};
  if (u?.state === "ready" && u.result === "up_to_date") return {label:"No updates found",value:null,kind:"success"};
  if (u?.state === "ready" && u.result === "unknown") return {label:"Outcome unknown",value:null,kind:"warning"};
  if (u?.state === "ready" && u.result === "failed") {
    const errors = {UPDATE_EXPIRED:"Release expired",UPDATE_BUSY:"Active work — update deferred",UPDATE_RECOVERY_BLOCKED:"Recovery blocked"};
    return {label:errors[u.error_code] || "Update failed",value:null,kind:"warning"};
  }
  return {label:"Ready",value:null,idle:true};
}

function setUpdateBar(bar, model) {
  bar.max = 6;
  if (model.value === null) bar.removeAttribute("value"); else bar.value = model.value;
  bar.setAttribute("aria-valuetext", model.label);
}

function deviceUpdating(device) {
  const u=device?.updater, age=Date.now()-Date.parse(u?.updated);
  return !device?.revoked && u?.state === "checking" && age >= -1000 && age < 20000;
}

function deviceStatusLabel(device) {
  if (device.revoked) return "revoked";
  if (!deviceUpdating(device)) return device.online ? "online" : "offline";
  const stage = device.updater.progress?.stage;
  return !stage || stage === "checking" ? "checking" : "updating";
}
