"use strict";
let diagnosticMode = false, diagnosticBusy = false;
const diagnosticSent = new Map();

// Never send Error.message, stack, filename, URL, input values or DOM content.
function diagnosticBrowser(code) {
  if (!state.csrf || !diagnosticMode) return;
  const key = code + state.view, now = Date.now();
  if (now - (diagnosticSent.get(key) || 0) < 10000) return;
  diagnosticSent.set(key, now);
  api("/api/diagnostics/browser", {method:"POST", body:{code, view:state.view}}).catch(() => {});
}
window.addEventListener("error", () => diagnosticBrowser("SCRIPT_ERROR"));
window.addEventListener("unhandledrejection", () => diagnosticBrowser("UNHANDLED_REJECTION"));

function diagnosticFailure(error) {
  $("diagnostic-error").textContent = error.message || "Diagnostics are temporarily unavailable.";
  $("diagnostic-error").hidden = false;
}
function renderDiagnostics(data) {
  diagnosticMode = !!data.development;
  $("diagnostic-mode").textContent = diagnosticMode
    ? "Enabled until " + formatDate(data.development_until)
    : "Off · essential errors and job observations are still recorded";
  $("diagnostic-toggle").textContent = diagnosticMode ? "Turn off development mode" : "Enable for 30 minutes";
  $("diagnostic-health").replaceChildren(
    line("Local logs", data.persistent ? "Saved privately · at most 1 MiB on disk" : "Memory only · local log storage is unavailable"),
    line("Companion build", (data.build?.version || "Unknown") + " · " + (data.build?.commit || "Unknown source").slice(0,12) + (data.build?.modified ? " · modified" : "")),
    line("Rate-limited events", String(data.dropped || 0)),
  );
  const rows = (data.events || []).slice(-150).reverse().map(e => {
    const row = element("div", "diagnostic-event");
    row.append(element("time", "muted", formatDate(e.time)), element("strong", "", e.code.replaceAll("_", " ")),
      element("span", "", [e.kind, e.resource, e.operation, e.state, e.status ? "HTTP " + e.status : "", e.duration_ms ? e.duration_ms + " ms" : "", e.job_id ? "Job " + e.job_id.slice(0,8) : ""].filter(Boolean).join(" · ")));
    return row;
  });
  $("diagnostic-events").replaceChildren(...(rows.length ? rows : [element("p","muted","No observations yet. Use the workspace, then refresh.")]));
}
async function refreshDiagnostics() {
  if (!state.csrf || diagnosticBusy) return;
  diagnosticBusy = true;
  try { renderDiagnostics(await api("/api/diagnostics")); $("diagnostic-error").hidden = true; }
  catch (error) { diagnosticFailure(error); }
  finally { diagnosticBusy = false; }
}
$("diagnostic-toggle").addEventListener("click", async () => {
  const control = $("diagnostic-toggle"); control.disabled = true;
  try {
    renderDiagnostics(await api("/api/diagnostics", {method:"POST", body:{enabled:!diagnosticMode}}));
    $("diagnostic-error").hidden = true;
  } catch (error) { diagnosticFailure(error); }
  finally { control.disabled = false; }
});
$("diagnostic-refresh").addEventListener("click", refreshDiagnostics);
$("diagnostic-export").addEventListener("click", async () => {
  const control = $("diagnostic-export"); control.disabled = true;
  try {
    const data = await api("/api/diagnostics/export");
    downloadBytes(new TextEncoder().encode(JSON.stringify(data,null,2)), "tendril-diagnostics.json", "application/json");
    $("diagnostic-error").hidden = true;
  } catch (error) { diagnosticFailure(error); }
  finally { control.disabled = false; }
});
if (state.view === "diagnostics") refreshDiagnostics();
// A tab reload or another tab's toggle must not silently disable browser capture.
setInterval(() => { if (state.csrf && !document.hidden) refreshDiagnostics(); }, 15000);
