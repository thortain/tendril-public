'use strict';
const el = id => document.getElementById(id);
let generation = 0;
let pollTimer = null;
let connectionQueue = Promise.resolve();

async function request(path, options = {}) {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 12000);
  try {
    return await fetch(path, { cache: 'no-store', credentials: 'same-origin', ...options, signal: controller.signal });
  } finally { clearTimeout(timeout); }
}

async function refresh(expected = generation) {
  try {
    const r = await request('/api/local-status');
    if (!r.ok) throw Error('Open Tendril from the tray icon or notification to reconnect.');
    const s = await r.json();
    if (expected !== generation) return;
    el('state').textContent = s.state;
    el('message').textContent = s.state === 'Connected'
      ? 'This agent is connected to its controller.' : 'Connection status is reported by the local agent.';
    for (const k of ['route', 'profile', 'version']) el(k).textContent = s[k] || '—';
    el('source').textContent = s.build?.source_known ? s.build.commit + (s.build.modified ? ' (modified source)' : ' (clean build)') : 'Not reported by this agent';
    el('jobs').textContent = s.active_jobs ?? 0;
    el('updated').textContent = s.updated ? new Date(s.updated).toLocaleString() : 'No report yet';
    el('details').hidden = false;
  } catch (e) {
    if (expected !== generation) return;
    el('state').textContent = 'Dashboard unavailable';
    el('message').textContent = e.message;
    el('details').hidden = true;
  }
}

async function poll(expected) {
  await refresh(expected);
  if (expected === generation) pollTimer = setTimeout(() => poll(expected), 10000);
}

function connect(fromHashChange = false) {
  const code = new URLSearchParams(location.hash.slice(1)).get('connect') || '';
  if (fromHashChange && !code) return;
  // Android browsers may reuse an open tab and change only its fragment.
  // Consume each ticket immediately and serialize exchanges so an older
  // response cannot overwrite the new browser-session cookie.
  history.replaceState(null, '', location.pathname + location.search);
  const expected = ++generation;
  clearTimeout(pollTimer);
  pollTimer = null;
  connectionQueue = connectionQueue.then(async () => {
    try {
      const r = await request('/api/session', {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ code }),
      });
      if (expected !== generation) return;
      if (!r.ok) throw Error('Open Tendril from the tray icon or notification to connect.');
      await poll(expected);
    } catch (e) {
      if (expected !== generation) return;
      el('state').textContent = 'Open from Tendril';
      el('message').textContent = e.message;
      el('details').hidden = true;
    }
  });
}

el('refresh').addEventListener('click', () => refresh());
window.addEventListener('hashchange', () => connect(true));
connect();
