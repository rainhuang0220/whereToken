// No cookie API, injected script, browser history, tabs permission or local
// storage of usage. The browser owns authentication and session renewal.
const host = "io.github.wheretoken.cursor";
const alarm = "cursor-usage";
const day = 86400000;
let busy = false;

async function show(text, title) {
  await chrome.action.setBadgeText({text});
  await chrome.action.setTitle({title: "whereToken · " + title});
}

async function sync(clicked = false) {
  if (busy) return;
  busy = true;
  try {
    const {enabled} = await chrome.storage.local.get("enabled");
    if (!clicked && !enabled) return;
    const ready = await chrome.runtime.sendNativeMessage(host, {action: "status"});
    if (ready.status !== "ready") {
      await chrome.storage.local.remove("enabled");
      await chrome.alarms.clear(alarm);
      return await show("OFF", "Run wheretoken cursor browser to connect");
    }
    if (clicked) {
      await chrome.storage.local.set({enabled: true});
      await chrome.alarms.create(alarm, {periodInMinutes: 60});
    }
    const now = Date.now();
    const url = new URL("https://cursor.com/api/dashboard/export-usage-events-csv");
    url.search = new URLSearchParams({startDate: Math.floor(now/day)*day - 30*day, endDate: now, strategy: "tokens"});
    const res = await fetch(url, {credentials:"include", redirect:"manual", cache:"no-store",
      headers:{Accept:"text/csv"}, signal:AbortSignal.timeout(25000)});
    if (res.type === "opaqueredirect" || res.status === 401 || res.status === 403) {
      if (clicked) await chrome.tabs.create({url:"https://cursor.com/dashboard?tab=usage"});
      return await show("IN", "Sign in to Cursor, then click again");
    }
    if (!res.ok || res.headers.get("content-type")?.includes("html")) throw Error();
    const csv = await res.text();
    if (csv.length > 32*1024*1024 || !csv.split("\n",1)[0].includes("Total Tokens")) throw Error();
    // A quota endpoint failure must never discard a valid usage export.
    let plan = null;
    try {
      const summary = await fetch("https://cursor.com/api/usage-summary", {
        credentials:"include", redirect:"manual", cache:"no-store", signal:AbortSignal.timeout(3000)
      });
      const pct = summary.ok && (await summary.json()).individualUsage?.plan?.totalPercentUsed;
      if (Number.isFinite(pct) && pct >= 0 && pct <= 100) plan = pct;
    } catch {}
    const result = await chrome.runtime.sendNativeMessage(host, {action:clicked?"connect":"sync", csv, plan});
    if (result.status === "ok") {
      await show("✓", "Synced " + new Date().toLocaleString() + " · " + result.added + " new measured rows");
    } else if (result.status === "mismatch") {
      await show("!", "Check the account and include overlapping history via cursor import");
    } else if(result.status === "empty"){
      await show("—", "No metered usage yet. Click again after using Cursor");
    } else {
      await show("…", "Sync incomplete, retrying automatically");
    }
  } catch {
    await show("!", "Sync unavailable. Check wheretoken cursor browser and your Cursor login");
  } finally {
    busy = false;
  }
}
chrome.action.onClicked.addListener(() => sync(true));
chrome.alarms.onAlarm.addListener(a => { if (a.name === alarm) return sync(); });
chrome.runtime.onStartup.addListener(async () => {
  if ((await chrome.storage.local.get("enabled")).enabled) {
    await chrome.alarms.create(alarm, {periodInMinutes:60});
    await sync();
  }
});
