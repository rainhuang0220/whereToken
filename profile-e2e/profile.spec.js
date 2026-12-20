import { test, expect } from "@playwright/test";
import http from "node:http";
import fs from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const bundle = path.join(repo, "docs", "media", "public-profile-demo");
const staticBundle = path.join(repo, "internal", "profilewebembed", "static");
const mount = "/whereToken/profile/";
let server;
let baseURL;
let baseline;
let snapshot;
let presentation = null;
let requests;

test.beforeAll(async () => {
  const raw = await fs.readFile(path.join(bundle, "profile.json"), "utf8");
  baseline = JSON.parse(raw);
  snapshot = structuredClone(baseline);
  server = http.createServer(async (req, res) => {
    requests.push(req.url);
    const requestURL = new URL(req.url, "http://127.0.0.1");
    if (!requestURL.pathname.startsWith(mount)) {
      res.writeHead(404).end("not found");
      return;
    }
    const relative = requestURL.pathname.slice(mount.length) || "index.html";
    if (relative === "profile.json") {
      res.setHeader("content-type", "application/json");
      res.end(JSON.stringify(snapshot));
      return;
    }
    if (relative === "presentation.json" && presentation) {
      res.setHeader("content-type", "application/json");
      res.end(JSON.stringify(presentation));
      return;
    }
    const safePath = path.resolve(staticBundle, relative);
    if (!safePath.startsWith(staticBundle + path.sep)) {
      res.writeHead(403).end("forbidden");
      return;
    }
    try {
      const body = await fs.readFile(safePath);
      const type = relative.endsWith(".css") ? "text/css" : relative.endsWith(".js") ? "text/javascript" : relative.endsWith(".svg") ? "image/svg+xml" : relative.endsWith(".png") ? "image/png" : relative.endsWith(".jpg") ? "image/jpeg" : relative.endsWith(".json") ? "application/json" : "text/html";
      res.setHeader("content-type", type);
      res.end(body);
    } catch {
      res.writeHead(404).end("not found");
    }
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  baseURL = `http://127.0.0.1:${server.address().port}${mount}`;
});

test.afterAll(async () => {
  await new Promise((resolve) => server.close(resolve));
});

test.beforeEach(() => {
  snapshot = structuredClone(baseline);
  presentation = null;
  requests = [];
});

test("loads the static project subpath with truthful snapshot provenance", async ({ page }) => {
  await page.goto(baseURL);
  await expect(page.locator('[aria-label="Time range"] [aria-selected="true"]')).toHaveText("All");
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods.all.totals.total.display);
  await expect(page.locator("#freshness")).toContainText("DEMO DATA");
  await expect(page.locator("#freshness")).toContainText("updated");

  snapshot.provenance = { kind: "local_sanitized_snapshot", refresh_mode: "manual_publish", live_sync: false };
  await page.reload();
  await expect(page.locator("#freshness")).not.toContainText("DEMO DATA");
  await expect(page.locator("#freshness")).not.toContainText("Public snapshot");
  await expect(page.locator("#freshness")).toContainText("updated");
  await expect(page.locator("#hero-coverage")).toBeVisible();
  await expect(page.locator("#hero-coverage")).toContainText("Collection coverage unverified.");
});

test("switches every range and optional breakdown tab", async ({ page }) => {
  // The range controls must not wait for optical paper rendering.
  // Real visitors may choose the lightweight Cobalt theme.
  presentation = {schema_version:1,public_palette:"cobalt",revision:"ranges"};
  await page.goto(baseURL);
  for (const [label, id] of [["Today", "today"], ["7d", "7d"], ["30d", "30d"], ["53w", "53w"], ["All", "all"]]) {
    await page.getByRole("tab", { name: label, exact: true }).click();
    await expect(page.locator("#hero-value")).toHaveText(snapshot.periods[id].totals.total.display);
  }
  await expect(page.getByRole("tab", { name: "Agents" })).toBeVisible();
  await page.getByRole("tab", { name: "Providers" }).click();
  await expect(page.getByRole("tab", { name: "Providers" })).toHaveAttribute("aria-selected", "true");
  await expect(page.getByRole("tab", { name: "Models" })).toHaveCount(0);

  for (const period of Object.values(snapshot.periods)) period.by_model = structuredClone(period.by_agent);
  const modelSeries = structuredClone(snapshot.activity.series.find((series) => series.dimension === "agent" && (series.metric || "tokens") === "tokens"));
  modelSeries.dimension = "model";
  snapshot.activity.series.push(modelSeries);
  await page.reload();
  await expect(page.getByRole("tab", { name: "Models" })).toBeVisible();
});

test("explains mixed source coverage next to the hero and with exact dates", async ({ page }) => {
  const cursor = snapshot.periods.all.by_agent.find((row) => row.id === "cursor") || snapshot.periods.all.by_agent[0];
  cursor.coverage = {
    tokens: "available",
    requests: "available",
    token_source: "account_api",
    token_window: { from: "2025-09-08", to: "2026-09-14", label: "53w account usage" },
  };
  await page.goto(baseURL);
  await expect(page.locator("#hero-coverage")).toContainText("Coverage varies by source");
  await expect(page.locator("#coverage-table")).toContainText("Sep 8, 2025 – Sep 14, 2026");
});

test("labels a retained account observation with its own window", async ({ page }) => {
  const cursor = snapshot.periods.all.by_agent.find((row) => row.id === "cursor") || snapshot.periods.all.by_agent[0];
  snapshot.as_of_date = "2026-10-27";
  cursor.quality = "degraded";
  cursor.totals.total = { ...cursor.totals.total, status: "partial" };
  cursor.coverage = {
    tokens: "partial",
    requests: "available",
    token_source: "account_api",
    token_window: { from: "2025-10-21", to: "2026-10-23", label: "account usage" },
  };
  await page.goto(baseURL);
  const note = page.locator("#rows button", { hasText: cursor.label }).locator(".rank-note");
  await expect(note).toHaveAttribute("data-freshness", "retained");
  await expect(note).toContainText("Retained");
  await expect(note).toContainText("Oct 23, 2026");
  await expect(note).not.toContainText("Oct 27");
  await expect(page.locator("#freshness")).not.toContainText("Oct 23, 2026");
  await page.getByRole("button", { name: "中文" }).click();
  await expect(note).toContainText("沿用历史观测");
  await expect(note).toContainText("2026年10月23日");
});

test("uses the selected range for the trend window", async ({ page }) => {
  const series = snapshot.activity.series.find((item) => item.dimension === "all" && (item.metric || "tokens") === "tokens");
  series.values.fill(0);
  series.levels.fill(0);
  series.states.fill("empty");
  let end = snapshot.activity.dates.findIndex((date) => date > snapshot.activity.to);
  if (end < 0) end = snapshot.activity.dates.length;
  for (let i = end - 7; i < end; i++) {
    series.values[i] = 1;
    series.levels[i] = 1;
    series.states[i] = "active";
  }
  series.values[end - 30] = 100;
  series.levels[end - 30] = 5;
  series.states[end - 30] = "active";

  await page.goto(baseURL);
  await page.getByRole("tab", { name: "Today", exact: true }).click();
  await expect(page.locator("#trend-label")).toHaveText("Today");
  await expect(page.locator("#trend-value")).toHaveText("1 tokens");
  await page.getByRole("tab", { name: "7d", exact: true }).click();
  await expect(page.locator("#trend-label")).toHaveText("Last 7 days");
  await expect(page.locator("#trend-value")).toHaveText("7 tokens");
  await page.getByRole("tab", { name: "30d", exact: true }).click();
  await expect(page.locator("#trend-label")).toHaveText("Last 30 days");
  await expect(page.locator("#trend-value")).toHaveText("107 tokens");
});

test("announces async status and keeps the trend accessible as range changes", async ({ page }) => {
  await page.goto(baseURL);
  await expect(page.locator("#status")).toHaveAttribute("aria-live", "polite");
  await expect(page.locator("#trend")).toHaveAttribute("aria-label", "Available 53-week activity");
  await page.getByRole("tab", { name: "Today", exact: true }).click();
  await expect(page.locator("#trend")).toHaveAttribute("aria-label", "Today");
  await expect(page.locator('meta[name="theme-color"]')).toHaveCount(2);
});

test("persists filter URL state and exposes mouse and keyboard tooltips", async ({ page }) => {
  await page.goto(baseURL);
  const row = page.locator("#rows button").first();
  await row.click();
  await expect(row).toHaveAttribute("aria-pressed", "true");
  await expect(page).toHaveURL(/filter=/);
  await page.reload();
  await expect(page.locator("#rows button").first()).toHaveAttribute("aria-pressed", "true");

  const active = page.locator("#wall .cell.active").first();
  await active.hover();
  await expect(page.locator("#tip")).toContainText("tokens");
  await expect(page.locator("#tip")).toContainText(await row.locator(".rank-name").innerText());
  await active.focus();
  await expect(page.locator("#tip")).toContainText("tokens");
  await expect(active).toHaveAttribute("aria-describedby", "tip");
});

test("keeps the newest tooltip after rapid A to B to C movement", async ({ page }) => {
  await page.goto(baseURL);
  const cells = page.locator("#wall .cell.active");
  const a = cells.nth(0);
  const b = cells.nth(1);
  const c = cells.nth(2);
  const cDate = await c.getAttribute("data-date");

  await a.dispatchEvent("mouseenter");
  await a.dispatchEvent("mouseleave");
  await b.dispatchEvent("mouseenter");
  await b.dispatchEvent("mouseleave");
  await c.dispatchEvent("mouseenter");

  await expect(page.locator("#tip")).toContainText(formatExpectedDay(cDate));
  await page.waitForTimeout(220);
  await expect(page.locator("#tip")).toBeVisible();
  await expect(page.locator("#tip")).toContainText(formatExpectedDay(cDate));
});

test("keeps tooltip ownership across rapid keyboard focus and mixed hover", async ({ page }) => {
  await page.goto(baseURL);
  const cells = page.locator("#wall .cell.active");
  const a = cells.nth(0);
  const b = cells.nth(1);
  const bDate = await b.getAttribute("data-date");

  await a.focus();
  await b.focus();
  await page.waitForTimeout(220);
  await expect(page.locator("#tip")).toBeVisible();
  await expect(page.locator("#tip")).toContainText(formatExpectedDay(bDate));

  await b.dispatchEvent("mouseenter");
  await b.dispatchEvent("mouseleave");
  await page.waitForTimeout(220);
  await expect(page.locator("#tip")).toBeVisible();
});

test("supports pointer lifecycle and hides after the active trigger leaves", async ({ page }) => {
  await page.goto(baseURL);
  const active = page.locator("#wall .cell.active").first();
  await active.dispatchEvent("pointerenter", { pointerType: "pen" });
  await expect(page.locator("#tip")).toBeVisible();
  await expect(page.locator("#tip > *")).toHaveCount(2);
  await expect(page.locator("#tip")).not.toContainText("Peak day");
  await active.dispatchEvent("pointerleave", { pointerType: "pen" });
  await page.waitForTimeout(220);
  await expect(page.locator("#tip")).toBeHidden();

  await active.dispatchEvent("mouseenter");
  await active.dispatchEvent("mouseleave");
  await page.waitForTimeout(220);
  await expect(page.locator("#tip")).toBeHidden();
});

test("a late default palette preserves the active wall, legend and tooltip", async ({ page }) => {
  let release;
  const hold = new Promise(resolve => { release = resolve; });
  await page.route("**/presentation.json", async route => {
    await hold;
    await route.fulfill({ json: { schema_version: 1, public_palette: "newsprint" } });
  });
  const active = page.locator("#wall .cell.active").first();
  const tip = page.locator("#tip");
  let nodes;
  try {
    await page.goto(baseURL, { waitUntil: "domcontentloaded" });
    await expect(active).toBeVisible();
    nodes = await active.evaluateHandle(cell => [cell, document.querySelector("#legend-less")]);
    await active.dispatchEvent("pointerenter", { pointerType: "pen" });
    await expect(tip).toBeVisible();
  } finally {
    release();
  }
  await expect(page.locator("#palettes [aria-selected=true]")).toHaveCount(1);
  expect(await nodes.evaluate(items => items.every(item => item.isConnected))).toBe(true);
  await expect(tip).toBeVisible();
  await active.dispatchEvent("pointerleave", { pointerType: "pen" });
  await expect(tip).toBeHidden();
});

test("an unrelated pointer leave cannot cancel the open tooltip's close", async ({ page }) => {
  await page.goto(baseURL);
  const cells = page.locator("#wall .cell.active");
  const active = cells.first();
  await active.dispatchEvent("pointerenter", { pointerType: "pen" });
  await expect(page.locator("#tip")).toBeVisible();
  await active.dispatchEvent("pointerleave", { pointerType: "pen" });
  await cells.nth(1).dispatchEvent("pointerleave", { pointerType: "pen" });
  await expect(page.locator("#tip")).toBeHidden();
});

test("clears stale tooltip state before range metric and filter rerenders", async ({ page }) => {
  await page.goto(baseURL);
  const tip = page.locator("#tip");

  await page.locator("#wall .cell.active").first().dispatchEvent("mouseenter");
  await expect(tip).toBeVisible();
  await page.getByRole("tab", { name: "7d", exact: true }).click();
  await expect(tip).toBeHidden();

  await page.locator("#wall .cell.active").first().dispatchEvent("mouseenter");
  await page.getByRole("tab", { name: "Requests", exact: true }).click();
  await expect(tip).toBeHidden();

  await page.locator("#wall .cell.active").first().dispatchEvent("mouseenter");
  await page.locator("#rows button").first().click();
  await expect(tip).toBeHidden();
});

test("clamps tooltips at viewport edges and closes them on resize", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(baseURL);
  const tip = page.locator("#tip");
  const edgeCases = [
    [page.locator("#wall .cell").first(), "start"],
    [page.locator("#wall .cell").last(), "end"],
  ];
  for (const [cell, edge] of edgeCases) {
    await page.locator("#heat-scroll").evaluate((node, side) => {
      node.scrollLeft = side === "start" ? 0 : node.scrollWidth;
    }, edge);
    await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    await cell.dispatchEvent("mouseenter");
    await expect(tip).toBeVisible();
    const box = await tip.boundingBox();
    expect(box.x).toBeGreaterThanOrEqual(8);
    expect(box.y).toBeGreaterThanOrEqual(8);
    expect(box.x + box.width).toBeLessThanOrEqual(382);
    expect(box.y + box.height).toBeLessThanOrEqual(836);
  }
  await page.locator("#heat-scroll").evaluate((node) => { node.scrollLeft -= 20; });
  await expect(tip).toBeHidden();
  await page.locator("#wall .cell").last().dispatchEvent("mouseenter");
  await expect(tip).toBeVisible();
  await page.evaluate(() => window.dispatchEvent(new Event("resize")));
  await expect(tip).toBeHidden();
});

test("persists theme and honors reduced motion", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto(baseURL);
  await page.getByRole("button", { name: "Light" }).click();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
  await page.getByRole("button", { name: "Dark" }).click();
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  const transition = await page.locator("#wall").evaluate((node) => getComputedStyle(node).transitionDuration);
  expect(transition).toBe("0s");

  const cells = page.locator("#wall .cell.active");
  await cells.nth(0).dispatchEvent("mouseenter");
  await cells.nth(0).dispatchEvent("mouseleave");
  await cells.nth(1).dispatchEvent("mouseenter");
  await page.waitForTimeout(220);
  await expect(page.locator("#tip")).toBeVisible();
});

test("keeps structural ink separate from Activity data accents", async ({ page }) => {
  await page.goto(baseURL);
  const visualTokens = () => page.locator("html").evaluate(() => {
    const root = getComputedStyle(document.documentElement);
    const body = getComputedStyle(document.body);
    return {
      page: root.getPropertyValue("--page").trim(),
      surface: root.getPropertyValue("--surface").trim(),
      border: root.getPropertyValue("--border").trim(),
      uiAccent: root.getPropertyValue("--ui-accent").trim(),
      dataAccent: root.getPropertyValue("--data-accent").trim(),
      paper: body.backgroundImage,
    };
  });

  await page.getByRole("tab", { name: "Cobalt", exact: true }).click();
  await expect.poll(visualTokens).toEqual({
    page: "#ffffff",
    surface: "#ffffff",
    border: "#1f2328",
    uiAccent: "#1f2328",
    dataAccent: "#ffd700",
    paper: "none",
  });
  await expect(page.locator(".top")).toHaveCSS("border-bottom-color", "rgb(31, 35, 40)");
  await expect(page.locator(".trend .line")).toHaveCSS("stroke", "rgb(255, 215, 0)");
  await expect(page.locator(".rank-bar i").first()).toHaveCSS("background-color", "rgb(255, 215, 0)");

  await page.getByRole("tab", { name: "Magenta", exact: true }).click();
  await expect.poll(visualTokens).toEqual({
    page: "#ffffff",
    surface: "#ffffff",
    border: "#1f2328",
    uiAccent: "#1f2328",
    dataAccent: "#c2185b",
    paper: "none",
  });
  await expect(page.locator(".top")).toHaveCSS("border-bottom-color", "rgb(31, 35, 40)");
  await expect(page.locator(".trend .line")).toHaveCSS("stroke", "rgb(194, 24, 91)");
  await expect(page.locator(".rank-bar i").first()).toHaveCSS("background-color", "rgb(194, 24, 91)");

  await page.getByRole("tab", { name: "Newsprint", exact: true }).click();
  const newsprint = await visualTokens();
  expect(newsprint.dataAccent).toBe("#1f2328");
  expect(newsprint.page).toBe("#f7f6f1");
  expect(newsprint.paper).toContain("newsprint-surface.jpg");
  expect(newsprint.paper).not.toContain("newsprint-fiber.svg");
  expect(newsprint.paper).not.toContain("newsprint-folds.svg");
  const paperSize = await page.locator("body").evaluate((node) => getComputedStyle(node).backgroundSize);
  expect(paperSize).toContain("560px");
  expect(paperSize).not.toContain("100%");
  expect(await page.locator("body").evaluate((node) => getComputedStyle(node, "::before").content)).toBe("none");
});

test("keeps an explicit dark display preference when the Activity palette changes", async ({ page }) => {
  await page.goto(baseURL);
  await page.getByRole("button", { name: "Dark" }).click();
  await page.getByRole("tab", { name: "Cobalt", exact: true }).click();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await expect.poll(() => page.locator("body").evaluate((node) => getComputedStyle(node).backgroundColor)).toBe("rgb(17, 16, 15)");
});

test("operates the Activity color tabs with arrows and persists the selected palette", async ({ page }) => {
  await page.goto(baseURL);
  const cobalt = page.getByRole("tab", { name: "Cobalt", exact: true });
  const magenta = page.getByRole("tab", { name: "Magenta", exact: true });
  const newsprint = page.getByRole("tab", { name: "Newsprint", exact: true });

  await expect(newsprint).toHaveAttribute("aria-selected", "true");
  await expect(page.locator("#wall .cell.active").first()).toHaveClass(/newsprint/);
  await cobalt.focus();
  await cobalt.press("ArrowRight");
  await expect(magenta).toBeFocused();
  await expect(magenta).toHaveAttribute("aria-selected", "true");
  await magenta.press("End");
  await expect(newsprint).toBeFocused();
  await expect(newsprint).toHaveAttribute("aria-selected", "true");
  await expect(page.locator("#wall .cell.active").first()).toHaveClass(/newsprint/);

  await page.reload();
  await expect(newsprint).toHaveAttribute("aria-selected", "true");
  await expect(page.locator("#wall .cell.active").first()).toHaveClass(/newsprint/);
});

test("shows explicit invalid, empty, and partial states", async ({ page }) => {
  snapshot.schema_version = 999;
  await page.goto(baseURL);
  await expect(page.locator("#status")).toContainText("Could not load public snapshot");

  snapshot = structuredClone(baseline);
  snapshot.data_status = "unavailable";
  for (const period of Object.values(snapshot.periods)) {
    for (const component of Object.values(period.totals)) Object.assign(component, { value: null, display: "—", status: "unavailable" });
  }
  for (const series of snapshot.activity.series) {
    series.values.fill(0);
    series.levels.fill(0);
    series.states.fill("unknown");
  }
  await page.reload();
  await expect(page.locator("#status")).toContainText("No public activity");
  await expect(page.locator("#wall .cell.unknown")).toHaveCount(snapshot.activity.dates.filter((date) => date <= snapshot.activity.to).length);

  snapshot = structuredClone(baseline);
  snapshot.data_status = "partial";
  await page.reload();
  await expect(page.locator("#hero-coverage")).toContainText("Partial coverage");
  await expect(page.locator("#coverage-chip")).toBeVisible();
});

test("keeps the page fixed at 390px and starts the wall at recent weeks", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(baseURL);
  await expect(page.locator("#wall .cell")).toHaveCount(snapshot.activity.dates.filter((date) => date <= snapshot.activity.to).length);
  await expect.poll(() => page.locator("#heat-scroll").evaluate((node) => node.scrollLeft)).toBeGreaterThan(0);
  const dimensions = await page.evaluate(() => ({
    page: document.documentElement.scrollWidth,
    viewport: innerWidth,
    wallLeft: document.getElementById("heat-scroll").scrollLeft,
    wallWidth: document.getElementById("heat-scroll").scrollWidth,
  }));
  expect(dimensions.page).toBeLessThanOrEqual(dimensions.viewport);
  expect(dimensions.wallWidth).toBeGreaterThan(dimensions.viewport);
  expect(dimensions.wallLeft).toBeGreaterThan(0);
  await expect(page.locator("#wall-hint")).toContainText("scroll");
});

test("the final wall column ends at the snapshot day without future buttons", async ({ page }) => {
  for (const [offset, expected] of [[0, 365], [2, 367], [6, 371]]) {
    snapshot.activity.to = snapshot.activity.dates[364 + offset];
    snapshot.as_of_date = snapshot.activity.to;
    // Keep the simulated series consistent with the moved publication date.
    for (const series of snapshot.activity.series) {
      for (let i = 0; i < snapshot.activity.dates.length; i++) {
        if (i <= 364 + offset && series.states[i] === "future") {
          series.states[i] = "empty";
        }
        if (i > 364 + offset) {
          series.states[i] = "future";
          series.values[i] = 0;
          series.levels[i] = 0;
        }
      }
    }
    await page.goto(baseURL);
    const cells = page.locator("#wall .cell");
    await expect(cells).toHaveCount(expected);
    await expect(cells.last()).toHaveAttribute("data-date", snapshot.activity.to);
    await expect(page.locator("#wall .cell.future")).toHaveCount(0);
    await expect(page.locator("#months span")).toHaveCount(53);
  }
});

test("keeps mobile month labels and wrapped metadata rules clean", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(baseURL);
  await page.locator("#heat-scroll").evaluate((node) => {
    const label = [...node.querySelectorAll("#months span")].find((item) => item.textContent && item.offsetLeft > node.clientWidth);
    node.scrollLeft = label.offsetLeft - node.offsetLeft + 5;
    node.dispatchEvent(new Event("scroll"));
  });
  await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(resolve)));
  const layout = await page.evaluate(() => {
    const scroller = document.getElementById("heat-scroll").getBoundingClientRect();
    const monthLabels = [...document.querySelectorAll("#months span")]
      .filter((node) => node.textContent && getComputedStyle(node).visibility !== "hidden")
      .map((node) => node.getBoundingClientRect())
      .filter((rect) => rect.right > scroller.left && rect.left < scroller.right);
    const meta = [...document.querySelectorAll("#hero-meta li")];
    return {
      monthLefts: monthLabels.map((rect) => rect.left),
      scrollerLeft: scroller.left,
      firstMetaLeft: meta[0].getBoundingClientRect().left,
      thirdMetaLeft: meta[2].getBoundingClientRect().left,
      thirdMetaBorder: getComputedStyle(meta[2]).borderLeftWidth,
    };
  });
  expect(Math.min(...layout.monthLefts)).toBeGreaterThanOrEqual(layout.scrollerLeft);
  expect(layout.thirdMetaLeft).toBeCloseTo(layout.firstMetaLeft, 0);
  expect(layout.thirdMetaBorder).toBe("0px");
});

test("makes no external runtime request", async ({ page }) => {
  await page.emulateMedia({reducedMotion:"no-preference"});
  const servedRequests = requests;
  const observedRequests = [];
  page.on("request", req => observedRequests.push(req.url()));
  await page.goto(baseURL+"?palette=newsprint");
  await expect(page.locator("#hero-value")).not.toBeEmpty();
  await expect.poll(() => servedRequests.some(url => url.includes("newsprint-surface.jpg"))).toBe(true);
  const canFold=await page.evaluate(()=>matchMedia("(pointer:fine)").matches &&
    !matchMedia("(prefers-reduced-motion:reduce)").matches && innerWidth>700);
  if (canFold) {
    await expect.poll(() => servedRequests.some(url => url.includes("paper-3d.js")), { timeout: 12000 }).toBe(true);
    await expect.poll(() => servedRequests.some(url => url.includes("paper-worker.js"))).toBe(true);
    await waitForPaperStartup(page);
  }
  const networkRequests = observedRequests.map(url => new URL(url))
    .filter(url => url.protocol === "http:" || url.protocol === "https:");
  for (const url of networkRequests) {
    expect(url.origin, url.href).toBe(new URL(baseURL).origin);
    expect(url.pathname, url.href).toMatch(/^\/whereToken\/profile\//);
  }
  for(const name of ["profile.css","lang.js","messages.js","profile.js","paper.js"]){
    const actual=observedRequests.find(url=>url.includes("/assets/"+name));
    expect(actual).toMatch(/\?v=[0-9a-f]{64}$/);
  }
});

async function waitForPaperStartup(page) {
  // Some headless environments expose OffscreenCanvas but cannot allocate a
  // Worker WebGL context. Assert the explicit degradation in those cases.
  await expect.poll(() => page.evaluate(() => {
    const paper = window.__WT_PAPER3D__?.getDiagnostics();
    return paper?.snapshotReady || paper?.state === "degraded";
  }), { timeout: 15000 }).toBe(true);
  const paper = await page.evaluate(() => window.__WT_PAPER3D__.getDiagnostics());
  if (paper.state === "degraded") {
    expect(paper.error).toMatch(/Worker WebGL2 unavailable|Worker or OffscreenCanvas unavailable/);
    await expect(page.locator("#wt-paper-resident")).toHaveCount(0);
    await expect(page.locator(".overview")).toHaveCSS("opacity", "1");
  }
  return paper;
}

async function waitForPhysicalPaper(page) {
  const paper = await waitForPaperStartup(page);
  if (paper.state === "degraded") test.skip(true, paper.error);
  return paper;
}

test("Press applies ink across the report without filtering the fixed tooltip", async ({ page }) => {
  // The ink must work independently of motion and WebGL, including after
  // the page rebuilds its buttons and rows on a range change.
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto(baseURL + "?palette=newsprint&lang=zh-CN");
  await expect(page.locator(".rank-row").first()).toBeVisible();
  await page.locator("#ranges button").nth(1).click();
  // WebKit can report a valid SVG filter while painting no glyphs at all.
  const label = page.locator("#hero-label");
  const clip = await label.boundingBox();
  const printed = await page.screenshot({ clip });
  await label.evaluate(node => node.style.visibility = "hidden");
  const blank = await page.screenshot({ clip });
  await label.evaluate(node => node.style.removeProperty("visibility"));
  expect(printed.equals(blank)).toBe(false);
  await page.locator("#coverage summary").click();
  await expect(page.locator(".coverage-table table")).toBeVisible();
  const unprinted = await page.evaluate(() => {
    const selectors = [
      "#freshness", ".brand span", "#hero-label", "#hero-meta strong", "#ranges button",
      "#series-heading", "#range-readout", "#months span", "#weekdays span", "#wall-hint",
      "#legend", "#trend-label", "#tabs button", ".rank-name", ".rank-value", ".rank-meta",
      "#coverage summary", ".coverage-table td", ".about p",
    ];
    return selectors.filter(selector => {
      for (let el = document.querySelector(selector); el; el = el.parentElement) {
        if (getComputedStyle(el).filter.includes("#wt-type")) return false;
      }
      return true;
    });
  });
  expect(unprinted).toEqual([]);
  await expect(page.locator("#hero-value")).toHaveCSS("filter", /#wt-absorption/);
  await expect(page.locator("#activity-h")).toHaveCSS("filter", /#wt-absorption/);
  // A second use of SourceGraphic would put a clean type outline back
  // over the printed glyphs, even though the computed filter looks right.
  for (const id of ["wt-absorption", "wt-type"]) {
    const sources = page.locator(`#${id} [in="SourceGraphic"], #${id} [in2="SourceGraphic"]`);
    await expect(sources).toHaveCount(1);
    expect(await sources.evaluate(node => node.localName)).toBe("feDisplacementMap");
  }
  for (const selector of ["#ranges button", "#tabs button", ".rank-value"]) {
    await expect(page.locator(selector).first()).toHaveCSS("-webkit-text-stroke-width", "0px");
  }
  await expect(page.locator("#main, .activity, #tip").evaluateAll(nodes =>
    nodes.map(node => getComputedStyle(node).filter))).resolves.toEqual(["none", "none", "none"]);
  await page.locator("#palettes button").first().click();
  await expect(page.locator("#hero-label")).toHaveCSS("filter", "none");
  await expect(page.locator("#wt-press-plate")).toHaveCount(0);
});

test("Newsprint follows the pointer without repainting the sheet or intercepting controls", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(baseURL + "?palette=newsprint");
  await expect(page.locator("html")).toHaveAttribute("data-paper", "press");
  test.skip(!await page.evaluate(() => matchMedia("(pointer:fine)").matches), "Needs a fine pointer");
  const paper = await waitForPhysicalPaper(page);
  const light = page.locator("#wt-press-light");
  await expect(page.locator("#wt-press-plate")).toHaveCSS("pointer-events", "none");
  await page.mouse.move(320, 160);
  await expect(light).toHaveCSS("pointer-events", "none");
  await expect(light).toHaveCSS("transform", /^matrix/);
  const before = await light.evaluate(node => getComputedStyle(node).transform);
  await page.mouse.move(1080, 680, { steps: 10 });
  await expect(light).not.toHaveCSS("transform", before);
  await page.waitForTimeout(300);
  expect(await page.evaluate(() => window.__WT_PAPER3D__.getDiagnostics())).toMatchObject({
    frameCount: paper.frameCount, captureRevision: paper.captureRevision, folding: false,
  });

  const cell = page.locator("#wall .cell.active").first();
  const originalCell = await cell.elementHandle();
  await cell.click();
  await expect(page.locator("#tip")).toContainText(formatExpectedDay(await cell.getAttribute("data-date")));
  await page.getByRole("tab", { name: "7d", exact: true }).click();
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods["7d"].totals.total.display);
  expect(await originalCell.evaluate(node => node.isConnected)).toBe(true);
  await page.getByRole("tab", { name: "Cobalt", exact: true }).click();
  await expect(light).toHaveCount(0);
  await expect(page.locator("#wt-press-plate")).toHaveCount(0);
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.getByRole("tab", { name: "Newsprint", exact: true }).click();
  await page.mouse.move(400, 200);
  await expect(light).toHaveCount(0);
});

test("Newsprint keeps the classic renderer through range changes and reload", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page.goto(baseURL + "?palette=newsprint&paper=classic");
  await page.getByRole("tab", { name: "7d", exact: true }).click();
  await expect(page).toHaveURL(/[?&]paper=classic(?:&|$)/);
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("data-paper", "classic");
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods["7d"].totals.total.display);
  if (await page.evaluate(() => matchMedia("(pointer:fine)").matches)) await waitForPhysicalPaper(page);
  await page.mouse.move(320, 160);
  await expect(page.locator("#wt-press-light")).toHaveCount(0);
});

test("Newsprint is one whole printed document with identical layout and resident ink", async ({ page }) => {
  await page.emulateMedia({reducedMotion:"no-preference"});
  test.setTimeout(70000);
  await page.setViewportSize({width:1440,height:900});
  await page.goto(baseURL+"?palette=cobalt");
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods.all.totals.total.display);
  const rects=()=>page.evaluate(()=>Object.fromEntries(
    ["main","hero-value","hero-meta","activity-h","wall","trend-card","break-h","rows"].map(id=>{
      const rect=document.getElementById(id).getBoundingClientRect();
      return [id,[rect.x,rect.y,rect.width,rect.height]];
    })
  ));
  const cobalt=await rects();
  await page.getByRole("tab",{name:"Newsprint",exact:true}).click();
  await expect(page.locator("#wt-physical-paper")).toHaveCount(0);
  await waitForPhysicalPaper(page);
  const newsprint=await rects();
  for(const id of Object.keys(cobalt)) {
    for(let axis=0;axis<4;axis++) expect(Math.abs(cobalt[id][axis]-newsprint[id][axis])).toBeLessThan(.5);
  }
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods.all.totals.total.display);
  const physical=await page.evaluate(()=>window.__WT_PAPER3D__?.getDiagnostics());
  expect(physical.materialMaps).toBe(true);
  expect(physical.printedInkResident).toBe(true);
  expect(physical.inkVisibleAtRest).toBe(true);
  expect(physical.geometryVertices).toBeGreaterThanOrEqual(4);
  expect(physical.phase).toBe("resting");
  expect(physical.folding).toBe(false);
  expect(physical.presenting).toBe("UV-printed resident D4 mesh");
  expect(physical.sheetCssWidth).toBe(await page.evaluate(() => document.documentElement.clientWidth));
  expect(physical.sheetCssHeight).toBe(await page.evaluate(()=>document.documentElement.scrollHeight));
  expect(physical.sheetCssHeight).toBeGreaterThan(await page.locator("#main").evaluate(node=>node.getBoundingClientRect().height));
  expect(physical.effectiveInkScale).toBeGreaterThanOrEqual(1);
  await expect(page.locator("#wt-paper-resident")).toHaveCSS("position","absolute");
  const canvasBox=await page.locator("#wt-paper-resident").boundingBox();
  expect(canvasBox).toEqual({x:0,y:0,width:physical.sheetCssWidth,height:physical.sheetCssHeight});
  const drawingBuffer=await page.locator("#wt-paper-resident").evaluate(node=>({width:node.width,height:node.height,dpr:Math.min(devicePixelRatio||1,2)}));
  expect(drawingBuffer.width).toBe(Math.floor(physical.sheetCssWidth * physical.effectiveInkScale));
  expect(drawingBuffer.height).toBe(Math.floor(physical.sheetCssHeight * physical.effectiveInkScale));
  await expect(page.locator(".top-inner")).toHaveCSS("opacity","1");
  await expect(page.locator("#main > .overview")).toHaveCSS("opacity","1");

  await page.getByRole("tab",{name:"7d",exact:true}).click();
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods["7d"].totals.total.display);
  await waitForPhysicalPaper(page);
  await page.getByRole("tab",{name:"Requests",exact:true}).click();
  await expect(page.locator("#hero-label")).toHaveText("Requests");
  await page.getByRole("tab",{name:"Providers",exact:true}).click();
  await expect(page.getByRole("tab",{name:"Providers",exact:true})).toHaveAttribute("aria-selected","true");
  await page.getByRole("button",{name:"中文",exact:true}).click();
  await expect(page.locator("html")).toHaveAttribute("lang","zh-CN");
  await page.getByRole("button",{name:"深色",exact:true}).click();
  await expect(page.locator("html")).toHaveAttribute("data-theme","dark");
  await expect(page.locator("#hero-value")).toHaveCSS("color","rgb(242, 238, 232)");
  await page.getByRole("tab",{name:"Cobalt",exact:true}).click();
  expect((await rects()).main.slice(0,3)).toEqual(cobalt.main.slice(0,3));
  await expect(page.locator("#wall .cell")).not.toHaveCount(0);
});

test("a report change immediately removes the outdated physical frame", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(baseURL + "?palette=newsprint");
  await waitForPhysicalPaper(page);
  const pending = await page.evaluate(() => {
    const before = window.__WT_PAPER3D__.getDiagnostics();
    const ranges = document.querySelector("#ranges");
    for (const label of ["7d", "30d", "7d"]) {
      [...ranges.querySelectorAll("button")].find(button => button.textContent === label).click();
    }
    const after = window.__WT_PAPER3D__.getDiagnostics();
    return {
      previous: before.readyRevision,
      visible: document.documentElement.classList.contains("wt-physical-print"),
      opacity: getComputedStyle(document.querySelector(".overview")).opacity,
      ready: after.snapshotReady,
      width: document.documentElement.clientWidth,
      height: document.documentElement.scrollHeight,
      hero: document.querySelector("#hero-value").textContent,
    };
  });
  expect(pending.visible).toBe(false);
  expect(pending.opacity).toBe("1");
  expect(pending.ready).toBe(false);
  expect(pending.hero).toBe(snapshot.periods["7d"].totals.total.display);
  await expect.poll(() => page.evaluate(() => window.__WT_PAPER3D__.getDiagnostics().snapshotReady), { timeout: 15000 }).toBe(true);
  const current = await page.evaluate(() => window.__WT_PAPER3D__.getDiagnostics());
  expect(current.readyRevision).toBeGreaterThan(pending.previous);
  expect(current.readyRevision).toBe(current.captureRevision);
  expect(current.sheetCssHeight).toBe(pending.height);
  expect(current.meshCssWidth).toBe(pending.width);
  expect(current.meshCssHeight).toBe(pending.height);
  expect(current.textureSize[0]).toBe(Math.floor(pending.width * current.effectiveInkScale));
  expect(current.textureSize[1]).toBe(Math.floor(pending.height * current.effectiveInkScale));
  expect(current.documentKey).toContain("range=7d");
});

test("Newsprint folds the outer document corner without surrendering its printed mesh",async ({ page })=>{
  test.setTimeout(70000);
  await page.emulateMedia({reducedMotion:"no-preference"});
  await page.setViewportSize({width:1440,height:900});
  await page.goto(baseURL+"?palette=newsprint");
  const fine=await page.evaluate(()=>matchMedia("(pointer:fine)").matches);
  if(!fine)return;
  await waitForPhysicalPaper(page);
  await expect(page.locator("#wt-paper-resident")).toHaveCount(1);
  await expect(page.locator("html")).toHaveClass(/wt-physical-print/);
  await expect(page.locator("html")).not.toHaveClass(/wt-paper-folding/);
  const width = await page.evaluate(() => document.documentElement.clientWidth);
  const start={x:width - 11,y:13};
  await page.mouse.move(start.x,start.y);
  await page.mouse.down();
  // Physics activation is intentionally delayed until the visitor drags
  // beyond 12px. This keeps ordinary corner clicks natively clickable.
  expect((await page.evaluate(()=>window.__WT_PAPER3D__?.getDiagnostics())).folding).toBe(false);
  await gradualMouseMove(page,start,{x:start.x-140,y:start.y+115},20);
  await expect.poll(()=>page.evaluate(()=>window.__WT_PAPER3D__?.getDiagnostics().folding),{timeout:8000}).toBe(true);
  await expect(page.locator("html")).toHaveClass(/wt-paper-folding/);
  await expect.poll(()=>page.evaluate(()=>window.__WT_PAPER3D__?.getDiagnostics().angleDegrees),{timeout:5000}).toBeGreaterThan(20);
  await page.mouse.up();
  await expect.poll(()=>page.evaluate(()=>window.__WT_PAPER3D__?.getDiagnostics().phase),{timeout:10000}).toBe("resting");
  await expect(page.locator("#main")).toHaveCount(1);
  await expect(page.locator("#wt-physical-paper")).toHaveCount(0);
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods.all.totals.total.display);
  const resting=await page.evaluate(()=>window.__WT_PAPER3D__.getDiagnostics());
  expect(resting.printedInkResident).toBe(true);
  expect(resting.inkVisibleAtRest).toBe(true);
  expect(resting.presenting).toBe("UV-printed resident D4 mesh");
  await expect(page.locator("html")).toHaveClass(/wt-physical-print/);
  await expect(page.locator("html")).not.toHaveClass(/wt-paper-folding/);
  await expect(page.locator("#main")).toHaveCSS("opacity","1");
});

test("keyboard navigation returns to native text during an active fold", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(baseURL + "?palette=newsprint");
  const paper = await waitForPhysicalPaper(page);
  const start = { x: paper.sheetCssWidth - 12, y: 13 };
  await page.mouse.move(start.x, start.y);
  await page.mouse.down();
  await gradualMouseMove(page, start, { x: start.x - 145, y: 123 }, 14);
  await expect(page.locator("html")).toHaveClass(/wt-paper-folding/);
  await page.keyboard.press("Tab");
  await expect(page.locator(".top-inner")).toHaveCSS("opacity", "1");
  await expect.poll(() => page.evaluate(() => window.__WT_PAPER3D__.getDiagnostics().phase)).toBe("resting");
  await expect(page.locator("html")).not.toHaveClass(/wt-paper-folding/);
  await page.mouse.up();
});

const paperState = page => page.evaluate(() => window.__WT_PAPER3D__.getDiagnostics());

async function waitForFoldPhase(page, phase) {
  await expect.poll(async () => (await paperState(page)).phase, { timeout: 15000 }).toBe(phase);
  return paperState(page);
}

async function latchPressCorner(page, start) {
  await page.mouse.move(start.x, start.y);
  await page.mouse.down();
  await gradualMouseMove(page, start, { x: start.x - 370, y: start.y + 305 }, 28);
  await expect.poll(async () => (await paperState(page)).angleDegrees, { timeout: 8000 }).toBeGreaterThan(150);
  expect((await paperState(page)).plasticCreases).toBe(0);
  await page.mouse.up();
  const latched = await waitForFoldPhase(page, "latched");
  expect(latched).toMatchObject({
    edition: "press", plasticCreases: 0, creasePositions: [], creaseLighting: false, printedInkResident: true,
  });
  return latched;
}

test("Newsprint keeps classic short-pull creases across reload until the palette changes", async ({ page }) => {
  test.setTimeout(60000);
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(baseURL + "?palette=newsprint&paper=classic");
  const paper = await waitForPhysicalPaper(page);
  const start = { x: paper.sheetCssWidth - 12, y: 13 };
  await page.mouse.move(start.x, start.y);
  await page.mouse.down();
  await gradualMouseMove(page, start, { x: start.x - 115, y: start.y + 90 }, 24);
  await expect.poll(async () => (await paperState(page)).angleDegrees).toBeGreaterThan(45);
  await page.mouse.up();
  const scarred = await waitForFoldPhase(page, "resting");
  expect(scarred).toMatchObject({ edition: "classic", plasticCreases: 1, creaseLighting: true });
  await page.reload();
  expect(await waitForPhysicalPaper(page)).toMatchObject({ plasticCreases: 1, creaseLighting: true });
  await page.getByRole("tab", { name: "Cobalt", exact: true }).click();
  await page.getByRole("tab", { name: "Newsprint", exact: true }).click();
  expect((await waitForPhysicalPaper(page)).plasticCreases).toBe(0);
});

test("Newsprint preserves an opened Press crease across changes in the same document only",async ({page})=>{
  test.setTimeout(90000);
  await page.emulateMedia({reducedMotion:"no-preference"});
  await page.setViewportSize({width:1440,height:900});
  await page.goto(baseURL+"?palette=newsprint");
  if(!await page.evaluate(()=>matchMedia("(pointer:fine)").matches))return;
  await waitForPhysicalPaper(page);
  const initial=await page.evaluate(()=>window.__WT_PAPER3D__.getDiagnostics());
  expect(initial.fullMaterialBuilds).toBe(1);
  // Ordinary margin drags must not fold the paper.
  await page.mouse.move(12,270);
  await page.mouse.down();await page.mouse.move(105,308,{steps:7});await page.mouse.up();
  expect((await page.evaluate(()=>window.__WT_PAPER3D__.getDiagnostics())).plasticCreases).toBe(0);
  // A corner tap must not enter the paper physics solver.
  const width = await page.evaluate(() => document.documentElement.clientWidth);
  await page.mouse.move(width - 12,13);await page.mouse.down();await page.mouse.up();
  expect((await page.evaluate(()=>window.__WT_PAPER3D__.getDiagnostics())).phase).toBe("resting");
  const start = { x: width - 12, y: 13 };
  const latched = await latchPressCorner(page, start);
  const tip = latched.flapPoints.find(point => point.u > .5 && point.v > .5);
  expect(tip).toBeTruthy();
  // Click inside the turned paper, away from the rounded silhouette of its tip.
  const x = tip.x * .75 + start.x * .25, y = tip.y * .75 + start.y * .25;
  expect(await page.evaluate(([x, y]) => document.elementFromPoint(x, y)?.id, [x, y])).toBe("wt-press-grip");
  await page.mouse.click(x, y);
  const scarred = await waitForFoldPhase(page, "resting");
  expect(scarred.plasticCreases).toBe(1);
  const initialLine = scarred.creasePositions[0];
  expect(initialLine.anchor).toEqual({ x: "right", y: "top", dx: 0, dy: 0 });
  await expect(page.locator("#wt-paper-shadow")).toBeVisible();
  await expect(page.locator("#wt-paper-shadow")).toHaveCSS("pointer-events", "none");
  await expect(page.locator("#hero-value")).toHaveCSS("opacity", "1");
  const checkLine = diagnostic => {
    expect(diagnostic.plasticCreases).toBe(1);
    const line = diagnostic.creasePositions[0];
    expect(line.anchor).toEqual(initialLine.anchor);
    const shift = diagnostic.sheetCssWidth - scarred.sheetCssWidth;
    for (const end of ["start", "end"]) {
      expect(Math.hypot(line[end].x - initialLine[end].x - shift, line[end].y - initialLine[end].y)).toBeLessThanOrEqual(2);
    }
    expect(diagnostic.creaseLighting).toBe(true);
  };
  await page.evaluate(() => {
    window.__WT_STALE_PRINTS = 0;
    const sample = () => {
      const paper = window.__WT_PAPER3D__.getDiagnostics();
      if (document.documentElement.classList.contains("wt-physical-print") &&
        (paper.readyRevision !== paper.captureRevision ||
          paper.sheetCssHeight !== document.documentElement.scrollHeight)) {
        window.__WT_STALE_PRINTS++;
      }
    };
    new MutationObserver(sample).observe(document.documentElement, { attributes: true, attributeFilter: ["class"] });
    window.addEventListener("wt:profile-render", sample);
  });
  await page.getByRole("tab",{name:"7d",exact:true}).click();
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods["7d"].totals.total.display);
  await expect.poll(()=>page.evaluate(()=>window.__WT_PAPER3D__?.getDiagnostics().snapshotReady),{timeout:25000}).toBe(true);
  const afterRange=await page.evaluate(()=>window.__WT_PAPER3D__.getDiagnostics());
  checkLine(afterRange);
  expect(afterRange.printedInkResident).toBe(true);
  expect(await page.evaluate(()=>window.__WT_STALE_PRINTS)).toBe(0);
  const previousFast=afterRange.fastInkUpdates;
  // The second click is an ink-only change on the same sheet.
  await page.getByRole("tab",{name:"Requests",exact:true}).click();
  await expect(page.locator("#hero-label")).toHaveText("Requests");
  await expect.poll(()=>page.evaluate(()=>window.__WT_PAPER3D__?.getDiagnostics().snapshotReady),{timeout:25000}).toBe(true);
  const afterMetric=await page.evaluate(()=>window.__WT_PAPER3D__.getDiagnostics());
  checkLine(afterMetric);
  expect(afterMetric.fastInkUpdates).toBeGreaterThan(previousFast);
  expect(afterMetric.lastInkUpdateMs).toBeLessThan(700);
  expect(await page.evaluate(()=>window.__WT_STALE_PRINTS)).toBe(0);
  expect(afterMetric.phase).toBe("resting");
  // Growing the report keeps the crease anchored to its original corner.
  const beforeResize=afterMetric.sheetCssHeight;
  await page.evaluate(()=>{
    const extension=document.createElement("div");
    extension.id="wt-simulated-report-expansion";
    extension.style.height="240px";
    extension.style.pointerEvents="none";
    document.body.appendChild(extension);
  });
  await expect.poll(()=>page.evaluate(()=>window.__WT_PAPER3D__?.getDiagnostics().sheetCssHeight),{timeout:16000})
    .toBeGreaterThan(beforeResize+100);
  await expect.poll(()=>page.evaluate(()=>window.__WT_PAPER3D__?.getDiagnostics().snapshotReady),{timeout:25000}).toBe(true);
  const resized=await page.evaluate(()=>window.__WT_PAPER3D__.getDiagnostics());
  checkLine(resized);
  expect(resized.fullMaterialBuilds).toBe(afterMetric.fullMaterialBuilds);
  expect(await page.evaluate(()=>window.__WT_STALE_PRINTS)).toBe(0);
  await page.evaluate(() => document.querySelector("#wt-simulated-report-expansion").remove());
  await expect.poll(() => page.evaluate(() => window.__WT_PAPER3D__.getDiagnostics().sheetCssHeight))
    .toBe(beforeResize);
  const shrank = await waitForPhysicalPaper(page);
  expect(shrank.sheetCssHeight).toBe(beforeResize);
  checkLine(shrank);
  expect(shrank.lightReused).toBe(true);
  expect(shrank.lightCacheBytes).toBeLessThanOrEqual(16 * 1024 * 1024);
  await page.setViewportSize({ width: 1280, height: 900 });
  await expect.poll(async () => (await paperState(page)).sheetCssWidth, { timeout: 15000 }).toBeLessThan(width);
  checkLine(await waitForPhysicalPaper(page));
  await page.getByRole("tab",{name:"Cobalt",exact:true}).click();
  await expect(page.locator("#wt-paper-shadow")).toHaveCount(0);
  await page.getByRole("tab",{name:"Newsprint",exact:true}).click();
  checkLine(await waitForPhysicalPaper(page));
  await page.reload();
  expect(await waitForPhysicalPaper(page)).toMatchObject({
    edition: "press", plasticCreases: 0, creasePositions: [], creaseLighting: false,
  });
  await expect(page.locator("#wt-paper-shadow")).toHaveCount(0);
});

test("Newsprint Press leaves light pulls unmarked and records a deep fold only on reopening",async ({page})=>{
  test.setTimeout(90000);
  await page.emulateMedia({reducedMotion:"no-preference"});
  await page.setViewportSize({width:1440,height:900});
  await page.goto(baseURL+"?palette=newsprint");
  if(!await page.evaluate(()=>matchMedia("(pointer:fine)").matches))return;
  await waitForPhysicalPaper(page);
  const start={x:await page.evaluate(() => document.documentElement.clientWidth - 12),y:13};
  await page.evaluate(()=>{
    window.__wtCapturedPointerId=1;
    document.addEventListener("pointerdown",event=>{
      window.__wtCapturedPointerId=event.pointerId;
    },{once:true,capture:true});
  });
  await page.mouse.move(start.x,start.y);
  await page.mouse.down();
  await page.evaluate(()=>document.dispatchEvent(new PointerEvent("pointermove",{
    bubbles:true,pointerId:window.__wtCapturedPointerId,
    pointerType:"mouse",clientX:0,clientY:0,buttons:0
  })));
  const before=await page.evaluate(()=>window.__WT_PAPER3D__?.getDiagnostics());
  expect(before.targetDegrees).toBeLessThan(4);
  await gradualMouseMove(page,start,{x:start.x-115,y:start.y+90},24);
  await expect.poll(()=>page.evaluate(()=>window.__WT_PAPER3D__?.getDiagnostics().angleDegrees),{timeout:8000}).toBeGreaterThan(55);
  const short=await page.evaluate(()=>window.__WT_PAPER3D__?.getDiagnostics());
  // The target stays below the fast-latch threshold on every browser.
  expect(short.targetDegrees).toBeLessThan(118);
  await page.mouse.up();
  const after = await waitForFoldPhase(page, "resting");
  expect(after.physicalMeshResident).toBe(true);
  expect(after.printedInkResident).toBe(true);
  expect(after).toMatchObject({ plasticCreases: 0, creasePositions: [], creaseLighting: false });
  await expect(page.locator("#wt-paper-shadow")).toHaveCount(0);
  const latched = await latchPressCorner(page, start);
  expect(latched.creaseLength).toBeGreaterThan(short.creaseLength);
  const tip=latched.flapPoints.find(point=>point.u>.5&&point.v>.5);
  expect(tip).toBeTruthy();
  await page.mouse.move(tip.x,tip.y);
  await page.mouse.down();
  await gradualMouseMove(page,tip,{x:tip.x+260,y:tip.y-190},24);
  await expect.poll(()=>page.evaluate(()=>window.__WT_PAPER3D__?.getDiagnostics().targetDegrees),{timeout:8000}).toBeLessThan(100);
  await page.mouse.up();
  const reopened = await waitForFoldPhase(page, "resting");
  expect(reopened).toMatchObject({ plasticCreases: 1, creaseLighting: true });
  expect(reopened.printedInkResident).toBe(true);
  expect(reopened.inkVisibleAtRest).toBe(true);
  await expect(page.locator("#wt-paper-resident")).toHaveCount(1);
});

test("Escape opens a latched Newsprint Press corner and leaves one crease", async ({ page }) => {
  test.setTimeout(60000);
  await page.emulateMedia({ reducedMotion: "no-preference" });
  // The desktop preview sidebar is narrower than the mobile layout breakpoint.
  await page.setViewportSize({ width: 623, height: 768 });
  await page.goto(baseURL + "?palette=newsprint");
  const paper = await waitForPhysicalPaper(page);
  await latchPressCorner(page, { x: paper.sheetCssWidth - 12, y: 13 });
  await page.keyboard.press("Escape");
  expect(await waitForFoldPhase(page, "resting")).toMatchObject({
    plasticCreases: 1, creaseLighting: true, folding: false,
  });
  await expect(page.locator("#wt-press-grip")).toHaveCount(0);
});

// The macOS Playwright WebKit host can crash in scrollbarVisibilityDidChange
// when AppKit's overlay scroller timer fires after the page was destroyed.
// The native fade has no DOM event. Keep the page alive only on that host.
async function finishWheelGesture(page, browserName) {
  if (browserName === "webkit" && process.platform === "darwin") await page.waitForTimeout(2000);
}

test("Press turns half the sheet, stays registered on scroll, and can be pulled open again", async ({ page, browserName }) => {
  test.setTimeout(60000);
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(baseURL + "?palette=newsprint");
  const paper = await waitForPhysicalPaper(page);
  const width = paper.sheetCssWidth;
  const y = Math.round(Math.min(740, paper.sheetCssHeight / 2));
  const state = () => paperState(page);
  // Exercise both rims across engines. Keep Firefox clear of the native
  // overlay scrollbar, which can intercept a press in the rightmost 5px.
  const fromLeft = browserName === "firefox";
  const fromRim = distance => fromLeft ? distance : width - distance;
  const start = { x: fromRim(8), y };
  const middle = { x: width / 2, y };
  // Pace large pulls like the corner tests. A coalesced jump across the
  // page can be rejected by the controller's fast-jump guard.
  async function pullTo(x, steps) {
    await page.mouse.move(start.x, start.y);
    await page.mouse.down();
    await gradualMouseMove(page, start, { x, y }, steps);
  }
  // Even a substantial bend leaves the rim unmarked when dragged back
  // before release. Wait for the actual bend so this cannot pass at rest.
  await pullTo(middle.x, 16);
  await expect.poll(async () => (await state()).angleDegrees, { timeout: 8000 }).toBeGreaterThan(90);
  await gradualMouseMove(page, middle, { x: fromRim(50), y }, 12);
  await page.mouse.up();
  expect(await waitForFoldPhase(page, "resting")).toMatchObject({ plasticCreases: 0, creaseLighting: false });
  // Release and wheel inside the document, clear of either scrollbar.
  await pullTo(fromRim(width - 16), 24);
  await page.mouse.up();
  await expect.poll(async () => (await state()).phase, { timeout: 15000 }).toBe("latched");
  expect(await state()).toMatchObject({
    edition: "press", grabType: "vertical-edge", flatFraction: .5, plasticCreases: 0, creasePositions: [],
  });
  await expect(page.locator("#wt-paper-fold")).toHaveCSS("pointer-events", "none");
  const before = await state();
  const frame = await page.locator("#wt-paper-fold").boundingBox();
  await page.mouse.wheel(0, 135);
  await expect.poll(async () => (await state()).cameraScrollY).toBeGreaterThan(0);
  const after = await state();
  expect(after.folding).toBe(true);
  expect(after.frameCount).toBe(before.frameCount);
  const scrolled = await page.locator("#wt-paper-fold").boundingBox();
  expect(scrolled.y).toBeCloseTo(frame.y - after.cameraScrollY, 1);
  // Start the return pull directly on a heat cell hidden behind the flap.
  const cells = page.locator("#wall .cell.active");
  const cell = fromLeft ? cells.last() : cells.first();
  const point = await cell.evaluate(node => {
    const r = node.getBoundingClientRect();
    const x = r.x + r.width / 2, y = r.y + r.height / 2;
    return { x, y, hit: document.elementFromPoint(x, y)?.id };
  });
  expect(point.hit).toBe("wt-press-grip");
  await page.mouse.move(point.x, point.y);
  await page.mouse.down();
  await gradualMouseMove(page, point, { x: fromRim(40), y: point.y }, 24);
  await page.mouse.up();
  const opened = await waitForFoldPhase(page, "resting");
  expect(opened).toMatchObject({ plasticCreases: 1, creaseLighting: true });
  expect(opened.creasePositions[0].start.x).toBeCloseTo(width / 2, 2);
  await page.getByRole("tab", { name: "7d", exact: true }).click();
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods["7d"].totals.total.display);
  await finishWheelGesture(page, browserName);
});

test("the lower outer corner folds after scrolling without remapping the document",async ({page})=>{
  test.setTimeout(70000);
  await page.emulateMedia({reducedMotion:"no-preference"});
  await page.setViewportSize({width:1440,height:900});
  await page.goto(baseURL+"?palette=newsprint");
  if(!await page.evaluate(()=>matchMedia("(pointer:fine)").matches))return;
  await waitForPhysicalPaper(page);
  await page.evaluate(()=>window.scrollTo(0,document.documentElement.scrollHeight));
  const scroll=await page.evaluate(()=>scrollY);
  expect(scroll).toBeGreaterThan(0);
  await expect.poll(()=>page.evaluate(()=>window.__WT_PAPER3D__.getDiagnostics().cameraScrollY)).toBeCloseTo(scroll,1);
  await page.mouse.move(18,887);
  await page.mouse.down();
  await page.mouse.move(185,680,{steps:20});
  await expect.poll(()=>page.evaluate(()=>window.__WT_PAPER3D__.getDiagnostics().angleDegrees),{timeout:8000}).toBeGreaterThan(25);
  await page.mouse.up();
  await expect.poll(()=>page.evaluate(()=>window.__WT_PAPER3D__.getDiagnostics().printedInkResident)).toBe(true);
});

test("printed Newsprint sleeps at rest and falls back when WebGL is unavailable",async ({page})=>{
  test.setTimeout(70000);
  await page.emulateMedia({reducedMotion:"no-preference"});
  await page.goto(baseURL+"?palette=newsprint");
  if(await page.evaluate(()=>matchMedia("(pointer:fine)").matches)) {
    await waitForPhysicalPaper(page);
    await page.waitForTimeout(600);
    const frames=await page.evaluate(()=>window.__WT_PAPER3D__.getDiagnostics().frameCount);
    await page.waitForTimeout(300);
    expect(await page.evaluate(()=>window.__WT_PAPER3D__.getDiagnostics().frameCount)).toBe(frames);
  }
  await page.route("**/paper-worker.js?*", async route => {
    const response = await route.fetch();
    const withoutGL = `const getContext = OffscreenCanvas.prototype.getContext;
      OffscreenCanvas.prototype.getContext = function (name, ...args) {
        return name === "webgl2" ? null : getContext.call(this, name, ...args);
      };
`;
    await route.fulfill({ response, body: withoutGL + await response.text() });
  });
  await page.reload();
  await expect.poll(() => page.evaluate(() => window.__WT_PAPER3D__?.getDiagnostics().state)).toBe("degraded");
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods.all.totals.total.display);
  await expect(page.locator(".hero")).toHaveCSS("opacity","1");
  await expect(page.locator("html")).not.toHaveClass(/wt-physical-print/);
  await expect(page.locator("#wt-paper-resident")).toHaveCount(0);
  await page.getByRole("tab",{name:"7d",exact:true}).click();
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods["7d"].totals.total.display);
});

test("Newsprint keeps controls usable while worker startup is blocked and without Worker", async ({ page, browserName }) => {
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page.setViewportSize({ width: 1440, height: 900 });
  let intercepted = false;
  let allowStartup;
  const blocked = new Promise(resolve => { allowStartup = resolve; });
  await page.route("**/paper-worker.js?*", async route => {
    intercepted = true;
    await blocked;
    await route.continue();
  });
  try {
    // Firefox may keep the load event pending for an early worker. The
    // native report must already be usable before that request completes.
    await page.goto(baseURL + "?palette=newsprint", { waitUntil: "domcontentloaded" });
    await expect.poll(() => intercepted).toBe(true);
    await expect(page.locator(".overview")).toHaveCSS("opacity", "1");
    await page.getByRole("tab", { name: "7d", exact: true }).click();
    await expect(page.locator("#hero-value")).toHaveText(snapshot.periods["7d"].totals.total.display);
    await page.getByRole("tab", { name: "7d", exact: true }).press("ArrowRight");
    await expect(page.getByRole("tab", { name: "30d", exact: true })).toBeFocused();
    await expect(page.locator("#hero-value")).toHaveText(snapshot.periods["30d"].totals.total.display);
    // macOS WebKit 2203 can crash in the overlay scrollbar hide timer
    // after reload. Suppress its painting only on this document. Keep
    // the native wheel event and verify scrolling through worker startup.
    if (browserName === "webkit" && process.platform === "darwin") {
      await page.evaluate(() => { document.documentElement.style.scrollbarWidth = "none"; });
      await expect(page.locator("html")).toHaveCSS("scrollbar-width", "none");
    }
    await page.mouse.wheel(0, 400);
    await expect.poll(() => page.evaluate(() => scrollY)).toBeGreaterThan(0);
  } finally {
    allowStartup();
  }
  // Verify recovery on the same document before testing a new one without
  // Worker. The scroll and range choice must survive a late first frame.
  await waitForPaperStartup(page);
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods["30d"].totals.total.display);
  expect(await page.evaluate(() => scrollY)).toBeGreaterThan(0);

  await page.addInitScript(() => { window.Worker = undefined; });
  await page.reload();
  await expect.poll(() => page.evaluate(() => window.__WT_PAPER3D__?.getDiagnostics().state)).toBe("degraded");
  await expect(page.locator("#wt-paper-resident")).toHaveCount(0);
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods["30d"].totals.total.display);
});

test("Newsprint degrades gracefully to HTML on small screens", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page.setViewportSize({width:390,height:844});
  await page.goto(baseURL + "?palette=newsprint");
  await expect(page.locator("#wt-physical-paper")).toBeHidden();
  await expect(page.locator("#wt-paper-resident")).toHaveCount(0);
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods.all.totals.total.display);
  await expect(page.locator("#wall .cell")).not.toHaveCount(0);
});

test("uses the owner palette for a clean visitor and keeps a visitor choice local", async ({ browser }) => {
  presentation = { schema_version: 1, public_palette: "cobalt", revision: "9" };
  const owner = await browser.newContext();
  const page = await owner.newPage();
  await page.goto(baseURL);
  await expect(page.getByRole("tab", { name: "Cobalt", exact: true })).toHaveAttribute("aria-selected", "true");
  await page.getByRole("tab", { name: "Magenta", exact: true }).click();
  await page.reload();
  await expect(page.getByRole("tab", { name: "Magenta", exact: true })).toHaveAttribute("aria-selected", "true");
  await owner.close();

  const visitor = await browser.newContext();
  const fresh = await visitor.newPage();
  await fresh.goto(baseURL);
  await expect(fresh.getByRole("tab", { name: "Cobalt", exact: true })).toHaveAttribute("aria-selected", "true");
  await fresh.goto(`${baseURL}?palette=newsprint`);
  await expect(fresh.getByRole("tab", { name: "Newsprint", exact: true })).toHaveAttribute("aria-selected", "true");
  await fresh.goto(baseURL);
  await expect(fresh.getByRole("tab", { name: "Cobalt", exact: true })).toHaveAttribute("aria-selected", "true");
  await visitor.close();
});

test("an unknown public palette configuration falls back to Newsprint", async ({ page }) => {
  presentation = { schema_version: 99, public_palette: "cobalt" };
  await page.goto(baseURL);
  await expect(page.getByRole("tab", { name: "Newsprint", exact: true })).toHaveAttribute("aria-selected", "true");
});

test("does not fall back to All when selected token series is missing", async ({ page }) => {
  const agent = snapshot.periods.all.by_agent[0];
  snapshot.activity.series = snapshot.activity.series.filter((series) => !(
    series.dimension === "agent" && series.id === agent.id && (series.metric || "tokens") === "tokens"
  ));
  const hasRequests = snapshot.activity.series.some((series) => series.dimension === "agent" && series.id === agent.id && series.metric === "requests");
  if (!hasRequests) {
    const template = structuredClone(snapshot.activity.series.find((series) => series.dimension === "all"));
    template.dimension = "agent";
    template.id = agent.id;
    template.label = agent.label;
    template.metric = "requests";
    snapshot.activity.series.push(template);
  }
  agent.quality = "degraded";
  agent.totals.total = { value: null, display: "—", status: "unavailable" };
  agent.share = "—";
  agent.coverage = { tokens: "unavailable", requests: "available", token_source: "local", token_window: null, reason: "account_api_skipped" };

  await page.goto(baseURL);
  await page.locator("#rows button").first().click();
  await expect(page.locator("#wall-empty")).toContainText("Token activity unavailable");
  await expect(page.locator("#wall .cell")).toHaveCount(0);
  await page.getByRole("button", { name: "View request activity" }).click();
  await expect(page).toHaveURL(/metric=requests/);
  await expect(page.locator("#wall .cell")).toHaveCount(snapshot.activity.dates.filter((date) => date <= snapshot.activity.to).length);
  await expect(page.locator("#tip")).toBeHidden();
  const active = page.locator("#wall .cell.active").first();
  if (await active.count()) {
    await active.hover();
    await expect(page.locator("#tip")).toContainText("requests");
  }
});

test("switches Tokens and Requests without treating counts as tokens", async ({ page }) => {
  await page.goto(baseURL);
  await expect(page.getByRole("tab", { name: "Tokens", exact: true })).toHaveAttribute("aria-selected", "true");
  await page.getByRole("tab", { name: "Requests", exact: true }).click();
  await expect(page).toHaveURL(/metric=requests/);
  await expect(page.locator("#hero-label")).toHaveText("Requests");
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods.all.requests.display);
  const active = page.locator("#wall .cell.active").first();
  await active.hover();
  await expect(page.locator("#tip")).toContainText("requests");
  await expect(page.locator("#tip")).not.toContainText("tokens");
});

const hostedRoute = "https://wheretoken.plainlist.space/api/v1/public-profile/rainhuang0220?view=verified";

async function serveHostedProfile(page, envelope) {
  await page.addInitScript(() => {
    window.__WT_LIVE_ORIGIN = "https://wheretoken.plainlist.space";
    window.__WT_LIVE_OWNER = "rainhuang0220";
  });
  await page.route(hostedRoute, (route) => route.fulfill({ json: envelope }));
}

function verifiedEnvelope(snap) {
  return {
    schema: "wheretoken.public-profile-live",
    schema_version: 1,
    owner: { github_login: "rainhuang0220" },
    freshness: { mode: "near_real_time", source: "hosted", updated_at: new Date(Date.now() - 3 * 60 * 1000).toISOString() },
    data_revision: snap.snapshot_id,
    presentation: { schema_version: 1, public_palette: "newsprint", revision: "1" },
    snapshot: snap,
    wall: {
      phase: "verified",
      verified_at: new Date(Date.now() - 2 * 60 * 1000).toISOString(),
      verified_snapshot_id: snap.snapshot_id,
      verified_total: snap.periods.all.totals.total.value,
      verified_as_of_date: snap.as_of_date,
    },
  };
}

test("replaces the fallback when a newer hosted snapshot is valid", async ({ page }) => {
  snapshot.provenance = { kind: "local_sanitized_snapshot", refresh_mode: "manual_publish", live_sync: false };
  const hosted = structuredClone(snapshot);
  hosted.snapshot_id = "sha256:" + "6".repeat(64);
  hosted.generated_at = "2026-09-10T07:00:00Z";
  hosted.as_of_date = "2026-09-10";
  hosted.periods.all.totals.total = { value: 420000000, display: "420.00M", status: "available" };
  await serveHostedProfile(page, verifiedEnvelope(hosted));
  await page.goto(baseURL);
  await expect(page.locator("#hero-value")).toHaveText("420.00M");
  await expect(page.locator("#freshness")).toContainText("hosted");
  await expect(page.locator("#freshness")).toContainText("minutes ago");
  await expect(page.locator("#hero-coverage")).toBeVisible();
  await expect(page.locator("#hero-coverage")).toContainText("Collection coverage unverified.");
  await expect(page.locator("#freshness")).toHaveAttribute("data-snapshot-id", hosted.snapshot_id);
  await expect(page.locator("#freshness")).toHaveAttribute("data-as-of-date", "2026-09-10");
});

test("retains the newest verified snapshot across reload and hosted failure", async ({ page }) => {
  snapshot.provenance = { kind: "local_sanitized_snapshot", refresh_mode: "manual_publish", live_sync: false };
  const hosted = structuredClone(snapshot);
  hosted.snapshot_id = "sha256:" + "6".repeat(64);
  hosted.generated_at = "2026-09-11T07:00:00Z";
  hosted.as_of_date = "2026-09-11";
  hosted.periods.all.totals.total = { value: 420000000, display: "420.00M", status: "available" };
  await serveHostedProfile(page, verifiedEnvelope(hosted));
  await page.goto(baseURL);
  await expect(page.locator("#freshness")).toHaveAttribute("data-snapshot-id", hosted.snapshot_id);

  const stale = structuredClone(hosted);
  stale.snapshot_id = "sha256:" + "5".repeat(64);
  stale.as_of_date = "2026-09-10";
  stale.generated_at = "2026-09-10T07:00:00Z";
  stale.periods.all.totals.total = { value: 410000000, display: "410.00M", status: "available" };
  await page.unroute(hostedRoute);
  await page.route(hostedRoute, (route) => route.fulfill({ json: verifiedEnvelope(stale) }));
  await page.reload();
  await expect(page.locator("#hero-value")).toHaveText("420.00M");
  await expect(page.locator("#freshness")).toContainText("saved snapshot");

  await page.unroute(hostedRoute);
  await page.route(hostedRoute, (route) => route.fulfill({ status: 503, json: {} }));
  await page.reload();
  await expect(page.locator("#hero-value")).toHaveText("420.00M");
  await expect(page.locator("#freshness")).toHaveAttribute("data-snapshot-id", hosted.snapshot_id);

  snapshot.snapshot_id = "sha256:" + "7".repeat(64);
  snapshot.as_of_date = "2026-09-12";
  snapshot.generated_at = "2026-09-12T07:00:00Z";
  snapshot.periods.all.totals.total = { value: 430000000, display: "430.00M", status: "available" };
  await page.reload();
  await expect(page.locator("#hero-value")).toHaveText("430.00M");
  await expect(page.locator("#freshness")).toHaveAttribute("data-snapshot-id", snapshot.snapshot_id);
  await expect(page.locator("#freshness")).toContainText("committed snapshot");
});

for (const [caseName, asOfDate, total] of [
  ["an older owner-local date with a higher total", "2026-11-12", 22000000000],
  ["a later owner-local date with a lower total", "2026-11-17", 20000000000],
]) {
  test(`keeps Pages when the hosted wall has ${caseName}`, async ({ page }) => {
    snapshot.provenance = { kind: "local_sanitized_snapshot", refresh_mode: "manual_publish", live_sync: false };
    snapshot.as_of_date = "2026-11-16";
    snapshot.generated_at = "2026-11-16T02:32:00Z";
    snapshot.periods.all.totals.total = { value: 20440000000, display: "20.44B", status: "available" };
    const hosted = structuredClone(snapshot);
    hosted.snapshot_id = "sha256:" + "5".repeat(64);
    hosted.as_of_date = asOfDate;
    hosted.periods.all.totals.total = { value: total, display: "Older hosted wall", status: "available" };
    await serveHostedProfile(page, verifiedEnvelope(hosted));
    await page.goto(baseURL);
    await expect(page.locator("#freshness")).toContainText("committed snapshot");
    await expect(page.locator("#hero-value")).toHaveText("20.44B");
    await expect(page.locator("#freshness")).toHaveAttribute("data-snapshot-id", snapshot.snapshot_id);
  });
}

test("keeps Pages when the hosted envelope has a different data revision", async ({ page }) => {
  snapshot.provenance = { kind: "local_sanitized_snapshot", refresh_mode: "manual_publish", live_sync: false };
  const hosted = structuredClone(snapshot);
  hosted.generated_at = "2026-09-10T07:00:00Z";
  hosted.as_of_date = "2026-09-10";
  hosted.periods.all.totals.total = { value: 420000000, display: "420.00M", status: "available" };
  const envelope = verifiedEnvelope(hosted);
  envelope.data_revision = "sha256:" + "a".repeat(64);
  await serveHostedProfile(page, envelope);
  await page.goto(baseURL);
  await expect(page.locator("#freshness")).toContainText("committed snapshot");
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods.all.totals.total.display);
});

test("shows degraded source coverage alongside a newly verified wall", async ({ page }) => {
  snapshot.provenance = { kind: "local_sanitized_snapshot", refresh_mode: "manual_publish", live_sync: false };
  const hosted = structuredClone(snapshot);
  hosted.snapshot_id = "sha256:" + "8".repeat(64);
  hosted.as_of_date = "2026-11-16";
  hosted.generated_at = "2026-11-16T02:32:00Z";
  hosted.periods.all.totals.total = { value: 20440000000, display: "20.44B", status: "available" };
  hosted.source_status = [
    { source: "cursor", status: "AUTH_REQUIRED", coverage_through_utc: "2026-11-08",
      gaps_utc: [{ from: "2026-11-09", to: "2026-11-16" }] },
    { source: "kimi", status: "CONFIRMED_ZERO" },
  ];
  await serveHostedProfile(page, verifiedEnvelope(hosted));
  await page.goto(baseURL);
  await expect(page.locator("#hero-value")).toHaveText("20.44B");
  await expect(page.locator("#freshness")).toContainText("verified");
  await expect(page.locator("#hero-coverage")).toContainText("authorization required");
  await expect(page.locator("#hero-coverage")).toContainText("2026-11-08 UTC");
  await expect(page.locator("#hero-coverage")).not.toContainText("confirmed zero");
});

test("never replaces GitHub-verified fallback with unverified hosted usage", async ({ page }) => {
  snapshot.provenance = { kind: "local_sanitized_snapshot", refresh_mode: "manual_publish", live_sync: false };
  const fallback = snapshot.periods.all.totals.total.display;
  const newer = structuredClone(snapshot);
  newer.periods.all.totals.total = {value: 99900000000, display: "99.9B", status: "available"};
  await page.addInitScript(() => {
    window.__WT_LIVE_ORIGIN = "https://wheretoken.plainlist.space";
    window.__WT_LIVE_OWNER = "rainhuang0220";
  });
  await page.route("https://wheretoken.plainlist.space/**", (route) => route.fulfill({
    contentType: "application/json",
    body: JSON.stringify({
      schema: "wheretoken.public-profile-live", schema_version: 1,
      freshness: {mode: "near_real_time", source: "hosted", updated_at: new Date().toISOString()},
      snapshot: newer,
      wall: {phase: "pending", verified_snapshot_id: snapshot.snapshot_id,
        verified_total: snapshot.periods.all.totals.total.value, verified_as_of_date: snapshot.as_of_date},
    }),
  }));
  await page.goto(baseURL);
  await expect(page.locator("#hero-value")).toHaveText(fallback);
  await expect(page.locator("#hero-value")).not.toHaveText("99.9B");
});

test("keeps the committed snapshot when the hosted profile is unavailable or invalid", async ({ page }) => {
  snapshot.provenance = { kind: "local_sanitized_snapshot", refresh_mode: "manual_publish", live_sync: false };
  const fallback = snapshot.periods.all.totals.total.display;
  await page.addInitScript(() => {
    window.__WT_LIVE_ORIGIN = "https://wheretoken.plainlist.space";
    window.__WT_LIVE_OWNER = "rainhuang0220";
  });
  await page.route("https://wheretoken.plainlist.space/**", (route) => route.fulfill({
    status: 503,
    contentType: "application/json",
    body: "{}",
  }));
  await page.goto(baseURL);
  await expect(page.locator("#hero-value")).toHaveText(fallback);
  await expect(page.locator("#freshness")).toContainText("hosted unavailable");
  await expect(page.locator("#freshness")).toContainText("committed snapshot");

  await page.unroute("https://wheretoken.plainlist.space/**");
  await page.route("https://wheretoken.plainlist.space/**", (route) => route.fulfill({
    contentType: "application/json",
    body: JSON.stringify({ schema: "wheretoken.public-profile-live", schema_version: 99 }),
  }));
  await page.reload();
  await expect(page.locator("#hero-value")).toHaveText(fallback);
  await expect(page.locator("#freshness")).toContainText("committed snapshot");
});

test("rejects a verified hosted snapshot that contains a private path", async ({ page }) => {
  snapshot.provenance = { kind: "local_sanitized_snapshot", refresh_mode: "manual_publish", live_sync: false };
  const fallback = snapshot.periods.all.totals.total.display;
  const leaked = structuredClone(snapshot);
  leaked.snapshot_id = "sha256:" + "7".repeat(64);
  leaked.generated_at = "2026-09-10T07:00:00Z";
  leaked.as_of_date = "2026-09-10";
  leaked.periods.all.totals.total = { value: 420000000, display: "/Users/secret", status: "available" };
  await serveHostedProfile(page, verifiedEnvelope(leaked));
  await page.goto(baseURL);
  await expect(page.locator("#freshness")).toContainText("committed snapshot");
  await expect(page.locator("#hero-value")).toHaveText(fallback);
});

test("a visitor palette does not publish and an owner confirms on the same page", async ({ page }) => {
  snapshot.provenance = { kind: "local_sanitized_snapshot", refresh_mode: "manual_publish", live_sync: false };
  const calls = [];
  await page.addInitScript(() => {
    window.__WT_LIVE_ORIGIN = "https://wheretoken.plainlist.space";
    window.__WT_LIVE_OWNER = "rainhuang0220";
  });
  await page.route("https://wheretoken.plainlist.space/**", (route) => {
    calls.push(route.request().method() + " " + route.request().url());
    if (route.request().method() === "POST" && route.request().url().endsWith("/publish")) {
      const headers = route.request().headers();
      if (headers.authorization !== "Bearer wtp_1.owner" || headers["x-csrf-token"] !== "csrf-owner") {
        return route.fulfill({ status: 403, body: "csrf" });
      }
      return route.fulfill({
        contentType: "application/json",
        body: JSON.stringify({
          id: "job-1",
          phase: "published",
          phase_label: "已发布",
          palette: "magenta",
          result: "published",
          snapshot_id: snapshot.snapshot_id,
          retry_readme: false,
        }),
      });
    }
    return route.fulfill({ status: 404, body: "{}" });
  });
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(baseURL);
  await expect(page.locator("#palette-mode")).toHaveText("Previewing");
  const apply = page.locator("#apply-github");
  await expect(apply).toBeVisible();
  await expect(apply).toHaveText("Sign in to publish");
  const paletteBox = await page.locator("#palettes").boundingBox();
  const applyBox = await apply.boundingBox();
  expect(applyBox.y).toBeGreaterThan(paletteBox.y);
  expect(applyBox.y).toBeLessThan(paletteBox.y + 120);
  await page.getByRole("tab", { name: "Magenta", exact: true }).click();
  await expect(page.locator("html")).toHaveAttribute("data-activity-palette", "magenta");
  expect(calls.some((line) => line.includes("/publish"))).toBe(false);
  await page.evaluate(() => sessionStorage.setItem("wt-profile-session", JSON.stringify({
    token: "wtp_1.visitor",
    csrf: "csrf-visitor",
    login: "someoneelse",
    expires_at: "2099-01-01T00:00:00.000Z",
  })));
  await page.reload();
  await expect(page.locator("#apply-github")).toBeHidden();
  await expect(page.locator("#palette-mode")).toHaveText("Preview only");
  await page.evaluate(() => sessionStorage.setItem("wt-profile-session", JSON.stringify({
    token: "wtp_1.owner",
    csrf: "csrf-owner",
    login: "rainhuang0220",
    expires_at: "2099-01-01T00:00:00.000Z",
  })));
  await page.reload();
  await expect(page.locator("#palette-mode")).toHaveText("Previewing");
  await page.getByRole("tab", { name: "Newsprint", exact: true }).click();
  await expect(page.locator("#palette-mode")).toHaveText("Published · Newsprint");
  await page.getByRole("tab", { name: "Magenta", exact: true }).click();
  await expect(page.locator("#palette-mode")).toHaveText("Previewing");
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.getByRole("button", { name: "Publish to GitHub profile" })).toBeVisible();
  await page.getByRole("button", { name: "Publish to GitHub profile" }).click();
  await expect(page.locator("#publish-dialog")).toBeVisible();
  await expect(page.locator("#publish-title")).toHaveText("Publish to GitHub profile");
  await expect(page.locator("#publish-summary")).toHaveText("Apply Magenta to github.com/rainhuang0220");
  await expect(page.locator("#publish-target")).toHaveText("https://github.com/rainhuang0220");
  await expect(page.getByRole("button", { name: "Publish", exact: true })).toBeVisible();
  expect(calls.filter((line) => line.includes("/publish"))).toHaveLength(0);
  await page.getByRole("button", { name: "Publish", exact: true }).click();
  await expect(page.locator("#publish-progress")).toHaveText("Published");
  expect(calls.some((line) => line.startsWith("POST") && line.includes("/publish"))).toBe(true);
});

test("paints cobalt and magenta from the same tokens as the preview SVG", async ({ page }) => {
  const series = snapshot.activity.series.find((item) => item.dimension === "all" && (item.metric || "tokens") === "tokens");
  series.states.fill("empty");
  series.values.fill(0);
  series.levels.fill(5);
  series.states[10] = "active";
  series.values[10] = 10_000_000;
  series.states[11] = "active";
  series.values[11] = 1_000_000_000;
  series.states[12] = "future";
  series.states[13] = "unknown";
  const rgb = (hex) => {
    const n = Number.parseInt(hex.slice(1), 16);
    return `rgb(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255})`;
  };
  const bg = (index) => page.locator("#wall .cell").nth(index).evaluate((node) => getComputedStyle(node).backgroundColor);

  await page.emulateMedia({ colorScheme: "light" });
  await page.goto(baseURL);
  await page.getByRole("button", { name: "Light" }).click();
  await page.getByRole("tab", { name: "Cobalt", exact: true }).click();
  await expect.poll(() => bg(0)).toBe(rgb("#EFF2F5"));
  await expect.poll(() => bg(10)).toBe(rgb("#A1C4FD"));
  await expect.poll(() => bg(11)).toBe(rgb("#084FBA"));
  await expect.poll(() => bg(12)).toBe(rgb("#F6F8FA"));
  await expect.poll(() => bg(13)).toBe(rgb("#D1D9E0"));

  await page.getByRole("button", { name: "Dark" }).click();
  await expect.poll(() => bg(0)).toBe(rgb("#24292F"));
  await expect.poll(() => bg(10)).toBe(rgb("#425D88"));
  await expect.poll(() => bg(11)).toBe(rgb("#A2C5FF"));
  await expect.poll(() => bg(12)).toBe(rgb("#1C2128"));
  await expect.poll(() => bg(13)).toBe(rgb("#444C56"));

  await page.getByRole("tab", { name: "Magenta", exact: true }).click();
  await expect.poll(() => bg(10)).toBe(rgb("#7F466D"));
  await expect.poll(() => bg(11)).toBe(rgb("#F8A5DD"));
  await page.getByRole("button", { name: "Light" }).click();
  await expect.poll(() => bg(10)).toBe(rgb("#F7A4DB"));
  await expect.poll(() => bg(0)).toBe(rgb("#EFF2F5"));

  await page.getByRole("tab", { name: "Newsprint", exact: true }).click();
  await expect.poll(() => bg(10)).toBe(rgb("#B8B8B8"));
  await expect.poll(() => bg(0)).toBe(rgb("#E8E8E6"));
  await page.getByRole("button", { name: "Dark" }).click();
  await expect.poll(() => bg(10)).toBe(rgb("#B8B8B8"));
  await expect.poll(() => bg(0)).toBe(rgb("#E6E2D8"));
});

test("opens the local dashboard only after an explicit choice and never as a publish link", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(baseURL);
  await expect(page.locator("#owner-set-link")).toHaveCount(0);
  await expect(page.locator("#owner-set-note")).toContainText("does not change the GitHub profile");
  const open = page.locator("#local-dash");
  await expect(open).toBeVisible();
  await expect(page.locator("#local-dialog")).toBeHidden();
  await open.click();
  await expect(page.locator("#local-dialog")).toBeVisible();
  await expect(page.locator("#local-open")).toHaveAttribute("data-local-href", "http://127.0.0.1:8787/");
  await expect(page.locator("#local-open")).not.toHaveAttribute("data-local-href", /intent=publish/);
  expect(requests.some((url) => url.includes(":8787"))).toBe(false);
  await page.locator("#local-cancel").click();
  await expect(page.locator("#local-dialog")).toBeHidden();
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(open).toBeVisible();
});

test("starts in English even when the browser locale is Chinese", async ({ browser }) => {
  const context = await browser.newContext({ locale: "zh-CN" });
  const page = await context.newPage();
  try {
    await page.goto(baseURL);
    await expect(page.locator("html")).toHaveAttribute("lang", "en");
    await expect(page.locator("#legend-less")).toHaveText("Less");
    await expect(page.locator("#legend-more")).toHaveText("More");
    await expect(page.locator("#hero-label")).toHaveText("Tokens");
  } finally {
    await context.close();
  }
});

test("keeps an explicit language across refresh, theme, and range changes", async ({ page }) => {
  await page.goto(baseURL + "?lang=nope");
  await expect(page.locator("html")).toHaveAttribute("lang", "en");
  await expect(page.locator("#legend-less")).toHaveText("Less");

  await page.getByRole("button", { name: "中文" }).click();
  await expect(page.locator("html")).toHaveAttribute("lang", "zh-CN");
  await expect(page.locator("#legend-less")).toHaveText("更少");
  await expect(page.locator("#legend-more")).toHaveText("更多");
  await expect(page.locator("#hero-label")).toHaveText("Token");
  await expect(page).toHaveURL(/lang=zh-CN/);

  await page.getByRole("button", { name: "深色" }).click();
  await expect(page.locator("html")).toHaveAttribute("lang", "zh-CN");
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await page.getByRole("tab", { name: "7天", exact: true }).click();
  await expect(page).toHaveURL(/lang=zh-CN/);
  await expect(page).toHaveURL(/range=7d/);
  await expect(page.locator("#legend-less")).toHaveText("更少");

  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("lang", "zh-CN");
  await expect(page.locator("#legend-more")).toHaveText("更多");

  await page.getByRole("button", { name: "EN", exact: true }).click();
  await expect(page.locator("html")).toHaveAttribute("lang", "en");
  await expect(page.locator("#legend-less")).toHaveText("Less");
  await expect(page.locator("#hero-label")).toHaveText("Tokens");
  await expect(page).toHaveURL(/range=7d/);
});

test("remembers a manual language and lets the URL override it", async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem("wt-lang", "zh-CN"));
  await page.goto(baseURL);
  await expect(page.locator("html")).toHaveAttribute("lang", "zh-CN");
  // The head sets lang while profile.json can still be in flight. Check
  // the rendered language before navigating away from the first report.
  await expect(page.locator("#legend-less")).toHaveText("更少");
  await page.goto(baseURL + "?lang=en");
  await expect(page.locator("html")).toHaveAttribute("lang", "en");
  await expect(page.locator("#legend-less")).toHaveText("Less");
});

test("keeps the legend apart and inside the viewport", async ({ page }) => {
  for (const width of [375, 390, 768, 1280, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto(baseURL + "?lang=zh-CN");
    await expect(page.locator("#legend-less")).toBeVisible();
    await expect(page.locator("#legend-more")).toBeVisible();
    const less = await page.locator("#legend-less").boundingBox();
    const more = await page.locator("#legend-more").boundingBox();
    const ramp = await page.locator(".legend-ramp").boundingBox();
    expect(less.x + less.width).toBeLessThan(ramp.x - 4);
    expect(ramp.x + ramp.width).toBeLessThan(more.x - 4);
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1);
    expect(overflow).toBe(true);
    await expect(page.locator("#legend-less")).toHaveText("更少");
  }
});

async function gradualMouseMove(page, from, to, steps) {
  for (let step = 1; step <= steps; step++) {
    await page.mouse.move(from.x + (to.x - from.x) * step / steps, from.y + (to.y - from.y) * step / steps);
    await page.waitForTimeout(14);
  }
}

function formatExpectedDay(iso) {
  return new Intl.DateTimeFormat("en-US", {
    month: "short",
    day: "numeric",
    year: "numeric",
    timeZone: "UTC",
  }).format(new Date(iso + "T00:00:00Z"));
}

test("first paint controls accept a range while the profile response is pending", async ({ page }) => {
  let sendProfile;
  const pending = new Promise(resolve => { sendProfile = resolve; });
  await page.route("**/profile.json", async route => {
    await pending;
    await route.continue();
  });
  await page.goto(baseURL + "?palette=newsprint");
  const sevenDays = page.getByRole("tab", { name: "7d", exact: true });
  const month = page.getByRole("tab", { name: "30d", exact: true });
  try {
    await expect(sevenDays).toBeVisible({ timeout: 2500 });
    await expect(page.locator("#apply-github")).toBeDisabled();
    await sevenDays.click();
    await sevenDays.press("ArrowRight");
    await expect(month).toBeFocused();
    await expect(page).toHaveURL(/range=30d/);
  } finally {
    sendProfile();
  }
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods["30d"].totals.total.display);
  await expect(month).toBeFocused();
});

test("revisiting a report reuses its exact ink and stock within bounded caches", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(baseURL + "?palette=newsprint");
  const original = await waitForPhysicalPaper(page);
  const choose = async label => {
    await page.getByRole("tab", { name: label, exact: true }).click();
    return waitForPhysicalPaper(page);
  };

  const seven = await choose("7d");
  expect(seven.sheetCssHeight).toBeLessThan(original.sheetCssHeight);
  expect(seven.stockCropped).toBe(true);
  const shortStock = await page.locator("#wt-paper-resident").evaluate(canvas => [canvas.width, canvas.height]);
  expect(shortStock).toEqual(original.textureSize);
  // Firefox reports the body’s fractional layout height. The logical
  // document and the drawing buffer retain their integer dimensions.
  const clip = await page.locator("#wt-paper-stock").boundingBox();
  expect(Math.abs(clip.height - seven.sheetCssHeight)).toBeLessThan(1);
  // A user may hover over a day between visits. The tooltip never prints.
  await page.locator("#tip").evaluate(tip => {
    tip.style.left = "71.25px";
    tip.textContent = "Different transient hover";
  });
  const revisited = await choose("All");
  expect(revisited.inkReused).toBe(true);
  expect(revisited.stockReused).toBe(true);
  expect(revisited.captureMs).toBe(0);
  expect(revisited.bitmapMs).toBe(0);
  expect(revisited.textureSize).toEqual(original.textureSize);
  expect(revisited.readyRevision).toBeGreaterThan(seven.readyRevision);
  expect(revisited.inkCacheBytes).toBeLessThanOrEqual(8 * 1024 * 1024);
  expect(revisited.peakPendingPrintBytes).toBeLessThanOrEqual(48 * 1024 * 1024);
  expect(revisited.stockCacheBytes).toBeLessThanOrEqual(48 * 1024 * 1024);

  await page.evaluate(() => {
    document.querySelector("#hero-label").textContent = "Updated visual content";
    window.dispatchEvent(new Event("wt:profile-render"));
  });
  const changed = await waitForPhysicalPaper(page);
  expect(changed.documentKey).toBe(revisited.documentKey);
  expect(changed.inkReused).toBe(false);
  expect(changed.stockReused).toBe(true);
  expect(changed.captureMs).toBeGreaterThan(0);
  expect(changed.reusedCaptureRegions).toBe(1);

  await page.evaluate(() => {
    document.body.style.setProperty("--subtle", "#ff0000");
    window.dispatchEvent(new Event("wt:profile-render"));
  });
  const restyled = await waitForPhysicalPaper(page);
  expect(restyled.inkReused).toBe(false);
  expect(restyled.reusedCaptureRegions).toBe(0);
});

test("the trend leaves unknown dates in place and restores coverage after hover", async ({ page }) => {
  const series = snapshot.activity.series.find(item => item.dimension === "all" && (item.metric || "tokens") === "tokens");
  const last = snapshot.activity.dates.indexOf(snapshot.activity.to);
  series.states.fill("active");
  series.values.fill(1);
  series.states[last - 3] = "unknown";
  series.values[last - 3] = 0;
  await page.goto(baseURL + "?range=7d");
  const trend = page.locator("#trend");
  const label = page.locator("#trend-value");
  await expect(label).toHaveText("Partial");
  const path = await trend.locator(".line").getAttribute("d");
  expect(path.match(/M/g)).toHaveLength(2);
  const box = await trend.boundingBox();
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await expect(label).toContainText("Unknown");
  await page.mouse.move(box.x + box.width - 2, box.y + box.height / 2);
  await expect(label).toContainText("1 tokens");
  await page.mouse.move(0, 0);
  await expect(label).toHaveText("Partial");

  series.states.fill("unknown");
  series.values.fill(0);
  await page.reload();
  await expect(label).toHaveText("—");
  await expect(trend.locator("svg")).toHaveCount(0);
});

test("changing palette cancels a draft and keeps completed jobs tied to the approved palette", async ({ page }) => {
  await page.addInitScript(() => {
    window.__WT_LIVE_ORIGIN = "https://wheretoken.plainlist.space";
    window.__WT_LIVE_OWNER = "owner";
    sessionStorage.setItem("wt-profile-session", JSON.stringify({ token: "fixture", csrf: "fixture", login: "owner" }));
  });
  let release;
  const hold = new Promise(resolve => { release = resolve; });
  const calls = [];
  await page.route("https://wheretoken.plainlist.space/**", async route => {
    if (!route.request().url().endsWith("/publish")) return route.fulfill({ status: 404, body: "{}" });
    calls.push(route.request().postDataJSON());
    await hold;
    await route.fulfill({ json: { phase: "published", id: "fixture", palette: "magenta" } });
  });
  try {
    await page.goto(baseURL + "?palette=cobalt");
    const open = page.locator("#apply-github");
    await open.click();
    await expect(page.locator("#publish-summary")).toContainText("Cobalt");
    await page.getByRole("tab", { name: "Magenta" }).click();
    await expect(page.locator("#publish-dialog")).toBeHidden();
    expect(calls).toHaveLength(0);
    await open.click();
    await page.locator("#publish-confirm").click();
    await expect.poll(() => calls.length).toBe(1);
    await page.getByRole("tab", { name: "Cobalt" }).click();
    release();
    expect(calls).toEqual([{ palette: "magenta", confirm: true }]);
    await expect(page.locator("#publish-progress")).toHaveText("Published");
    await expect(page.locator("#palette-mode")).toHaveText("Previewing");
    await page.getByRole("tab", { name: "Magenta" }).click();
    await expect(page.locator("#palette-mode")).toHaveText("Published · Magenta");
  } finally {
    release();
  }
});

test("cold start fetches the report and palette once while translations are pending", async ({ page }) => {
  presentation = { schema_version: 1, public_palette: "cobalt" };
  let release;
  const hold = new Promise(resolve => { release = resolve; });
  await page.route("**/messages.js?*", async route => {
    await hold;
    await route.continue();
  });
  const files = () => requests.map(url => url.split("?")[0].split("/").pop());
  try {
    await page.goto(baseURL, { waitUntil: "commit" });
    await expect.poll(files).toEqual(expect.arrayContaining(["profile.js", "profile.json", "presentation.json"]));
  } finally {
    release();
  }
  await expect(page.locator("#hero-value")).toHaveText(snapshot.periods.all.totals.total.display);
  for (const file of ["profile.json", "presentation.json"]) expect(files().filter(name => name === file)).toHaveLength(1);
});

test("Newsprint overlaps worker and controller downloads without blocking the report", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "no-preference" });
  let release;
  const hold = new Promise(resolve => { release = resolve; });
  await page.route("**/paper-3d.js?*", async route => {
    await hold;
    await route.continue();
  });
  const workerRequests = () => requests.filter(url => url.includes("/paper-worker.js?"));
  try {
    await page.goto(baseURL + "?palette=newsprint", { waitUntil: "domcontentloaded" });
    await expect(page.locator("#hero-value")).toHaveText(snapshot.periods.all.totals.total.display);
    await expect.poll(workerRequests).toHaveLength(1);
  } finally {
    release();
  }
  const paper = await waitForPaperStartup(page);
  expect(workerRequests()).toHaveLength(1);
  // Route interception disables HTTP caching. The print capture and the
  // worker should use the images already downloaded by the live document.
  if (paper.snapshotReady) {
    for (const file of ["newsprint-surface.jpg", "newsprint-press.png", "newsprint-height.jpg"]) {
      expect(requests.filter(url => url.endsWith("/" + file)), file).toHaveLength(1);
    }
  }
});

test("Cobalt does not request the renderer before the owner palette arrives", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "no-preference" });
  let release;
  const hold = new Promise(resolve => { release = resolve; });
  await page.route("**/presentation.json", async route => {
    await hold;
    await route.fulfill({ json: { schema_version: 1, public_palette: "cobalt" } });
  });
  try {
    await page.goto(baseURL, { waitUntil: "domcontentloaded" });
    await expect(page.locator("#hero-value")).toHaveText(snapshot.periods.all.totals.total.display);
    await expect(page.locator("#wall .cell.active").first()).toBeVisible();
    await expect(page.locator('script[src*="paper-3d.js"]')).toHaveCount(0);
    await page.getByRole("tab", { name: "7d", exact: true }).click();
    expect(new URL(page.url()).searchParams.has("palette")).toBe(false);
    const cell = page.locator("#wall .cell.active").first();
    const original = await cell.elementHandle();
    const legend = await page.locator("#legend-less").elementHandle();
    await cell.dispatchEvent("pointerenter", { pointerType: "pen" });
    await expect(page.locator("#tip")).toBeVisible();
    release();
    await expect(page.locator("html")).toHaveAttribute("data-activity-palette", "cobalt");
    expect(await original.evaluate(node => node.isConnected)).toBe(true);
    expect(await legend.evaluate(node => node.isConnected)).toBe(true);
    await expect(page.locator("#tip")).toBeVisible();
    await expect(cell).not.toHaveClass(/newsprint/);
    await expect(page.locator(".legend-ramp i.newsprint")).toHaveCount(0);
    await expect(page.locator('script[src*="paper-3d.js"]')).toHaveCount(0);
    expect(requests.filter(url => /newsprint-|paper-(3d|worker)\.js/.test(url))).toEqual([]);
  } finally {
    release();
  }
});

test("slow owner palette cannot overwrite a newer verified presentation", async ({ page }) => {
  snapshot.provenance = { kind: "local_sanitized_snapshot", refresh_mode: "manual_publish", live_sync: false };
  const hosted = verifiedEnvelope(snapshot);
  hosted.presentation.public_palette = "magenta";
  await serveHostedProfile(page, hosted);
  let release;
  const hold = new Promise(resolve => { release = resolve; });
  await page.route("**/presentation.json", async route => {
    await hold;
    await route.fulfill({ json: { schema_version: 1, public_palette: "cobalt" } });
  });
  const palette = page.locator("html");
  const received = page.waitForResponse("**/presentation.json");
  try {
    await page.goto(baseURL, { waitUntil: "domcontentloaded" });
    await expect(page.locator("#freshness")).toContainText("hosted");
    await expect(palette).toHaveAttribute("data-activity-palette", "magenta");
  } finally {
    release();
  }
  await (await received).finished();
  await page.getByRole("tab", { name: "7d", exact: true }).click();
  await expect(palette).toHaveAttribute("data-activity-palette", "magenta");
  await expect(page.getByRole("tab", { name: "Magenta" })).toHaveAttribute("aria-selected", "true");
});

test("the embedded dashboard retires stale preflights and surfaces failures before confirmation", async ({ page }) => {
  const dist = path.join(repo, "internal", "webembed", "dist");
  const preflights = [];
  let release;
  const hold = new Promise(resolve => { release = resolve; });
  await page.route("**/*", async route => {
    const { pathname, searchParams } = new URL(route.request().url());
    if (pathname === "/themes") return route.fulfill({ path: path.join(dist, "index.html") });
    if (/^\/assets\/[\w.-]+$/.test(pathname)) return route.fulfill({ path: path.join(dist, pathname) });
    if (pathname === "/api/public-profile") return route.fulfill({ json: { public_palette: "cobalt", status: "unconfigured" } });
    if (pathname === "/api/public-profile/publish" && route.request().method() === "GET") {
      const palette = searchParams.get("palette");
      preflights.push(palette);
      if (palette === "cobalt") await hold;
      if (palette === "newsprint") return route.fulfill({ status: 500 });
      return route.fulfill({ json: { ready: true, palette, preflight_id: palette, csrf: "fixture" } });
    }
    return route.abort();
  });
  try {
    await page.goto("http://dashboard.invalid/themes");
    const publish = page.getByRole("button", { name: "Publish to my GitHub profile", exact: true });
    await expect(page.getByRole("radio", { name: "Cobalt" })).toHaveAttribute("aria-checked", "true");
    await publish.click();
    await expect.poll(() => preflights).toEqual(["cobalt"]);
    await page.getByRole("radio", { name: "Magenta" }).click();
    await publish.click();
    const details = page.locator(".public-preflight");
    await expect(details).toContainText("Selected magenta");
    const old = page.waitForResponse("**/publish?palette=cobalt");
    release();
    await (await old).finished();
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    await expect(details).toContainText("Selected magenta");
    await page.getByRole("radio", { name: "Newsprint" }).click();
    await publish.click();
    await expect(page.getByRole("alert")).toContainText("Preflight failed");
    await expect(details).toHaveCount(0);
  } finally {
    release();
  }
});
