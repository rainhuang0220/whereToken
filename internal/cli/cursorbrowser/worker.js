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

async function failure(reason, title) {
  try { await chrome.runtime.sendNativeMessage(host, {action:"failure", reason}); } catch {}
  await show(reason === "unauthorized" ? "IN" : "!", title);
}

function startDate(now, since) {
  const today = Math.floor(now / day) * day;
  const anchor = Date.parse(since + "T00:00:00Z");
  // Recover an overlap in ONE response. Never stitch exports from possibly
  // different signed-in profiles. The host verifies the returned evidence.
  return Number.isFinite(anchor) ? Math.max(today-365*day, Math.min(today-30*day, anchor)) : today-30*day;
}

async function sync(clicked = false) {
  if (busy) return;
  busy = true;
  try {
    const {enabled, retryAt} = await chrome.storage.local.get(["enabled","retryAt"]);
    if (!clicked && !enabled) return;
    if (retryAt > Date.now()) return await show("!", "Rate limited until " + new Date(retryAt).toLocaleString());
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
    url.search = new URLSearchParams({startDate: startDate(now, ready.since), endDate: now, strategy: "tokens"});
    const res = await fetch(url, {credentials:"include", redirect:"manual", cache:"no-store",
      headers:{Accept:"text/csv"}, signal:AbortSignal.timeout(25000)});
    if (res.type === "opaqueredirect") return await failure("redirect", "Unexpected redirect. Check the Cursor dashboard");
    if (res.status === 403) return await failure("forbidden", "Access denied. Check account permissions");
    if (res.status === 429) {
      const value = res.headers.get("Retry-After");
      const retry = /^\d+$/.test(value) ? now + Number(value)*1000 : Date.parse(value);
      await chrome.storage.local.set({retryAt: Number.isFinite(retry) && retry>now ? retry : now+3600000});
      return await failure("rate_limited", "Rate limited. Retrying automatically");
    }
    if (res.status === 401) {
      if (clicked) await chrome.tabs.create({url:"https://cursor.com/dashboard?tab=usage"});
      return await failure("unauthorized", "Sign in to Cursor, then click again");
    }
    if (!res.ok) return await failure("network", "Provider unavailable. Retrying automatically");
    if (res.headers.get("content-type")?.includes("html")) return await failure("invalid", "Expected a Cursor export");
    const csv = await res.text();
    if (csv.length > 32*1024*1024 || !csv.split("\n",1)[0].includes("Total Tokens")) return await failure("invalid", "Check export size or format");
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
    await failure("network", "Sync unavailable. Check the connection and native host");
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
