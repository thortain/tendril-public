# Local diagnostics

Related work: #122. Open **Diagnostics** in the controller dashboard to inspect
recent observations, enable development mode or download a JSON report. The
normal owner-authenticated launch, same-origin and CSRF checks apply. No new
listener or network destination is introduced.

Essential failures, companion start/stop and observed job-state changes are
recorded by default. **Enable for 30 minutes** additionally records successful
broker/API request durations and fixed browser error/navigation categories.
The mode expires automatically and resets to off when the companion restarts.
Browser tabs refresh the current mode every 15 seconds while visible.

The companion stores `diagnostics.jsonl` and `diagnostics.previous.jsonl` in its
protected dashboard state directory. Each file is limited to 512 KiB; memory
retains at most 1,000 events. The interface shows the latest 150. Repeated basic
request failures are sampled once per minute, and capture is capped at 240
events per minute. Dropped-event counts are visible. A storage failure leaves
bounded memory capture available and is explicitly shown as memory-only.

Records contain a fixed category, time, operation/state, canonical resource,
HTTP status, duration and validated job ID where applicable. They exclude
command arguments, scripts, file paths/content, stdout/stderr, credentials,
headers, query strings, raw exception messages/stacks and arbitrary browser text.
Unknown categories are rejected or omitted. Reloaded records pass through the
same allowlist before display/export. Logs remain private local data.

The downloadable report includes events, the companion's build identity,
up to 100 recent sanitized job summaries and available endpoint platform/version
observations. Device identifiers are pseudonymized; names, accounts, homes and
request IDs are excluded. An unavailable broker is reported explicitly.
Review a report before sharing it.

This first pass captures **local companion observations**, not a complete audit
of every process. It does not collect endpoint journals, service stdout, arbitrary
application logs or historical browser clicks. A job observation is timestamped
when the companion saw it; retained creation/update times remain separate in the
report. Events between polling intervals may not be observed. Development mode
does not change execution permissions, retry commands or restart devices.

Acceptance exercises a real authenticated browser, capture toggle, a controlled
browser error, downloaded report and private files, then restarts only a disposable
companion to check retained observations and mode reset. Canary payloads must be
absent from disk and export. Package tests cover permission boundaries, expiration,
sampling and rotation; they do not establish installed-fleet acceptance.
