"use strict";

function resetNotificationForm() {
  devicePanel.notificationDraft = null;
  $("device-notification-form").hidden = true;
  $("device-notification-form").reset();
  $("device-notification-count").textContent = "0 / 240";
}
function notificationSessionChanged() {
  const draft = devicePanel.notificationDraft;
  return !!draft && (draft.identity_key !== devicePanel.data?.identity_key || draft.session !== devicePanel.data?.device?.notification?.session_id);
}
function renderDeviceNotification() {
  const data = devicePanel.data;
  if (!data) return;
  const action = data.notification_action;
  const changed = notificationSessionChanged();
  const blocked = deviceBlocked() || !action?.enabled;
  $("device-notification-compose").disabled = blocked || !!devicePanel.notificationDraft;
  $("device-notification-compose").title = action?.reason || "Send a short message through this device's notification service";
  $("device-notification-availability").textContent = changed
    ? "The notification session changed. Cancel and reopen the form to choose the current recipient session."
    : action?.reason || "Send a short message to the current notification session on this device.";
  const invalid = !$("device-notification-title").value.trim() || !$("device-notification-message").value.trim();
  $("device-notification-send").disabled = blocked || changed || invalid || !devicePanel.notificationDraft;
  $("device-notification-cancel").disabled = devicePanel.busy;
  $("device-notification-title").disabled = devicePanel.busy || !!devicePanel.pending;
  $("device-notification-message").disabled = devicePanel.busy || !!devicePanel.pending;
  const job = devicePanel.jobAction === "notification" ? devicePanel.job : null;
  const status = $("device-notification-status");
  status.hidden = !job;
  if (!job) return;
  let message = "Notification request retained · " + human(job.state) + ". Waiting for the device's notification service.";
  if (job.state === "succeeded") message = "Accepted by the device's notification service. Display and reading are not confirmed; notification settings may hide the banner.";
  else if (job.state === "outcome_unknown" || job.recovery_pending) message = "Notification delivery is unknown. It may have appeared. Inspect the retained result before sending another notification.";
  else if (terminalStates.has(job.state)) message = "Notification request " + human(job.state) + ". Open the retained result for details.";
  status.replaceChildren(element("span","",message),button("View notification result","button ghost",()=>openJob(job.job_id)));
}
$("device-notification-compose").addEventListener("click",()=>{
  if (deviceBlocked() || !devicePanel.data?.notification_action?.enabled || devicePanel.notificationDraft) return;
  devicePanel.notificationDraft = {identity_key:devicePanel.data.identity_key, session:devicePanel.data.device.notification.session_id};
  $("device-notification-form").hidden = false;
  $("device-notification-title").value = "Tendril";
  renderDeviceNotification();
  $("device-notification-title").focus();
});
$("device-notification-cancel").addEventListener("click",()=>{
  if (devicePanel.busy) return;
  resetNotificationForm(); renderDeviceNotification(); $("device-notification-compose").focus();
});
for (const id of ["device-notification-title","device-notification-message"]) $(id).addEventListener("input",()=>{
  $("device-notification-count").textContent = $("device-notification-message").value.length + " / 240";
  renderDeviceNotification();
});
$("device-notification-form").addEventListener("submit",event=>{
  event.preventDefault();
  if (deviceBlocked() || !devicePanel.notificationDraft || notificationSessionChanged() || !devicePanel.data?.notification_action?.enabled || $("device-notification-send").disabled) return;
  sendDeviceAction({...deviceEnvelope(),action:"notification",request_id:uuid(),notification_session:devicePanel.notificationDraft.session,notification_title:$("device-notification-title").value,notification_message:$("device-notification-message").value});
});
