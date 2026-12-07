// Invoked only by TestPackagedBrowserSessionRecovery against its disposable broker.
const assert = require("node:assert/strict");
const path = require("node:path");
const {execFileSync} = require("node:child_process");
const {chromium} = require(process.env.TENDRIL_PLAYWRIGHT_MODULE);
const [pkg, stateDir, port] = process.argv.slice(2);
const origin = "http://127.0.0.1:" + port;

function ticket() {
  const output = execFileSync(path.join(pkg,"tendril.exe"),
    ["dashboard-launch","-port",port,"-state",stateDir,"-open=false"],
    {windowsHide:true,stdio:["ignore","pipe","pipe"],encoding:"utf8"});
  const link = new URL(JSON.parse(output).url);
  assert.equal(link.origin,origin);
  return link;
}

(async () => {
  const browser = await chromium.launch({headless:true,executablePath:process.env.TENDRIL_CHROMIUM});
  try {
    const context = await browser.newContext({serviceWorkers:"block"});
    await context.addInitScript(() => { Object.defineProperty(window,"tendrilDesktop",{value:true}); });
    const page = await context.newPage();
    let documents = 0;
    let blocked = false;
    let errors = 0;
    page.on("load", () => ++documents);
    page.on("pageerror", () => ++errors);
    await context.route("**/*",route => {
      const u = new URL(route.request().url());
      if (u.origin !== origin || (blocked && u.pathname === "/api/devices")) return route.abort();
      return route.continue();
    });
    await page.goto(ticket().href);
    const ready = () => page.waitForFunction(() => document.documentElement.dataset.session === "ready");
    await ready();
    await page.evaluate(() => { location.hash = "jobs"; });
    await page.locator(".job-open").first().click();
    await page.waitForFunction(() => document.querySelector("#job-dialog").open && state.selectedJob?.job_id === "retained-fixture");
    const initialDocuments = documents;
    blocked = true;
    await page.evaluate(() => refresh());
    assert.equal(await page.locator("#connection-error").isVisible(),false);
    blocked = false;
    await ready();
    await context.clearCookies();
    await page.waitForFunction(() => document.documentElement.dataset.session === "required");
    assert.equal(await page.locator("#session-gate").isVisible(),true);
    assert.equal(await page.locator("#connection-error").isVisible(),false);
    await page.evaluate(code => resumeTendrilDesktop(code),ticket().hash.slice("#connect=".length));
    await ready();
    assert.equal(await page.locator("#session-gate").isVisible(),false);
    assert.equal(await page.evaluate(() => state.view === "jobs" && document.querySelector("#job-dialog").open && state.selectedJobId === "retained-fixture"),true);
    assert.equal(documents,initialDocuments);
    assert.equal(errors,0);
    await context.close();

    const external = await browser.newContext();
    const web = await external.newPage();
    await web.goto(origin);
    await web.waitForSelector("#session-gate[open]");
    await web.goto(ticket().href);
    await web.waitForFunction(() => document.documentElement.dataset.session === "ready");
    await web.locator("#sign-out").click();
    await web.waitForSelector("#session-gate[open]");
    assert.equal(await web.evaluate(async () => (await fetch("/api/devices")).status),401);
    await external.close();
    console.log("PASS: transient recovery, expired-cookie exchange, same document and retained job, browser sign-out");
  } finally { await browser.close(); }
})().catch(error => { console.error(error.name + ": " + String(error.message).replace(/(connect=|launch=)[\w-]+/g,"$1[redacted]")); process.exitCode=1; });
