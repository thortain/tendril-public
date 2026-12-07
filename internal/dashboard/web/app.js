"use strict";

// Launch authorization is consumed once and removed from the address bar before
// any requests. The broker credential is never present in this application.
let launchCode = null;
let authGeneration = 0;
let signInMode = "";
let firstConnectionFailure = null;
let lastActivitySent = -Infinity;
let activitySerial = 0;
let operatorScope = "";
let browserDeadline = 0;
function operatorStorageKey(key) { return operatorScope ? key + "." + operatorScope : key; }
const desktopHost = window.tendrilDesktop === true;
function consumeLaunchCode() {
  const fragment = new URLSearchParams(location.hash.slice(1));
  if (!fragment.has("connect")) return false;
  launchCode = fragment.get("connect");
  authGeneration++;
  history.replaceState(null, "", location.pathname + location.search);
  return true;
}
consumeLaunchCode();

const $ = (id) => document.getElementById(id);
const terminalStates = new Set([
  "succeeded",
  "failed",
  "cancelled",
  "timed_out",
  "expired",
  "outcome_unknown",
]);
const state = {
  csrf: "",
  devices: [],
  jobs: [],
  total: 0,
  limit: 15,
  offset: 0,
  counts: {},
  busy: false,
  refreshing: false,
  connected: false,
  lastUpdated: null,
  view: "devices",
  selectedJob: null,
  selectedJobId: null,
  fileJob: null,
  filePollTimer: null,
  filePollActive: false,
  fileContext: null,
  fileGeneration: 0,
  fileNavigation: null,
  fileWorkspaceKey: "",
  fileRestoreAttempted: false,
  fileHistories: new Map(),
  fileMemory: readFileMemory(),
  fileNavSignature: "",
  pendingFileContext: null,
  pending: null,
  pendingSource: null,
  pollTimer: null,
  toastTimer: null,
  deviceSignature: "",
  jobsGeneration: 0,
  sessionBusy: false,
  cancelBusy: false,
};

function element(tag, className = "", text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined && text !== null) node.textContent = String(text);
  return node;
}
function icon(name) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("aria-hidden", "true");
  const use = document.createElementNS("http://www.w3.org/2000/svg", "use");
  use.setAttribute("href", "#i-" + name);
  svg.append(use);
  return svg;
}
function button(text, className, handler, iconName) {
  const node = element("button", className);
  node.type = "button";
  if (iconName) node.append(icon(iconName));
  node.append(document.createTextNode(text));
  node.addEventListener("click", handler);
  return node;
}
function infoDisclosure(label, ...content) {
  const details=element("details","info-disclosure"), summary=element("summary");
  summary.setAttribute("aria-label",label); summary.title=label; summary.append(icon("info"));
  const body=element("div","info-body"); body.append(...content); details.append(summary,body);
  return details;
}
function executableName(value) {
  return String(value || "Command")
    .split(/[\\/]/)
    .pop();
}
function human(value) {
  return String(value || "unknown").replaceAll("_", " ");
}
function formatDate(value) {
  const date = new Date(value);
  return Number.isNaN(date.getTime())
    ? "Not recorded"
    : date.toLocaleString(undefined, {
        dateStyle: "medium",
        timeStyle: "short",
      });
}
function relativeTime(value) {
  const date = new Date(value);
  if (!value || Number.isNaN(date.getTime()) || date.getFullYear() < 2000)
    return "Not observed";
  const seconds = Math.max(0, Math.floor((Date.now() - date.getTime()) / 1000));
  if (seconds < 10) return "just now";
  if (seconds < 60) return seconds + "s ago";
  if (seconds < 3600) return Math.floor(seconds / 60) + "m ago";
  if (seconds < 86400) return Math.floor(seconds / 3600) + "h ago";
  return Math.floor(seconds / 86400) + "d ago";
}
function sizeLabel(value) {
  const size = Number(value) || 0;
  return size < 1024
    ? size + " B"
    : size < 1048576
      ? (size / 1024).toFixed(1) + " KiB"
      : (size / 1048576).toFixed(1) + " MiB";
}
function targetKey(device) {
  return JSON.stringify([device.device_id, device.route]);
}
function targetFor(key) {
  return state.devices.find((device) => targetKey(device) === key);
}
function jobDevice(job) {
  const request = job.request || job;
  return state.devices.find(
    (device) =>
      device.device_id === request.device_id && device.route === request.route,
  );
}
function targetLabel(device) {
  return (
    device.name +
    " / " +
    device.route +
    " · " +
    device.profile +
    (device.version ? " · v" + device.version : "") +
    (device.revoked ? " · revoked" : device.online ? "" : " · offline")
  );
}
function identityText(device) {
  const identity = device.identity || {};
  return [
    device.route,
    device.profile,
    identity.account || "Account not reported",
    identity.uid ? "UID " + identity.uid : "",
    identity.os,
    identity.arch,
  ]
    .filter(Boolean)
    .join(" · ");
}
function supports(device, operation) {
  return (
    !!device &&
    !device.revoked &&
    (device.capabilities || []).includes(operation)
  );
}
function assertTarget(key, operation) {
  const device = targetFor(key);
  if (!device) throw new Error("Select a device route before submitting.");
  if (!device.online || device.revoked)
    throw new Error(
      "The selected route is " +
        (device.revoked ? "revoked" : "offline") +
        ". Choose or restore that route explicitly.",
    );
  if (!supports(device, operation))
    throw new Error(
      "This route does not grant " +
        operation +
        ". Select a route with that capability.",
    );
  return device;
}
function uuid() {
  if (crypto.randomUUID) return crypto.randomUUID();
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  bytes[6] = (bytes[6] & 15) | 64;
  bytes[8] = (bytes[8] & 63) | 128;
  const hex = Array.from(bytes, (value) =>
    value.toString(16).padStart(2, "0"),
  ).join("");
  return [
    hex.slice(0, 8),
    hex.slice(8, 12),
    hex.slice(12, 16),
    hex.slice(16, 20),
    hex.slice(20),
  ].join("-");
}
class APIError extends Error {
  constructor(message, status, uncertain, requestId) {
    super(message);
    this.status = status;
    this.uncertain = uncertain;
    this.requestId = requestId;
  }
}
async function api(path, { method = "GET", body, session = false } = {}) {
  const generation = authGeneration;
  const sentAt = Date.now();
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 12000);
  const headers = { Accept: "application/json" };
  if (method !== "GET") {
    headers["Content-Type"] = "application/json";
    if (!session) headers["X-Tendril-CSRF"] = state.csrf;
  }
  try {
    const response = await fetch(path, {
      method,
      headers,
      credentials: "same-origin",
      cache: "no-store",
      redirect: "error",
      signal: controller.signal,
      ...(body === undefined ? {} : { body: JSON.stringify(body) }),
    });
    const text = await response.text();
    const remaining = response.headers?.get("X-Tendril-Session-Millis");
    if (response.ok && generation === authGeneration && remaining && /^\d+$/.test(remaining))
      browserDeadline = Math.max(browserDeadline, sentAt + Number(remaining));
    const responseOperator = response.headers?.get("X-Tendril-Operator");
    if (!session && operatorScope && responseOperator && responseOperator !== operatorScope) {
      clearOperatorView();
      throw new APIError("The signed-in operator changed.", 403);
    }
    let value;
    try {
      value = text ? JSON.parse(text) : {};
    } catch {
      throw new APIError(
        "The local dashboard returned an unreadable response.",
        response.status,
      );
    }
    if (!response.ok) {
      const message =
        typeof value.error === "string"
          ? value.error
          : typeof value.message === "string"
            ? value.message
            : "Request failed (HTTP " + response.status + ").";
      const error = new APIError(
        message,
        response.status,
        value.outcome_uncertain,
        value.request_id,
      );
      if (response.status === 401 && ["oidc", "launcher"].includes(value.sign_in)) {
        error.signIn = value.sign_in;
        if (!session && generation === authGeneration) requireSignIn(value.sign_in);
      }
      if (!session && value.code === "SESSION_CHANGED" && generation === authGeneration) void connect();
      throw error;
    }
    return value;
  } catch (error) {
    if (!path.startsWith("/api/diagnostics") && typeof diagnosticBrowser === "function" && !(error instanceof APIError))
      diagnosticBrowser(error.name === "AbortError" ? "REQUEST_TIMEOUT" : "NETWORK_ERROR");
    if (error.name === "AbortError")
      throw new Error("The local dashboard did not respond within 12 seconds.");
    throw error;
  } finally {
    clearTimeout(timeout);
  }
}
function showConnectionError(error) {
  if (error.signIn) { requireSignIn(error.signIn); return; }
  if (error.status === 403) { toast(error.message); return; }
  if (signInMode) return;
  state.connected = false;
  $("connection").classList.add("stale");
  firstConnectionFailure ??= performance.now();
  const sustained = performance.now() - firstConnectionFailure >= 15000;
  document.documentElement.dataset.session = sustained ? "unavailable" : "reconnecting";
  $("connection-label").textContent = sustained ? "Disconnected" : "Reconnecting…";
  $("connection-error").hidden = !sustained;
  $("connection-error-text").textContent = error.message;
  updateSubmitControls();
}
function requireSignIn(mode) {
  if (!signInMode) authGeneration++;
  signInMode = mode;
  state.csrf = "";
  browserDeadline = 0;
  state.connected = false;
  document.documentElement.dataset.session = "required";
  $("connection-error").hidden = true;
  $("connection-label").textContent = desktopHost ? "Reconnecting…" : "Signed out";
  $("session-heading").textContent = desktopHost ? "Reconnecting…" : "Sign in to Tendril";
  $("session-prompt").textContent = mode === "oidc" && new URLSearchParams(location.search).get("signin") === "failed"
    ? "Sign-in was declined or expired." : !desktopHost && mode === "launcher" ? "Open the local Tendril shortcut." : "";
  $("session-sign-in").hidden = mode !== "oidc" || desktopHost;
  if (!$("session-gate").open) $("session-gate").showModal();
  updateSubmitControls();
}

// The native host supplies an already validated, one-use launch ticket. There
// is no browser-to-native API. Keep dialogs, selections and unsent text in place.
function resumeTendrilDesktop(code) {
  if (!desktopHost || !/^[A-Za-z0-9_-]{43}$/.test(code)) return;
  launchCode = code;
  ++authGeneration;
  void connect();
}

function recordOperatorActivity(event) {
  if (!event.isTrusted || document.hidden || !document.hasFocus() || !state.csrf) return;
  ++activitySerial;
  const now = performance.now();
  if (now - lastActivitySent < 15000) return;
  lastActivitySent = now;
  api("/api/session/activity", {method: "POST", body: {}}).catch(() => {});
}
function showConnected() {
  firstConnectionFailure = null;
  document.documentElement.dataset.session = "ready";
  state.connected = true;
  state.lastUpdated = new Date().toISOString();
  $("connection").classList.remove("stale");
  $("connection-label").textContent = "Connected locally";
  $("connection-error").hidden = true;
  $("last-updated").textContent =
    "Updated " +
    new Date().toLocaleTimeString(undefined, {
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
    });
  updateSubmitControls();
}
function toast(message) {
  clearTimeout(state.toastTimer);
  $("toast").textContent = message;
  $("toast").hidden = false;
  state.toastTimer = setTimeout(() => {
    $("toast").hidden = true;
  }, 4200);
}
function showInline(id, error) {
  $(id).textContent = error ? error.message || String(error) : "";
  $(id).hidden = !error;
}
function badge(value) {
  const known = [
    "online",
    "checking",
    "updating",
    "offline",
    "revoked",
    ...terminalStates,
    "queued",
    "accepted",
    "starting",
    "running",
  ];
  const safe = known.includes(value) ? value : "offline";
  const node = element("span", "badge " + safe);
  if (value === "online" || value === "offline")
    node.append(element("span", "status-dot"));
  node.append(document.createTextNode(human(value)));
  return node;
}
function emptyState(title, description, iconName) {
  const node = element("div", "empty-state");
  if (iconName) node.append(icon(iconName));
  node.append(element("h3", "", title), element("p", "", description));
  return node;
}
function line(label, value) {
  const row = element("div", "identity-line");
  row.append(
    element("span", "", label),
    element("span", "", value || "Not reported"),
  );
  return row;
}
function renderTransfers() {
  if (state.transfersUnavailable) {
    $("transfer-count").textContent = "—";
    $("transfer-list").replaceChildren(
      element("p", "muted", "Transfer status is unavailable from this broker."),
    );
    return;
  }
  const recent = (state.transfers || [])
    .filter((t) => t.state === "staged")
    .slice(0, 10);
  $("transfer-count").textContent = String(recent.length);
  const list = $("transfer-list");
  if (!recent.length) {
    const row = element("div", "identity-line");
    row.append(element("span", "", "No active transfers"), element("span", ""));
    list.replaceChildren(row);
    return;
  }
  const rows = [];
  for (const t of recent) {
    const row = element("div", "identity-line");
    row.append(
      element(
        "span",
        "",
        (t.direction === "download" ? "download" : "upload") +
          " · " +
          (t.path || ""),
      ),
      element(
        "span",
        "",
        t.state +
          " · " +
          transferBytes(t.offset) +
          " / " +
          transferBytes(t.size),
      ),
    );
    row.title = t.transfer_id + " · " + t.request_id;
    rows.push(row);
  }
  list.replaceChildren(...rows);
}
function transferBytes(n) {
  if (!Number.isFinite(n)) return "?";
  if (n >= 1073741824) return (n / 1073741824).toFixed(1) + " GiB";
  if (n >= 1048576) return (n / 1048576).toFixed(1) + " MiB";
  if (n >= 1024) return (n / 1024).toFixed(0) + " KiB";
  return n + " B";
}

function renderDevices() {
  const focusedRoute = document.activeElement?.dataset.routeKey;
  const fragment = document.createDocumentFragment();
  const search = $("device-search").value.trim().toLowerCase();
  const availability = $("device-status").value;
  const devices = state.devices
    .filter((d) => {
      const status = d.revoked ? "revoked" : d.online ? "online" : "offline";
      return (
        (!availability || status === availability) &&
        [d.name, d.route, d.profile, d.identity?.os, d.identity?.account]
          .join(" ")
          .toLowerCase()
          .includes(search)
      );
    })
    .sort(
      (a, b) =>
        Number(b.online && !b.revoked) - Number(a.online && !a.revoked) ||
        a.name.localeCompare(b.name) ||
        a.route.localeCompare(b.route),
    );
  if (!devices.length)
    fragment.append(
      emptyState(
        state.devices.length
          ? "No matching devices"
          : "No devices connected yet",
        state.devices.length
          ? "Try a different search or choose All routes."
          : "Install and enroll an endpoint to see it here. Enrolled devices appear even when offline.",
        "device",
      ),
    );
  for (const device of devices) {
    const identity = device.identity || {},
      key = targetKey(device);
    const item = element("article", "device-item");
    const row = element("div", "device-row");
    const title = element("div", "device-title"),
      mark = element("span", "device-icon");
    mark.append(icon(identity.os === "android" ? "phone" : "device"));
    const name = element("div");
    const heading = element("h3", "device-name");
    const openDetails = button(device.name, "device-name-button", () => openDeviceDetails(device));
    openDetails.dataset.routeKey = key + ":open";
    openDetails.setAttribute("aria-label", "Open " + device.name + " details via " + device.route);
    heading.append(openDetails);
    name.append(heading);
    const subtitle = element("div", "device-subtitle");
    subtitle.append(
      element("span", "route-tag", device.route),
      document.createTextNode(
        [identity.os || "Unknown OS", identity.arch]
          .filter(Boolean)
          .join(" · "),
      ),
    );
    name.append(subtitle);
    title.append(mark, name);
    const status = element("div");
    status.append(
      badge(deviceStatusLabel(device)),
    );
    const seen = element(
      "div",
      "device-subtitle",
      "Seen " + relativeTime(device.last_seen),
    );
    seen.title = formatDate(device.last_seen);
    status.append(seen);
    const account = element(
      "div",
      "device-account",
      identity.account || "Not reported",
    );
    account.append(element("small", "", device.profile));
    const actions = element("div", "device-actions");
    const run = button(
      "Command",
      "button secondary",
      () => openCommand(device),
      "terminal",
    );
    run.dataset.routeKey = key + ":command";
    run.disabled = !supports(device, "exec") || !device.online;
    run.title = run.disabled
      ? "This route must be online and allow command execution."
      : "Run a command on " + device.name + " via " + device.route;
    const files = button(
      "Files",
      "button secondary",
      () => openFiles(device),
      "folder",
    );
    files.dataset.routeKey = key + ":files";
    files.disabled =
      !device.online ||
      !["read", "list", "stat", "write"].some((action) =>
        supports(device, "files." + action),
      );
    files.title = files.disabled
      ? "File access is unavailable on this route."
      : "Browse files on " + device.name + " via " + device.route;
    const details = button("", "button ghost icon-button", () => openDeviceDetails(device), "info");
    details.title = "Device information";
    details.dataset.routeKey = key + ":details";
    details.setAttribute(
      "aria-label",
      "Details for " + device.name + " via " + device.route,
    );
    const update = button("Update", "button secondary", () => openDeviceDetails(device, true), "download");
    update.disabled=device.revoked || device.route==="adb" || deviceUpdating(device) || (!device.online && !device.updater?.recovery_ready);
    update.dataset.routeKey = key + ":update";
    update.setAttribute("aria-label", "Update agent on " + device.name + " via " + device.route);
    update.title = "Update agent";
    actions.append(run, files, update, details);
    row.append(title, status, account, actions);
    item.append(row);
    if (deviceUpdating(device)) item.append(updateProgressElement(updateProgressModel(device.updater),true));
    fragment.append(item);
  }
  $("device-list").replaceChildren(fragment);
  if (focusedRoute)
    [...$("device-list").querySelectorAll("button")]
      .find((node) => node.dataset.routeKey === focusedRoute)
      ?.focus({ preventScroll: true });
  const online = state.devices.filter((d) => d.online && !d.revoked).length;
  const logical = new Set(state.devices.map((d) => d.device_id)).size;
  $("stat-online").textContent = online;
  $("stat-online-detail").textContent =
    "Across " +
    logical +
    (logical === 1 ? " enrolled device" : " enrolled devices");
  $("nav-device-count").textContent = logical;
  $("route-count").textContent =
    devices.length + (devices.length === 1 ? " route" : " routes");
  updateTargetOptions();
}
function openFiles(device) {
  $("file-target").value = targetKey(device);
  fileTargetChanged();
  location.hash = "files";
  setView();
  $("file-path").focus();
}
function fileTargetChanged() {
  invalidateFileNavigation();
  renderTargetIdentity("file");
  const device = targetFor($("file-target").value);
  state.fileWorkspaceKey = fileWorkspaceKey(device);
  const visited = fileHistory(device);
  $("file-path").value = visited?.paths[visited.index] || device?.identity?.home || "";
  // A result from another target must not masquerade as this device's contents.
  state.fileJob = null;
  $("file-open-job").hidden = true;
  $("file-result").replaceChildren(
    emptyState(
      "Ready to browse",
      visited?.paths.length
        ? "Your last folder is ready. Select Open path to load its current contents."
        : "Choose a location below or enter a folder or file path.",
      "folder",
    ),
  );
  showInline("file-error", null);
  updateSubmitControls();
}
function parentPath(path, windows) {
  if (!windows) return path.replace(/\/+$/, "").replace(/\/[^/]*$/, "") || "/";
  const normalized = path.replaceAll("/", "\\");
  const root = normalized.match(
    /^(?:[A-Za-z]:\\|\\\\[^\\]+\\[^\\]+(?:\\|$))/,
  )?.[0];
  if (!root) return path;
  const trimmed = normalized.replace(/\\+$/, "");
  if (trimmed.length <= root.replace(/\\+$/, "").length)
    return root.endsWith("\\") ? root : root + "\\";
  return trimmed.slice(0, trimmed.lastIndexOf("\\") + 1) || root;
}
// Folder memory is tab-local convenience data, never a grant or an instruction.
function readFileMemory() {
  const empty = { lastKey: "", folders: [], available: true };
  try {
    const saved = JSON.parse(sessionStorage.getItem(operatorStorageKey("tendril.files.v1")) || "null");
    if (!saved || !Array.isArray(saved.folders)) return empty;
    return {
      lastKey: typeof saved.lastKey === "string" && saved.lastKey.length < 2048 ? saved.lastKey : "",
      folders: saved.folders.slice(-24).filter(item =>
        typeof item?.key === "string" && item.key.length < 2048 &&
        typeof item.path === "string" && item.path.length <= 4096),
      available: true,
    };
  } catch { return { ...empty, available: false }; }
}
function fileWorkspaceKey(device) {
  return device ? JSON.stringify([device.device_id, device.route, fileIdentity(device)]) : "";
}
function validFilePath(path, device) {
  if (typeof path !== "string" || !path.trim() || /[\0\r\n]/.test(path)) return false;
  return device?.identity?.os === "windows"
    ? /^[A-Za-z]:[\\/]/.test(path) || /^\\\\[^\\]+\\[^\\]+/.test(path)
    : path.startsWith("/");
}
function fileHistory(device = targetFor($("file-target").value)) {
  if (!device) return null;
  const key = fileWorkspaceKey(device);
  if (!state.fileHistories.has(key)) {
    const remembered = state.fileMemory.folders.find(item => item.key === key)?.path;
    const paths = validFilePath(remembered, device) ? [remembered] : [];
    if (state.fileHistories.size >= 24) state.fileHistories.delete(state.fileHistories.keys().next().value);
    state.fileHistories.set(key, { paths, index: paths.length - 1, jobId: "" });
  }
  return state.fileHistories.get(key);
}
function pathBreadcrumbs(path, windows) {
  if (!path) return [];
  const native = windows ? path.replaceAll("/", "\\") : path;
  const root = windows ? native.match(/^(?:[A-Za-z]:\\|\\\\[^\\]+\\[^\\]+(?:\\|$))/)?.[0] : (native.startsWith("/") ? "/" : "");
  if (!root) return [];
  const separator = windows ? "\\" : "/";
  let current = root.endsWith(separator) ? root : root + separator;
  const crumbs = [{ label: current, path: current }];
  for (const part of native.slice(root.length).split(separator).filter(Boolean)) {
    current = current.replace(windows ? /\\+$/ : /\/+$/, "") + separator + part;
    crumbs.push({ label: part, path: current });
  }
  return crumbs;
}
function fileHomeDescription(device) {
  const identity = device?.identity || {};
  if (identity.os === "windows" && (/^S-1-5-(18|19|20)$/.test(identity.uid || "") || /^NT AUTHORITY\\/i.test(identity.account || "")))
    return { label: "Service home", hint: "Home belongs to the Windows service account. Use User folders to find a desktop user's files; access still uses the account shown above." };
  if (identity.os === "android" && device.route === "termux")
    return { label: "Termux home", hint: "Files use the Termux app account and its granted Android storage permissions." };
  if (identity.uid === "0")
    return { label: "Root home", hint: "Home belongs to the endpoint's root account, not a signed-in desktop user." };
  return { label: "Account home", hint: "Locations use the device account shown above. Successful folders are remembered in this tab." };
}
function fileHistoryIndex(direction) {
  const visited = fileHistory();
  if (!visited || visited.index < 0) return -1;
  // Back from a file preview, failed location or edited path returns to its folder.
  const atFolder = $("file-path").value === visited.paths[visited.index] &&
    (!state.fileJob || (state.fileJob.state === "succeeded" && state.fileJob.request.operation === "files.list"));
  const next = direction < 0 && !atFolder ? visited.index : visited.index + direction;
  return next >= 0 && next < visited.paths.length ? next : -1;
}
function navigateFileHistory(direction) {
  const visited = fileHistory(), index = fileHistoryIndex(direction);
  if (index >= 0) void submitFile("list", visited.paths[index], index);
}
function rememberFileFolder(job, context) {
  const device = targetFor(context.target);
  if (job.state !== "succeeded" || job.result?.error || job.request.operation !== "files.list" ||
      !fileJobMatchesDevice(job, device)) return;
  const visited = fileHistory(device), path = context.path;
  if (visited.jobId === job.job_id) return;
  visited.jobId = job.job_id;
  if (Number.isInteger(context.historyIndex) && visited.paths[context.historyIndex] === path) {
    visited.index = context.historyIndex;
  } else if (visited.paths[visited.index] !== path) {
    visited.paths.splice(visited.index + 1);
    visited.paths.push(path);
    if (visited.paths.length > 40) visited.paths.shift();
    visited.index = visited.paths.length - 1;
  }
  const key = fileWorkspaceKey(device);
  state.fileMemory.lastKey = key;
  if (path.length <= 4096) {
    state.fileMemory.folders = state.fileMemory.folders.filter(item => item.key !== key);
    state.fileMemory.folders.push({ key, path });
    state.fileMemory.folders = state.fileMemory.folders.slice(-24);
  }
  try {
    sessionStorage.setItem(operatorStorageKey("tendril.files.v1"), JSON.stringify({ lastKey: key, folders: state.fileMemory.folders }));
    state.fileMemory.available = true;
  } catch { state.fileMemory.available = false; }
}
function renderFileNavigation() {
  const device = targetFor($("file-target").value), visited = fileHistory(device);
  const blocked = state.busy || !!state.pending || !state.connected || !state.csrf ||
    !device?.online || !supports(device, "files.list");
  const home = device?.identity?.home || "", windows = device?.identity?.os === "windows";
  const folder = visited?.paths[visited.index] || "";
  const path = $("file-path").value;
  $("file-back").disabled = blocked || fileHistoryIndex(-1) < 0;
  $("file-forward").disabled = blocked || fileHistoryIndex(1) < 0;
  $("file-up").disabled = blocked || !validFilePath(path, device) || parentPath(path, windows) === path;
  $("file-home").disabled = blocked || !validFilePath(home, device);
  const description = fileHomeDescription(device);
  $("file-home").textContent = description.label;
  $("file-home").title = home || "The endpoint has not reported a home folder";
  $("file-home-hint").textContent = device ? description.hint +
    (state.fileMemory.available ? "" : " Browser folder storage is unavailable; navigation remains in memory until reload.") : "";
  const root = pathBreadcrumbs(home || folder || path, windows)[0]?.path;
  const userDrive = windows && home.match(/^([A-Za-z]:)[\\/](?:Users|Windows)(?:[\\/]|$)/i)?.[1];
  const signature = JSON.stringify([fileWorkspaceKey(device), blocked, root, userDrive, folder]);
  if (signature === state.fileNavSignature) return;
  state.fileNavSignature = signature;
  const locations = document.createDocumentFragment();
  if (root) {
    const control = button(windows ? "Root " + root : "Filesystem /", "button secondary small", () => submitFile("list", root), "folder");
    control.disabled = blocked;
    locations.append(control);
  }
  if (userDrive) {
    const path = userDrive + "\\Users";
    const control = button("User folders", "button secondary small", () => submitFile("list", path), "folder");
    control.title = "Standard location: " + path + ". Custom profile locations can differ.";
    control.disabled = blocked;
    locations.append(control);
  }
  $("file-locations").replaceChildren(locations);
  const crumbs = document.createDocumentFragment();
  const parts = pathBreadcrumbs(folder, windows);
  parts.forEach((part, index) => {
    if (index) crumbs.append(element("span", "breadcrumb-separator", "›"));
    const control = button(part.label, "text-button file-crumb", () => submitFile("list", part.path));
    control.title = part.path;
    control.disabled = blocked;
    if (index === parts.length - 1) control.setAttribute("aria-current", "location");
    crumbs.append(control);
  });
  $("file-breadcrumbs").replaceChildren(crumbs);
  $("file-breadcrumbs").hidden = parts.length === 0;
}
function replaceOptions(select, options, placeholder) {
  const current = select.value;
  const fragment = document.createDocumentFragment();
  const first = element("option", "", placeholder);
  first.value = "";
  fragment.append(first);
  for (const item of options) {
    const option = element("option", "", item.label);
    option.value = item.value;
    option.disabled = !!item.disabled;
    fragment.append(option);
  }
  select.replaceChildren(fragment);
  if (options.some((item) => item.value === current)) select.value = current;
  else if (current) {
    const unavailable = element(
      "option",
      "",
      "Previously selected route is unavailable",
    );
    unavailable.value = current;
    unavailable.disabled = true;
    select.append(unavailable);
    select.value = current;
  }
}
function updateTargetOptions() {
  const signature = JSON.stringify(
    state.devices.map((d) => [
      d.device_id,
      d.name,
      d.route,
      d.profile,
      d.online,
      d.revoked,
      d.capabilities,
      d.identity,
      d.version,
      d.build,
    ]),
  );
  if (signature === state.deviceSignature) return;
  state.deviceSignature = signature;
  const commands = state.devices
    .filter((d) => supports(d, "exec"))
    .map((d) => ({
      value: targetKey(d),
      label: targetLabel(d),
      disabled: !d.online,
    }));
  const files = state.devices
    .filter(
      (d) =>
        (d.capabilities || []).some((c) => c.startsWith("files.")) &&
        !d.revoked,
    )
    .map((d) => ({
      value: targetKey(d),
      label: targetLabel(d),
      disabled: !d.online,
    }));
  replaceOptions($("command-target"), commands, "Select an execution route");
  replaceOptions($("file-target"), files, "Select a file-capable route");
  if (!state.fileRestoreAttempted && state.devices.length) {
    state.fileRestoreAttempted = true;
    const remembered = state.devices.find(device => fileWorkspaceKey(device) === state.fileMemory.lastKey);
    if (!$("file-target").value && remembered && files.some(item => item.value === targetKey(remembered)))
      $("file-target").value = targetKey(remembered);
  }
  if (fileWorkspaceKey(targetFor($("file-target").value)) !== state.fileWorkspaceKey)
    fileTargetChanged();
  const logical = new Map();
  for (const device of state.devices)
    if (!logical.has(device.device_id))
      logical.set(device.device_id, device.name);
  replaceOptions(
    $("jobs-device"),
    [...logical].map(([value, label]) => ({ value, label })),
    "All devices",
  );
  replaceOptions(
    $("jobs-route"),
    [...new Set(state.devices.map((d) => d.route))].map((route) => ({
      value: route,
      label: route,
    })),
    "All routes",
  );
  renderTargetIdentity("command");
  renderTargetIdentity("file");
  updateSubmitControls();
}
function renderTargetIdentity(prefix) {
  const device = targetFor($(prefix + "-target").value);
  $(prefix + "-identity").textContent = device
    ? prefix === "file"
      ? "Files run as " + (device.identity?.account || "an unreported account") + " · " + (device.identity?.os || "platform not reported")
      : identityText(device)
    : "Choose the exact device route and execution profile.";
  $(prefix + "-identity").title = device ? identityText(device) : "";
}
function renderCounts() {
  for (const key of ["active", "succeeded", "attention"])
    $("stat-" + key).textContent = state.counts[key] ?? "—";
  $("nav-job-count").textContent = state.counts.total ?? state.total;
}
function renderJobs() {
  const focusedJob = document.activeElement?.dataset.jobKey;
  const fragment = document.createDocumentFragment();
  for (const job of state.jobs) {
    const row = element("tr");
    const operation = element("td");
    const operationWrap = element("div", "job-operation");
    const operationIcon = element("span", "operation-icon");
    operationIcon.append(icon(job.operation === "exec" ? "terminal" : "file"));
    const open = button("", "job-open", () => openJob(job.job_id));
    open.dataset.jobKey = job.job_id;
    const label =
      job.operation === "exec"
        ? job.executable || "Execute command"
        : job.operation + " · " + (job.path || "");
    const labelNode = element("span", "job-label", label);
    labelNode.title = label;
    open.setAttribute("aria-label", "Open " + label + ", job " + job.job_id);
    open.append(labelNode, element("span", "job-id", job.job_id));
    operationWrap.append(operationIcon, open);
    operation.append(operationWrap);
    const target = element("td");
    const device = jobDevice(job);
    target.append(
      element("div", "job-device", device ? device.name : job.device_id),
      element("span", "job-route", job.route + " / " + job.profile),
    );
    const status = element("td");
    status.append(badge(job.state));
    if (!terminalStates.has(job.state)) status.append(element("div", "job-route", jobProgress(job)));
    if (job.cancellation_requested && !terminalStates.has(job.state))
      status.append(element("div", "job-route", "Cancellation requested"));
    const time = element("td", "job-time", relativeTime(job.created));
    time.title = formatDate(job.created);
    const arrow = element("td");
    const arrowButton = button(
      "",
      "text-button",
      () => openJob(job.job_id),
      "arrow",
    );
    arrowButton.setAttribute("aria-label", "Open job " + job.job_id);
    arrow.append(arrowButton);
    row.append(operation, target, status, time, arrow);
    fragment.append(row);
  }
  $("jobs-body").replaceChildren(fragment);
  if (focusedJob)
    [...$("jobs-body").querySelectorAll("button")]
      .find((node) => node.dataset.jobKey === focusedJob)
      ?.focus({ preventScroll: true });
  $("jobs-empty").hidden = state.jobs.length !== 0;
  $("job-total").textContent = state.total;
  $("page-range").textContent = state.total
    ? state.offset +
      1 +
      "–" +
      Math.min(state.offset + state.jobs.length, state.total) +
      " of " +
      state.total +
      " jobs"
    : "No matching jobs";
  $("page-previous").disabled = state.offset === 0;
  $("page-next").disabled = state.offset + state.limit >= state.total;
}
function jobsQuery() {
  const params = new URLSearchParams({
    limit: String(state.limit),
    offset: String(state.offset),
  });
  for (const [id, name] of [
    ["jobs-device", "device_id"],
    ["jobs-route", "route"],
    ["jobs-state", "state"],
  ])
    if ($(id).value) params.set(name, $(id).value);
  return params.toString();
}
async function refreshJobs() {
  const generation = ++state.jobsGeneration;
  const auth = authGeneration;
  let data;
  try {
    data = await api("/api/jobs?" + jobsQuery());
  } catch (error) {
    if (generation !== state.jobsGeneration || auth !== authGeneration) return;
    throw error;
  }
  if (generation !== state.jobsGeneration || auth !== authGeneration) return;
  state.jobs = data.jobs || [];
  state.total = data.total || 0;
  state.counts = data.counts || {};
  renderJobs();
  renderCounts();
}
function renderSessions() {
  if (state.sessionsUnavailable) {
    $("session-count").textContent = "—";
    $("session-list").replaceChildren(
      element(
        "p",
        "muted",
        "Terminal session status is unavailable from this broker.",
      ),
    );
    return;
  }
  const live = (state.sessions || []).filter((s) => !s.closed).slice(0, 10);
  $("session-count").textContent = String(live.length);
  const list = $("session-list");
  if (!live.length) {
    const row = element("div", "identity-line");
    row.append(
      element("span", "", "No open terminal sessions"),
      element("span", ""),
    );
    list.replaceChildren(row);
    return;
  }
  const rows = [];
  for (const s of live) {
    const row = element("div", "identity-line");
    let right = "idle " + s.idle_seconds + "s";
    if (s.dropped_output > 0)
      right += " · " + s.dropped_output + " output frames dropped";
    row.append(
      element(
        "span",
        "",
        (s.session_id || "").slice(0, 8) +
          " · " +
          (s.device_id || "") +
          " · " +
          (s.route || ""),
      ),
      element("span", "", right),
    );
    row.title = s.session_id;
    const close = element("button", "session-close", s.closing ? "Closing…" : "Close");
    close.disabled = !!s.closing;
    close.type = "button";
    close.title = "Ask the endpoint to close this session";
    close.addEventListener("click", async () => {
      close.disabled = true;
      try {
        await api(
          "/api/sessions/" + encodeURIComponent(s.session_id) + "/close",
          { method: "POST", body: {} },
        );
        toast("Session close requested");
        await refresh();
      } catch (err) {
        close.disabled = false;
        toast(
          err instanceof APIError
            ? err.message
            : "Session close request failed",
        );
      }
    });
    row.append(close);
    rows.push(row);
  }
  list.replaceChildren(...rows);
}
let checkingController = false;
let submittingController = false;
let controllerGeneration = 0;
let controllerAttempt = "";
let controllerReceipt = "";
let controllerRefusal = null;
function rememberController(id) {
  controllerAttempt = id;
  try {
    const key = operatorStorageKey("tendril-controller-attempt");
    if (id) localStorage.setItem(key, id); else localStorage.removeItem(key);
  } catch {}
}
function renderControllerProgress(model) {
  $("controller-update-status").textContent = model.label;
  const bar = $("controller-update-progress");
  bar.hidden = !model.active && model.value === null;
  setUpdateBar(bar, model);
}
async function refreshController() {
  if (checkingController || submittingController || !state.csrf) return;
  checkingController = true;
  if (!controllerAttempt) {
    try { controllerAttempt = localStorage.getItem(operatorStorageKey("tendril-controller-attempt")) || ""; } catch {}
  }
  const attempt = controllerAttempt, generation = controllerGeneration, auth = authGeneration;
  const currentRead = () => auth === authGeneration && generation === controllerGeneration;
  const button = $("controller-update");
  try {
    const current = await api("/api/controller/update");
    if (!currentRead()) return;
    const panel = $("controller-update-panel");
    panel.hidden = !current.configured && !attempt;
    if (panel.hidden) return;
    let status = current.status;
    if (attempt && status?.attempt_id !== attempt) {
      const past = await api("/api/controller/update?request_id=" + encodeURIComponent(attempt));
      if (!currentRead()) return;
      status = past.status;
    }
    if (attempt && status?.attempt_id !== attempt) status = null;
    const finished = status?.state === "ready" && !!status.result;
    controllerReceipt = current.status?.attempt_id || "";
    const model = attempt && (!status || (status.state === "ready" && !finished)) ? checkingForUpdates() : updateProgressModel(status);
    if (controllerRefusal && controllerRefusal.receipt !== controllerReceipt) controllerRefusal = null;
    renderControllerProgress(controllerRefusal || model);
    button.disabled = !current.ready || (!!attempt && !finished);
    if (attempt && finished) rememberController("");
  } catch {
    if (currentRead()) {
      button.disabled = true;
      renderControllerProgress({label:"Broker update status unavailable",value:null,kind:"warning"});
    }
  } finally {
    checkingController = false;
    if (generation !== controllerGeneration && !submittingController) void refreshController();
  }
}
$("controller-update").addEventListener("click", async () => {
  const button = $("controller-update");
  if (button.disabled || submittingController || controllerAttempt) return;
  submittingController = true;
  controllerGeneration++;
  controllerRefusal = null;
  button.disabled = true;
  renderControllerProgress(checkingForUpdates());
  const id = uuid().replaceAll("-", "");
  rememberController(id);
  try { await api("/api/controller/update", {method:"POST", body:{request_id:id}}); }
  catch (err) {
    if (err.status >= 400 && err.status < 500 && !err.uncertain) {
      rememberController("");
      controllerRefusal = {receipt:controllerReceipt,label:err.message,value:null,kind:"warning"};
      renderControllerProgress(controllerRefusal);
    } else {
      renderControllerProgress({label:"Waiting for confirmation",value:null,active:true});
    }
  } finally { submittingController = false; void refreshController(); }
});
async function refresh() {
  if (!state.csrf || state.refreshing) return;
  if (state.view === "diagnostics" || controllerAttempt) void refreshController();
  if (state.view === "diagnostics" && typeof refreshDiagnostics === "function") refreshDiagnostics();
  const auth = authGeneration;
  state.refreshing = true;
  $("refresh-button").classList.add("busy");
  try {
    // Older installed brokers do not expose these optional live views. Keep
    // devices/jobs usable, and distinguish unavailable from an empty list.
    const optional = (path) => api(path).catch(() => ({ unavailable: true }));
    const result = await Promise.all([
      api("/api/devices"),
      refreshJobs(),
      optional("/api/transfers"),
      optional("/api/sessions"),
    ]);
    if (auth !== authGeneration) return;
    state.devices = result[0].devices || [];
    state.transfers = result[2].transfers || [];
    state.sessions = result[3].sessions || [];
    state.transfersUnavailable = !!result[2].unavailable;
    state.sessionsUnavailable = !!result[3].unavailable;
    renderDevices();
    renderJobs();
    renderTransfers();
    renderSessions();
    showConnected();
    const jobs = new Set();
    if (
      state.selectedJobId &&
      $("job-dialog").open &&
      (!state.selectedJob || !terminalStates.has(state.selectedJob.state))
    )
      jobs.add(state.selectedJobId);
    if (state.fileJob && fileContextMatches(state.fileContext) &&
        !terminalStates.has(state.fileJob.state))
      jobs.add(state.fileJob.job_id);
    for (const id of jobs) {
      const job = await api("/api/jobs/" + encodeURIComponent(id));
      if (auth !== authGeneration) return;
      if (id === state.selectedJobId) {
        state.selectedJob = job;
        renderJobDetail(job);
      }
      if (id === state.fileJob?.job_id) {
        acceptFileResult(job, state.fileContext);
      }
    }
  } catch (error) {
    if (auth === authGeneration) showConnectionError(error);
  } finally {
    state.refreshing = false;
    $("refresh-button").classList.remove("busy");
  }
}
async function connect() {
  if (state.sessionBusy) return;
  state.sessionBusy = true;
  $("reconnect-button").disabled = true;
  try {
    // A new launcher ticket can arrive while a previous session request is
    // pending. Serialize exchanges and retain the newest unconsumed ticket.
    do {
      const auth = ++authGeneration;
      const body = launchCode ? { code: launchCode } : {};
      launchCode = null;
      try {
        const data = await api("/api/session", {
          method: "POST",
          body,
          session: true,
        });
        if (auth !== authGeneration) continue;
        if (!data.csrf_token)
          throw new Error(
            "The local dashboard did not establish a browser session.",
          );
        const newScope = data.operator_scope || "";
        if (operatorScope && operatorScope !== newScope) { clearOperatorView(); return; }
        if (newScope !== operatorScope) {
          operatorScope = newScope;
          state.fileMemory = readFileMemory();
        }
        state.csrf = data.csrf_token;
        signInMode = "";
        document.documentElement.dataset.session = "authenticated";
        if ($("session-gate").open) $("session-gate").close();
        $("sign-out").hidden = desktopHost;
        $("sign-out").textContent = data.operator ? data.operator + " · Sign out" : "Sign out";
        await refresh();
      } catch (error) {
        if (auth === authGeneration) showConnectionError(error);
      }
    } while (launchCode !== null);
  } finally {
    state.sessionBusy = false;
    $("reconnect-button").disabled = false;
  }
}
function setView() {
  const requested = location.hash.slice(1).split("?")[0];
  state.view = ["devices", "jobs", "files", "live", "diagnostics"].includes(requested)
    ? requested
    : "devices";
  const names = {
    diagnostics:["Diagnostics","Diagnostics"],devices:["Devices","Devices"],
    jobs:["Job history","Job history"],files:["Files","Files"],live:["Live activity","Live activity"]
  };
  const labels = names[state.view];
  $("breadcrumb-view").textContent = labels[0];
  $("page-title").textContent = labels[1];
  document.title = "Tendril · " + labels[0];
  for (const link of document.querySelectorAll("[data-nav]")) {
    const active = link.dataset.nav === state.view;
    link.classList.toggle("active", active);
    if (active) link.setAttribute("aria-current", "page");
    else link.removeAttribute("aria-current");
  }
  $("summary-section").hidden = state.view !== "devices";
  $("devices-section").hidden = state.view !== "devices";
  $("jobs-section").hidden = state.view !== "jobs";
  $("files-section").hidden = state.view !== "files";
  $("transfers-section").hidden = state.view !== "live";
  $("sessions-section").hidden = state.view !== "live";
  $("diagnostics-section").hidden = state.view !== "diagnostics";
  $("open-command").hidden = state.view === "diagnostics";
  if (typeof diagnosticBrowser === "function") diagnosticBrowser("VIEW_OPEN");
  if (state.view === "diagnostics" && typeof refreshDiagnostics === "function") refreshDiagnostics();
}
function updateSubmitControls() {
  const blocked =
    state.busy || !!state.pending || !state.connected || !state.csrf;
  const target = targetFor($("command-target").value);
  $("command-submit").disabled =
    blocked || !target?.online || !supports(target, "exec");
  $("file-target").disabled = state.busy || !!state.pending;
  $("command-submit").textContent =
    state.busy && state.pendingSource === "command"
      ? "Submitting…"
      : "Run command";
  for (const action of ["list", "read", "stat", "write"]) {
    const target = targetFor($("file-target").value);
    $("file-" + action).disabled =
      blocked ||
      !supports(target, "files." + (action === "list" ? "stat" : action)) ||
      !target.online;
  }
  renderFileNavigation();
  $("retry-submission").disabled =
    state.busy || !state.csrf || !state.connected;
  $("cancel-job").disabled =
    state.cancelBusy ||
    !!state.selectedJob?.cancellation_requested ||
    !state.connected ||
    !state.csrf;
}
function commandDefaults() {
  const device = targetFor($("command-target").value);
  if (!device) return;
  const windows = device.identity?.os === "windows";
  const android = device.identity?.os === "android";
  const adb = device.route === "adb";
  const script = $("command-mode").value === "script";
  $("command-executable").value = script
    ? windows
      ? "C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe"
      : adb
        ? "sh"
        : android
          ? "/data/data/com.termux/files/usr/bin/bash"
          : "/bin/bash"
    : windows
      ? "C:\\Windows\\System32\\whoami.exe"
      : adb
        ? "id"
        : android
          ? "/data/data/com.termux/files/usr/bin/id"
          : "/usr/bin/id";
  $("command-cwd").disabled = adb;
  if (adb) $("command-cwd").value = "";
  $("command-route-hint").textContent = adb
    ? "ADB runs as Android shell. Working-directory overrides are unavailable; cancellation cannot prove remote termination."
    : "Updated endpoints report captured output while running. Closing this window does not cancel the command.";
  $("script-hint").textContent =
    "Runs in " +
    (windows ? "PowerShell" : adb ? "Android shell (sh)" : "Bash") +
    " on " +
    device.name +
    " via " +
    device.route +
    ". Change the interpreter in Execution settings.";
  $("command-script").placeholder = windows
    ? "Get-Location\nGet-ChildItem"
    : "pwd\nls -la";
}
function commandModeChanged() {
  const script = $("command-mode").value === "script";
  $("arguments-field").hidden = script;
  $("script-field").hidden = !script;
  $("executable-label").textContent = script
    ? "Interpreter executable"
    : "Executable";
  $("command-settings").open = !script;
  commandDefaults();
}
function showDialog(id) {
  const dialog = $(id);
  if (dialog.open) return;
  const active = document.activeElement;
  dialog.returnTarget = {
    id: active?.id,
    route: active?.dataset.routeKey,
    job: active?.dataset.jobKey,
  };
  dialog.showModal();
}
function openCommand(device) {
  if (device) {
    $("command-target").value = targetKey(device);
    renderTargetIdentity("command");
    commandDefaults();
  }
  showInline("command-error", null);
  showDialog("command-dialog");
  updateSubmitControls();
  if (device)
    $(
      $("command-mode").value === "script" ? "command-script" : "command-args",
    ).focus();
  else $("command-target").focus();
}
function makeRequest(device, operation) {
  return {
    version: "0.1",
    request_id: uuid(),
    device_id: device.device_id,
    route: device.route,
    profile: device.profile,
    operation,
    timeout_ms: 30000,
  };
}
function downloadBytes(bytes, name, type = "application/octet-stream") {
  const url = URL.createObjectURL(new Blob([bytes], { type }));
  const link = element("a");
  link.href = url;
  link.download = name;
  link.hidden = true;
  document.body.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
function uncertainSubmission(error) {
  $("submission-recovery").hidden = false;
  $("recovery-message").textContent =
    error.message + " The request may already be retained by the broker.";
  $("recovery-request-id").textContent = "Request " + state.pending.request_id;
  $("command-dialog").close();
  if (error.status === 401 || error.status === 403 || !error.status)
    showConnectionError(error);
  updateSubmitControls();
  $("submission-recovery").scrollIntoView({
    behavior: "smooth",
    block: "center",
  });
}
async function submit(request, source, fileContext = state.pendingFileContext) {
  if (state.busy) return;
  if (state.pending && request !== state.pending)
    throw new Error(
      "Resolve the uncertain submission before starting another operation.",
    );
  state.pending = request;
  state.pendingSource = source;
  state.pendingFileContext = source === "file" ? fileContext : null;
  if (source !== "file") state.fileNavigation = null;
  state.busy = true;
  updateSubmitControls();
  let acceptedJob;
  try {
    const job = await api("/api/jobs", { method: "POST", body: request });
    if (!job.job_id)
      throw new Error(
        "The submission reply did not include a recoverable job ID.",
      );
    acceptedJob = job;
    state.pending = null;
    $("submission-recovery").hidden = true;
  } catch (error) {
    // A retained inspection with an uncertain reply must never trigger another
    // operation automatically, including after the user recovers its job ID.
    if (source === "file") state.fileNavigation = null;
    // No transport error is proof that a mutation did not run. Preserve the
    // immutable envelope until an explicit retry retrieves its durable result.
    if (
      error instanceof APIError &&
      [400, 401, 403, 404, 409, 413].includes(error.status) &&
      error.uncertain !== true
    ) {
      // These responses explicitly reject admission. Editing a rejected form
      // is different from retrying a request whose acknowledgement was lost.
      state.pending = null;
      $("submission-recovery").hidden = true;
      showInline(source === "command" ? "command-error" : "file-error", error);
      if (
        error.status === 401 ||
        (error.status === 403 &&
          error.message === "browser request token required")
      )
        showConnectionError(error);
      if (source === "command" && !$("command-dialog").open)
        $("command-dialog").showModal();
    } else uncertainSubmission(error);
  } finally {
    state.busy = false;
    updateSubmitControls();
  }
  if (acceptedJob) {
    if (source === "command") {
      $("command-dialog").close();
      await openJob(acceptedJob.job_id, acceptedJob);
    } else {
      if (fileContextMatches(fileContext)) {
        if (request.operation === "files.write") $("file-editor").hidden = true;
        acceptFileResult(acceptedJob, fileContext);
        $("file-result").focus();
        $("file-result").scrollIntoView({ block: "nearest" });
      }
    }
    if (source !== "file") toast("Job retained · " + acceptedJob.job_id.slice(0, 12));
    refreshJobs().catch(showConnectionError);
  }
}
async function submitCommand(event) {
  event.preventDefault();
  showInline("command-error", null);
  if (state.busy || state.pending) return;
  try {
    const device = assertTarget($("command-target").value, "exec");
    const request = makeRequest(device, "exec");
    const timeout = Number($("command-timeout").value) * 1000;
    if (!Number.isInteger(timeout) || timeout < 100 || timeout > 3600000)
      throw new Error("Choose a timeout from 0.1 to 3600 seconds.");
    request.timeout_ms = timeout;
    request.executable = $("command-executable").value;
    if (!request.executable.trim())
      throw new Error("Enter an executable path.");
    if ($("command-mode").value === "script") {
      if (!$("command-script").value)
        throw new Error("Enter a script for the selected interpreter.");
      request.args =
        device.identity?.os === "windows"
          ? [
              "-NoProfile",
              "-NonInteractive",
              "-Command",
              $("command-script").value,
            ]
          : ["-c", $("command-script").value];
    } else
      request.args =
        $("command-args").value === ""
          ? []
          : $("command-args").value.split("\n");
    if ($("command-cwd").value && !$("command-cwd").disabled)
      request.cwd = $("command-cwd").value;
    await submit(request, "command");
  } catch (error) {
    showInline("command-error", error);
  }
}
function encodeText(text) {
  const bytes = new TextEncoder().encode(text);
  if (bytes.length > 256 * 1024)
    throw new Error("File content exceeds the 256 KiB limit.");
  let binary = "";
  for (let index = 0; index < bytes.length; index += 8192)
    binary += String.fromCharCode(...bytes.subarray(index, index + 8192));
  return btoa(binary);
}
function invalidateFileNavigation() {
  state.fileGeneration++;
  state.fileNavigation = null;
}
function fileIdentity(device) {
  return JSON.stringify([
    device.profile,
    device.identity?.account || "",
    device.identity?.uid || "",
    device.identity?.os || "",
  ]);
}
function fileContextMatches(context) {
  const device = targetFor($("file-target").value);
  return !!context && !!device &&
    context.generation === state.fileGeneration &&
    context.target === $("file-target").value &&
    context.identity === fileIdentity(device) &&
    context.path === $("file-path").value;
}
function acceptFileResult(job, context) {
  if (!fileContextMatches(context)) return;
  if (state.fileJob?.job_id === job.job_id &&
      ((job.record_seq && state.fileJob.record_seq && job.record_seq < state.fileJob.record_seq) ||
       (terminalStates.has(state.fileJob.state) && !terminalStates.has(job.state)))) return;
  state.fileJob = job;
  state.fileContext = context;
  rememberFileFolder(job, context);
  renderFileResult(job);
  renderFileNavigation();
  scheduleFilePoll();
  const navigation = state.fileNavigation;
  if (!navigation || job.request.request_id !== navigation.requestId ||
      !terminalStates.has(job.state)) return;
  // Consume before continuing: a repeated retained result cannot dispatch twice.
  state.fileNavigation = null;
  if (job.state !== "succeeded" || job.result?.error ||
      state.busy || state.pending) return;
  if (!fileJobMatchesDevice(job, targetFor(context.target))) {
    showInline("file-error", new Error("This inspection reported a different account or profile. No file was opened. Refresh and select the intended device route."));
    return;
  }
  const entries = job.result?.entries;
  if (entries?.length !== 1 || typeof entries[0].is_dir !== "boolean") {
    showInline("file-error", new Error("The device did not report this path’s type. No file was opened."));
    return;
  }
  if (entries[0].is_dir && navigation.action === "read") return;
  void runFileRequest(entries[0].is_dir ? "list" : "read", context);
}
function scheduleFilePoll() {
  if (state.filePollTimer || state.filePollActive || !state.connected || document.hidden ||
      !state.fileJob || terminalStates.has(state.fileJob.state) || !fileContextMatches(state.fileContext)) return;
  // Follow the acknowledged ID only. No submission or retry occurs here.
  state.filePollTimer = setTimeout(async () => {
    state.filePollTimer = null;
    const job=state.fileJob, context=state.fileContext, auth=authGeneration;
    if (!job || terminalStates.has(job.state) || !fileContextMatches(context) || !state.csrf || document.hidden) return;
    state.filePollActive = true;
    try {
      const updated = await api("/api/jobs/" + encodeURIComponent(job.job_id));
      if (auth === authGeneration && state.fileJob?.job_id === job.job_id) acceptFileResult(updated,context);
    } catch (error) { if (auth === authGeneration) showConnectionError(error); }
    finally { state.filePollActive = false; scheduleFilePoll(); }
  }, 350);
}
async function submitFile(action, pathOverride, historyIndex = null) {
  invalidateFileNavigation();
  showInline("file-error", null);
  if (state.busy || state.pending) return;
  try {
    const device = assertTarget($("file-target").value,
      "files." + (action === "open" ? "stat" : action));
    const path =
      pathOverride === undefined ? $("file-path").value : pathOverride;
    if (!path.trim())
      throw new Error("Enter an absolute path on the selected device.");
    if (!validFilePath(path, device))
      throw new Error(
        "Use an absolute path in the selected device’s native format.",
      );
    $("file-path").value = path;
    const context = {
      generation: state.fileGeneration, target: targetKey(device),
      identity: fileIdentity(device), path, historyIndex,
    };
    const inspect = action === "open" ||
      (action === "read" && supports(device, "files.stat"));
    await runFileRequest(inspect ? "stat" : action, context, inspect ? action : null);
  } catch (error) {
    showInline("file-error", error);
  }
}
async function runFileRequest(action, context, navigationAction = null) {
  if (!fileContextMatches(context) || state.busy || state.pending ||
      !state.connected || !state.csrf) return;
  try {
    const device = assertTarget(context.target, "files." + action);
    const request = makeRequest(device, "files." + action);
    request.path = context.path;
    if (action === "write") {
      request.content = encodeText($("file-content").value);
      request.write_mode = $("file-write-mode").value;
    }
    if (navigationAction) state.fileNavigation = {
      requestId: request.request_id, action: navigationAction,
    };
    await submit(request, "file", context);
  } catch (error) {
    state.fileNavigation = null;
    showInline("file-error", error);
  }
}
function decodeBytes(value) {
  try {
    const binary = atob(value || "");
    return Uint8Array.from(binary, (character) => character.charCodeAt(0));
  } catch {
    throw new Error("The retained byte payload is not valid base64.");
  }
}
function outputBlock(title, encoded, job, filename) {
  const section = element("section", "detail-section");
  const header = element("div", "detail-section-header");
  header.append(element("h3", "", title));
  try {
    const bytes = decodeBytes(encoded);
    let decoded,
      replacement = false;
    try {
      decoded = new TextDecoder("utf-8", { fatal: true }).decode(bytes);
    } catch {
      decoded = new TextDecoder("utf-8").decode(bytes);
      replacement = true;
    }
    const tools = element("div");
    tools.append(
      button("Copy text", "text-button", async () => {
        try {
          await navigator.clipboard.writeText(decoded);
          toast("Output copied");
        } catch {
          toast("Copy is unavailable. Select the output or use Save bytes.");
        }
      }),
    );
    header.append(tools);
    tools.append(
      button(
        "Save bytes",
        "text-button",
        () => downloadBytes(bytes, filename),
        "download",
      ),
    );
    section.append(
      header,
      element(
        "pre",
        "output" + (title === "Standard error" ? " error-output" : ""),
        decoded || "(empty)",
      ),
    );
    section.append(
      element(
        "p",
        "output-meta",
        sizeLabel(bytes.length) +
          " retained · UTF-8 preview" +
          (replacement
            ? " with replacement characters; saved bytes preserve the original output"
            : "") +
          " · Reported encoding: " +
          (job.result?.encoding || "not reported"),
      ),
    );
  } catch (error) {
    section.append(header, element("p", "job-error", error.message));
  }
  return section;
}
function detailCell(label, value, mono = false) {
  const cell = element("div", "detail-cell");
  cell.append(
    element("span", "detail-label", label),
    element(
      "span",
      "detail-value" + (mono ? " mono" : ""),
      value === undefined || value === null || value === ""
        ? "Not reported"
        : value,
    ),
  );
  return cell;
}
function detailGrid(values) {
  const grid = element("div", "detail-grid");
  for (const [label, value, mono] of values)
    grid.append(detailCell(label, value, mono));
  return grid;
}
function stateExplanation(job) {
  if (job.state === "outcome_unknown")
    return "The operation may have started or completed. Its actual outcome could not be established. Inspect the target before deciding what to do next; Tendril does not automatically run it again.";
  if (job.cancellation_requested && !terminalStates.has(job.state))
    return "Cancellation has been requested. It is not proof of termination; wait for the final result and inspect the recorded termination scope.";
  if (job.state === "queued" || job.state === "accepted") {
    const request = job.request || job;
    const blocker = state.jobs.find(j => j.job_id !== job.job_id && ["running","starting"].includes(j.state) && j.device_id === request.device_id && j.route === request.route && j.profile === request.profile && ["exec","files.write"].includes(j.operation));
    return blocker && ["exec","files.write"].includes(request.operation)
      ? "Waiting behind another command or write on this route. Commands and writes keep their order; read-only file browsing has a separate bounded lane on updated endpoints."
      : "Waiting for the endpoint to start this job. The start deadline is separate from its execution time limit.";
  }
  if (!terminalStates.has(job.state)) return "Captured output refreshes while this job runs on updated endpoints. A quiet command may produce no output. This is a retained job, not an interactive terminal.";
  if (job.state === "cancelled")
    return "The job reports cancellation. Check its termination scope below before assuming all external or detached work stopped.";
  return "";
}
function jobTimestamp(value) {
  const n = Date.parse(value || "");
  return Number.isFinite(n) && n >= Date.UTC(2000,0,1) ? n : null;
}
function durationLabel(ms) {
  const seconds = Math.max(0, Math.floor(ms / 1000));
  return seconds < 60 ? seconds + "s" : Math.floor(seconds / 60) + "m " + seconds % 60 + "s";
}
function jobProgress(job) {
  const now=Date.now(), start=jobTimestamp(job.started_at), finish=jobTimestamp(job.finished_at);
  const timeout=job.request?.timeout_ms ?? job.timeout_ms;
  if (job.state === "queued" || job.state === "accepted") {
    const created=jobTimestamp(job.created), deadline=jobTimestamp(job.expires);
    return "Waiting" + (created ? " " + durationLabel(now-created) : "") + (deadline ? (deadline>now ? " · start within " + durationLabel(deadline-now) : " · start deadline reached; awaiting confirmation") : " · start deadline not reported");
  }
  if (job.state === "starting") return "Starting · preparing the operation";
  if (job.state === "running") {
    if (!start || start>now+5000) return "Running · start time unavailable" + (timeout ? " · limit " + durationLabel(timeout) : "");
    const elapsed=Math.max(0,now-start);
    return "Running " + durationLabel(elapsed) + (timeout ? (elapsed<timeout ? " · " + durationLabel(timeout-elapsed) + " remaining" : " · time limit reached; awaiting termination") : "");
  }
  if (start && finish && finish>=start) return "Execution " + durationLabel(finish-start);
  return "Execution timing not reported";
}
function entriesTable(job, navigate = false) {
  const table = element("table", "file-list");
  const caption = element("caption", "sr-only", "Retained directory entries");
  table.append(caption);
  const body = element("tbody");
  for (const entry of job.result?.entries || []) {
    const row = element("tr"),
      name = element("td");
    if (navigate) {
      const open = button(
        entry.name,
        "file-entry",
        () => {
          invalidateFileNavigation();
          const device = jobDevice(job);
          if (!fileJobMatchesDevice(job, device)) {
            showInline(
              "file-error",
              new Error("The original device route is unavailable."),
            );
            return;
          }
          $("file-target").value = targetKey(device);
          renderTargetIdentity("file");
          const separator = device.identity?.os === "windows" ? "\\" : "/";
          const path =
            job.request.path.replace(/[\\/]+$/, "") + separator + entry.name;
          $("file-path").value = path;
          updateSubmitControls();
          submitFile(entry.is_dir ? "list" : "open", path);
        },
        entry.is_dir ? "folder" : "file",
      );
      name.append(open);
    } else name.append(element("span", "", entry.name));
    row.append(
      name,
      element("td", "", entry.is_dir ? "Directory" : sizeLabel(entry.size)),
    );
    body.append(row);
  }
  table.append(body);
  return table;
}
function renderJobDetail(job) {
  if (job.job_id !== state.selectedJobId) return;
  const scroll = $("job-dialog").scrollTop;
  const request = job.request || {},
    result = job.result || {},
    identity = job.identity || {};
  const fragment = document.createDocumentFragment();
  const heading = element("div", "job-heading-row");
  heading.append(
    element(
      "h3",
      "",
      request.operation === "exec"
        ? request.executable
        : request.operation + " · " + (request.path || ""),
    ),
    badge(job.state),
  );
  fragment.append(heading);
  fragment.append(element("p", "job-progress", jobProgress(job)));
  const explanation = stateExplanation(job);
  if (explanation)
    fragment.append(
      element(
        "p",
        "job-message" + (job.state === "outcome_unknown" ? " warning" : ""),
        explanation,
      ),
    );
  if (result.error) fragment.append(element("p", "job-error", result.error));
  if (result.truncated)
    fragment.append(
      element(
        "p",
        "job-message warning",
        "The retained result is truncated. Output beyond the limit was not retained; directory entries may be only a subset.",
      ),
    );
  const device = jobDevice(job);
  fragment.append(
    detailGrid([
      [
        "Device / route",
        (device ? device.name : request.device_id) + " / " + request.route,
      ],
      ["Native exit code", result.exit_code ?? "Not reported"],
    ]),
  );
  if (request.operation === "exec") {
    if (result.stdout || terminalStates.has(job.state))
      fragment.append(
        outputBlock(
          "Standard output",
          result.stdout,
          job,
          "tendril-" + job.job_id + "-stdout.bin",
        ),
      );
    if (result.stderr)
      fragment.append(
        outputBlock(
          "Standard error",
          result.stderr,
          job,
          "tendril-" + job.job_id + "-stderr.bin",
        ),
      );
  } else {
    fragment.append(
      detailGrid([
        ["Path", request.path, true],
        [
          "Size",
          result.size === undefined ? "Not reported" : sizeLabel(result.size),
        ],
      ]),
    );
    if (request.operation === "files.read" && job.state === "succeeded")
      fragment.append(
        outputBlock(
          "File content",
          result.content,
          job,
          "tendril-" + job.job_id + "-file.bin",
        ),
      );
    if (result.entries) fragment.append(entriesTable(job));
  }
  const details = element("details", "disclosure");
  details.open = state.detailJobId === job.job_id && !!state.detailsOpen;
  details.addEventListener("toggle", () => {
    state.detailJobId = job.job_id;
    state.detailsOpen = details.open;
  });
  details.append(element("summary", "", "Execution details"));
  details.append(
    detailGrid([
      ["Profile", request.profile],
      [
        "Account / UID",
        [identity.account, identity.uid].filter(Boolean).join(" / "),
      ],
      [
        "Operating system / architecture",
        [identity.os, identity.arch].filter(Boolean).join(" / "),
      ],
      ["Termination scope", result.termination],
      ["Created", formatDate(job.created)],
      ["Updated", formatDate(job.updated)],
      ["Accepted by endpoint", jobTimestamp(job.accepted_at) ? formatDate(job.accepted_at) : "Not reported"],
      ["Execution started", jobTimestamp(job.started_at) ? formatDate(job.started_at) : "Not reported"],
      ["Execution finished", jobTimestamp(job.finished_at) ? formatDate(job.finished_at) : "Not reported"],
      ["Timeout", request.timeout_ms + " ms"],
      ["Job ID", job.job_id, true],
      ["Request ID", request.request_id, true],
      [
        "Host / endpoint PID",
        [identity.hostname, identity.pid].filter(Boolean).join(" / "),
      ],
      ["Supervision", identity.supervision],
      ["Home directory", identity.home, true],
    ]),
  );
  if (request.operation === "exec") {
    details.append(
      element("h3", "", "Submitted command"),
      detailGrid([
        ["Executable", request.executable, true],
        ["Working directory", request.cwd || "Device default", true],
      ]),
    );
    details.append(
      element("pre", "output", JSON.stringify(request.args || [], null, 2)),
      element(
        "p",
        "output-meta",
        "Literal argument array, exactly as submitted.",
      ),
    );
  } else if (request.operation === "notification.send") {
    details.append(detailGrid([
      ["Notification title", request.notification_title],
      ["Notification message", request.notification_message],
    ]), element("p", "muted", "Provider acceptance does not confirm display or reading. Recover the original request after an uncertain result; do not resend automatically."));
  } else
    details.append(
      detailGrid([
        ["Write mode", request.write_mode || "Not a write"],
        ["SHA-256", result.sha256, true],
      ]),
    );
  fragment.append(details);
  $("job-detail").replaceChildren(fragment);
  $("cancel-job").hidden = terminalStates.has(job.state);
  $("cancel-job").textContent = job.cancellation_requested
    ? "Cancellation requested"
    : "Request cancellation";
  $("cancel-job").disabled =
    job.cancellation_requested || state.cancelBusy || !state.connected;
  $("job-poll-status").textContent = terminalStates.has(job.state)
    ? "Retained result"
    : "Following this job · every 3 seconds";
  $("job-dialog").scrollTop = scroll;
}
async function openJob(id, existing) {
  state.selectedJobId = id;
  state.selectedJob = existing || null;
  $("job-detail").replaceChildren(
    element("p", "muted", "Loading retained job…"),
  );
  $("cancel-job").hidden = true;
  showDialog("job-dialog");
  try {
    const job = existing || (await api("/api/jobs/" + encodeURIComponent(id)));
    if (id !== state.selectedJobId) return;
    state.selectedJob = job;
    renderJobDetail(job);
  } catch (error) {
    $("job-detail").replaceChildren(element("p", "job-error", error.message));
  }
}
async function cancelJob() {
  if (
    state.cancelBusy ||
    !state.selectedJob ||
    terminalStates.has(state.selectedJob.state)
  )
    return;
  state.cancelBusy = true;
  updateSubmitControls();
  const id = state.selectedJobId;
  try {
    const job = await api("/api/jobs/" + encodeURIComponent(id) + "/cancel", {
      method: "POST",
      body: {},
    });
    if (id === state.selectedJobId) {
      state.selectedJob = job;
      renderJobDetail(job);
    }
    toast(
      "Cancellation requested. Inspect the final state and termination scope.",
    );
  } catch (error) {
    const message = element(
      "p",
      "job-message warning",
      "Cancellation reply unavailable: " +
        error.message +
        " The request may have arrived. Observe this job before requesting again.",
    );
    $("job-detail").prepend(message);
  } finally {
    state.cancelBusy = false;
    updateSubmitControls();
  }
}
function renderFileResult(job) {
  const result = job.result || {};
  const fragment = document.createDocumentFragment();
  fragment.append(
    badge(job.state),
    element("p", "result-path", job.request.path),
  );
  fragment.append(
    element(
      "p",
      "result-meta",
      (jobDevice(job)?.name || job.request.device_id) +
        " · " +
        job.request.route +
        " / " +
        job.request.profile,
    ),
  );
  if (result.error) {
    const unsupported = job.request.operation === "files.read" &&
      result.error.startsWith("UNSUPPORTED_FILE_TYPE");
    const denied = /access is denied|access denied|permission denied|\bEACCES\b/i.test(result.error);
    let message = result.error;
    if (unsupported) message = "This path is a folder, link, or another item that cannot be read as a file. Browse a folder or inspect the path.";
    else if (denied) message = job.request.operation === "files.list"
      ? "This folder cannot be browsed with the selected account. " +
        (jobDevice(job)?.identity?.os === "windows"
          ? "Windows compatibility links, such as My Documents, can intentionally block browsing. Open the actual folder from its parent."
          : "Choose a folder this account can access.")
      : "The device refused access with the selected account. Choose a path this account can access.";
    fragment.append(element("p", "job-error", message));
    if (unsupported || denied) {
      const actions = element("div", "file-result-actions");
      if (unsupported) actions.append(fileResultAction(job, "Inspect path", "stat"),
        fileResultAction(job, "Browse folder", "list"));
      actions.append(fileResultAction(job, "Back to parent", "list",
        parentPath(job.request.path, jobDevice(job)?.identity?.os === "windows")));
      fragment.append(actions);
      const details = element("details", "file-error-detail");
      details.append(element("summary", "", "Device error details"),
        element("pre", "output", result.error));
      fragment.append(details);
    }
  }
  const explanation = stateExplanation(job);
  if (explanation) fragment.append(element("p", "job-message", explanation));
  if (result.truncated)
    fragment.append(
      element(
        "p",
        "job-message warning",
        "This is a truncated retained result; additional content or entries are unavailable.",
      ),
    );
  if (job.state === "succeeded") {
    if (job.request.operation === "files.list") {
      if (result.entries?.length) fragment.append(entriesTable(job, true));
      else
        fragment.append(element("p", "job-message", "The directory is empty."));
    } else if (job.request.operation === "files.stat") {
      const entry = result.entries?.length === 1 ? result.entries[0] : null;
      fragment.append(detailGrid([
        ["Path type", entry?.is_dir === true ? "Folder" :
          entry?.is_dir === false ? "Non-folder item" : "Not reported"],
        ["Account", job.identity?.account || jobDevice(job)?.identity?.account],
      ]));
      fragment.append(element("p", "job-message", entry?.is_dir === true
        ? "This is a folder. Browse it to see its contents."
        : "Inspection reports the target of a link. A non-folder item is not necessarily a readable file."));
      if (entry) {
        const actions = element("div", "file-result-actions");
        actions.append(fileResultAction(job, entry.is_dir ? "Browse folder" : "Read file",
          entry.is_dir ? "list" : "read"));
        fragment.append(actions);
      }
    } else if (job.request.operation === "files.read")
      fragment.append(
        outputBlock(
          "File content",
          result.content,
          job,
          "tendril-" + job.job_id + "-file.bin",
        ),
      );
    if (result.size !== undefined)
      fragment.append(
        element("p", "result-meta", "Size: " + sizeLabel(result.size)),
      );
    if (result.sha256)
      fragment.append(
        element("p", "result-meta mono", "SHA-256: " + result.sha256),
      );
    if (job.request.operation === "files.write")
      fragment.append(
        element(
          "p",
          "job-message",
          "Write succeeded. Read the same path to inspect the persisted content.",
        ),
      );
  }
  $("file-result").replaceChildren(fragment);
  $("file-open-job").hidden = false;
}
function fileJobMatchesDevice(job, device) {
  return !!device && device.profile === job.request.profile &&
    (!job.identity?.uid || job.identity.uid === device.identity?.uid) &&
    (!job.identity?.account || job.identity.account === device.identity?.account);
}
function fileResultAction(job, label, action, path = job.request.path) {
  const device = jobDevice(job);
  const identity = device ? fileIdentity(device) : null;
  const control = button(label, "button secondary small", () => {
    invalidateFileNavigation();
    const current = targetFor($("file-target").value);
    if (!fileJobMatchesDevice(job, current) || current.device_id !== job.request.device_id ||
        current.route !== job.request.route || current.profile !== job.request.profile ||
        fileIdentity(current) !== identity) {
      showInline("file-error", new Error("Select the original device route and account before opening this result."));
      return;
    }
    $("file-path").value = path;
    submitFile(action, path);
  });
  control.disabled = !fileJobMatchesDevice(job, device) || !supports(device, "files." + action);
  return control;
}

$("open-command").addEventListener("click", () => openCommand());
$("command-form").addEventListener("submit", submitCommand);
$("command-target").addEventListener("change", () => {
  renderTargetIdentity("command");
  commandDefaults();
  updateSubmitControls();
});
$("command-mode").addEventListener("change", commandModeChanged);
$("file-target").addEventListener("change", fileTargetChanged);
$("device-search").addEventListener("input", renderDevices);
$("device-status").addEventListener("change", renderDevices);
$("file-new").addEventListener("click", () => {
  invalidateFileNavigation();
  $("file-editor").hidden = false;
  $("file-content").focus();
});
$("file-editor-close").addEventListener("click", () => {
  $("file-editor").hidden = true;
  $("file-new").focus();
});
$("file-path").addEventListener("input", () => {
  invalidateFileNavigation();
  renderFileNavigation();
});
$("file-path").addEventListener("keydown", (event) => {
  if (event.key === "Enter") {
    event.preventDefault();
    submitFile("open");
  }
});
$("file-home").addEventListener("click", () => {
  submitFile("list", targetFor($("file-target").value)?.identity?.home || "");
});
$("file-back").addEventListener("click", () => navigateFileHistory(-1));
$("file-forward").addEventListener("click", () => navigateFileHistory(1));
$("file-up").addEventListener("click", () => {
  $("file-path").value = parentPath(
    $("file-path").value,
    targetFor($("file-target").value)?.identity?.os === "windows",
  );
  submitFile("list");
});
$("summary-online").addEventListener("click", () => {
  $("device-status").value = "online";
  $("device-search").value = "";
  renderDevices();
});
for (const [id, filter] of [
  ["active", "active"],
  ["succeeded", "succeeded"],
  ["attention", ""],
])
  $("summary-" + id).addEventListener("click", () => {
    // Attention links to history with every state visible: do not hide cancelled,
    // expired or unknown outcomes behind a failed-only server filter.
    $("jobs-device").value = "";
    $("jobs-route").value = "";
    $("jobs-state").value = filter;
    state.offset = 0;
    location.hash = "jobs";
    setView();
    refreshJobs().catch(showConnectionError);
  });
$("file-list").addEventListener("click", () => submitFile("open"));
for (const action of ["read", "stat", "write"])
  $("file-" + action).addEventListener("click", () => submitFile(action));
$("file-write-mode").addEventListener("change", () => {
  $("write-mode-hint").textContent =
    $("file-write-mode").value === "replace"
      ? "Replace overwrites the file at this exact path. Existing ownership and ACL metadata may change."
      : "Existing files are preserved in create mode.";
});
$("file-open-job").addEventListener("click", () => {
  if (state.fileJob) openJob(state.fileJob.job_id, state.fileJob);
});
$("cancel-job").addEventListener("click", cancelJob);
$("refresh-button").addEventListener("click", () =>
  state.csrf ? refresh() : connect(),
);
$("reconnect-button").addEventListener("click", connect);
$("session-gate").addEventListener("cancel", event => event.preventDefault());
$("session-sign-in").addEventListener("click", async () => {
  const button = $("session-sign-in");
  button.disabled = true;
  try {
    const data = await api("/api/sign-in", {method: "POST", body: {}, session: true});
    const target = new URL(data.url);
    if (target.protocol !== "https:") throw Error("Sign-in provider unavailable.");
    try { sessionStorage.setItem("tendril-signin-view", state.view); } catch { /* Optional view preference. */ }
    location.assign(target.href);
  } catch (error) { $("session-prompt").textContent = error.message; }
  finally { button.disabled = false; }
});
const operatorChanges = typeof BroadcastChannel === "function" ? new BroadcastChannel("tendril-operator") : null;
function clearOperatorView() {
  requireSignIn(signInMode || "launcher");
  location.reload();
}
operatorChanges?.addEventListener("message", event => {
  if (event.data === "logout" && !desktopHost) clearOperatorView();
});
$("sign-out").addEventListener("click", async () => {
  try {
    await api("/api/session/logout", {method:"POST", body:{}});
    operatorChanges?.postMessage("logout");
    clearOperatorView();
  } catch (error) { toast(error.message); }
});
for (const type of ["pointerdown", "keydown", "wheel", "input"])
  document.addEventListener(type, recordOperatorActivity, {capture:true, passive:true});
$("retry-submission").addEventListener("click", () => {
  if (state.pending && !state.busy) submit(state.pending, state.pendingSource);
});
$("download-request").addEventListener("click", () => {
  if (state.pending)
    downloadBytes(
      JSON.stringify(state.pending, null, 2),
      "tendril-recovery-" + state.pending.request_id + ".json",
      "application/json",
    );
});
for (const id of ["jobs-device", "jobs-route", "jobs-state"])
  $(id).addEventListener("change", () => {
    state.offset = 0;
    refreshJobs().catch(showConnectionError);
  });
$("clear-filters").addEventListener("click", () => {
  for (const id of ["jobs-device", "jobs-route", "jobs-state"])
    $(id).value = "";
  state.offset = 0;
  refreshJobs().catch(showConnectionError);
});
$("page-previous").addEventListener("click", () => {
  state.offset = Math.max(0, state.offset - state.limit);
  refreshJobs().catch(showConnectionError);
});
$("page-next").addEventListener("click", () => {
  state.offset += state.limit;
  refreshJobs().catch(showConnectionError);
});
for (const node of document.querySelectorAll("[data-close]"))
  node.addEventListener("click", () => $(node.dataset.close).close());
for (const dialog of document.querySelectorAll("dialog:not(#session-gate)")) {
  dialog.addEventListener("close", () => {
    if ([...document.querySelectorAll("dialog")].some((d) => d.open)) return;
    const saved = dialog.returnTarget || {};
    let target = saved.id
      ? $(saved.id)
      : [...document.querySelectorAll("[data-route-key], [data-job-key]")].find(
          (node) =>
            (saved.route && node.dataset.routeKey === saved.route) ||
            (saved.job && node.dataset.jobKey === saved.job),
        );
    if (
      !target?.isConnected ||
      target.disabled ||
      !target.getClientRects().length
    )
      target = $("main");
    target.focus({ preventScroll: true });
  });
  dialog.addEventListener("click", (event) => {
    if (event.target !== dialog) return;
    const rect = dialog.getBoundingClientRect();
    if (
      event.clientX < rect.left ||
      event.clientX > rect.right ||
      event.clientY < rect.top ||
      event.clientY > rect.bottom
    )
      dialog.close();
  });
}
window.addEventListener("hashchange", () => {
  if (!consumeLaunchCode()) {
    setView();
    return;
  }
  state.csrf = "";
  state.connected = false;
  updateSubmitControls();
  connect();
});
window.addEventListener("beforeunload", (event) => {
  if (state.pending && !signInMode) {
    event.preventDefault();
    event.returnValue = "";
  }
});
try {
  const returnView = sessionStorage.getItem("tendril-signin-view");
  if (!location.hash && !location.search && ["devices","jobs","files","live","diagnostics"].includes(returnView)) {
    sessionStorage.removeItem("tendril-signin-view");
    history.replaceState(null,"","#"+returnView);
  }
} catch { /* The dashboard also works with optional browser storage disabled. */ }
setView();
updateSubmitControls();
connect();
function resumePolling() {
  if (document.hidden || signInMode) return;
  if (state.csrf && browserDeadline && Date.now() >= browserDeadline) {
    requireSignIn(operatorScope ? "oidc" : "launcher");
    void connect(); // Another tab may have renewed. This only checks the cookie.
    return;
  }
  if (state.csrf) refresh();
  else connect();
}
state.pollTimer = setInterval(resumePolling, 3000);
document.addEventListener("visibilitychange", () => {
  if (!document.hidden && signInMode && !desktopHost) connect();
  else resumePolling();
});

// Keep optional context dismissible without closing the containing dialog.
document.addEventListener("click",event=>{
  for(const details of document.querySelectorAll(".info-disclosure[open]"))
    if(!details.contains(event.target)) details.open=false;
});
document.addEventListener("keydown",event=>{
  if(event.key!=="Escape") return;
  const details=[...document.querySelectorAll(".info-disclosure[open]")].pop();
  if(details){details.open=false;details.querySelector("summary").focus();event.preventDefault();event.stopPropagation();}
},true);
