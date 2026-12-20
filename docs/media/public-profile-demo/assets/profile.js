(function () {
  "use strict";
  const $ = (id) => document.getElementById(id);
  const LOCAL_DASHBOARD = "http://127.0.0.1:8787/";
  function t(key, vars) {
    if (window.WT_I18N && typeof window.WT_I18N.t === "function") return window.WT_I18N.t(key, vars);
    return key;
  }
  function localeTag() {
    return document.documentElement.lang === "zh-CN" ? "zh-CN" : "en";
  }
  const params = new URLSearchParams(location.search);
  const ABSOLUTE_TOKEN_CAP = 1_000_000_000;
  const HEAT_MID_POSITION = 0.25;
  const HEAT_HIGH_POSITION = 0.60;
  // Same stops, empty, future, and unknown colors as the preview SVG themes.
  // Newsprint keeps one light ink ramp in both color schemes. Its dark SVG is
  // only the GitHub-dark sheet; this page does not invert the paper.
  const WALL_PALETTE_TOKENS = JSON.parse(`{
    "palettes": {
      "cobalt": {
        "label": "Cobalt",
        "light": {
          "empty": "#EFF2F5",
          "future": "#F6F8FA",
          "unknown": "#D1D9E0",
          "stops": [[0, [0.88, 0.055, 260]], [0.25, [0.72, 0.140, 260]], [0.60, [0.54, 0.170, 260]], [1, [0.46, 0.180, 260]]]
        },
        "dark": {
          "empty": "#24292F",
          "future": "#1C2128",
          "unknown": "#444C56",
          "stops": [[0, [0.42, 0.055, 260]], [0.25, [0.56, 0.110, 260]], [0.60, [0.70, 0.130, 260]], [1, [0.82, 0.110, 260]]]
        }
      },
      "magenta": {
        "label": "Magenta",
        "light": {
          "empty": "#EFF2F5",
          "future": "#F6F8FA",
          "unknown": "#D1D9E0",
          "stops": [[0, [0.88, 0.080, 340]], [0.25, [0.72, 0.180, 340]], [0.60, [0.54, 0.180, 340]], [1, [0.46, 0.190, 340]]]
        },
        "dark": {
          "empty": "#24292F",
          "future": "#1C2128",
          "unknown": "#444C56",
          "stops": [[0, [0.42, 0.070, 340]], [0.25, [0.56, 0.130, 340]], [0.60, [0.70, 0.140, 340]], [1, [0.82, 0.120, 340]]]
        }
      },
      "newsprint": {
        "label": "Newsprint",
        "texture": true,
        "light": {
          "empty": "#E8E8E6",
          "future": "#F1F1EF",
          "unknown": "#D1D9E0",
          "stops": [[0, [0.86, 0, 0]], [0.25, [0.67, 0, 0]], [0.60, [0.43, 0, 0]], [1, [0.20, 0, 0]]]
        },
        "dark": {
          "empty": "#E6E2D8",
          "future": "#EFECE6",
          "unknown": "#D1D9E0",
          "stops": [[0, [0.86, 0, 0]], [0.25, [0.67, 0, 0]], [0.60, [0.43, 0, 0]], [1, [0.20, 0, 0]]]
        }
      }
    }
  }`);
  const WALL_PALETTES = WALL_PALETTE_TOKENS.palettes;
  const state = {
    range: params.get("range") || "all",
    tab: params.get("tab") || "agents",
    filter: params.get("filter") || "",
    metric: params.get("metric") === "requests" ? "requests" : "tokens",
    palette: null,
    published: null,
    explicit: false,
    snap: null,
    freshnessSource: "snapshot",
    publicationVerifiedAt: "",
    jobID: "",
    draft: null,
  };
  const SESSION_KEY = "wt-profile-session";
  const VERIFIED_PROFILE_KEY = "wt-verified-profile-v1";
  const MAX_VERIFIED_PROFILE_LENGTH = 2 * 1024 * 1024;
  const LIVE_PROFILE = "/api/v1/public-profile/";
  const LIVE_AUTH = "/api/v1/auth/github";
  let tipTimer = 0;
  let tipFrame = 0;
  let tipTarget = null;
  let hoverTarget = null;
  let focusTarget = null;

  function applyTheme(mode) {
    if (mode === "light" || mode === "dark") {
      document.documentElement.setAttribute("data-theme", mode);
    } else {
      document.documentElement.removeAttribute("data-theme");
      mode = "system";
    }
    try { localStorage.setItem("wt-theme", mode); } catch (_) {}
    document.querySelectorAll("[data-theme-set]").forEach((b) => {
      b.setAttribute("aria-pressed", b.getAttribute("data-theme-set") === mode ? "true" : "false");
    });
    if (state.snap) render();
  }

  function publishedPalette(pres) {
    if (!pres || typeof pres !== "object" || pres.schema_version !== 1) return "newsprint";
    return WALL_PALETTES[pres.public_palette] ? pres.public_palette : "newsprint";
  }

  function visitorPalette() {
    try {
      const saved = localStorage.getItem("wt-visitor-palette");
      return WALL_PALETTES[saved] ? saved : "";
    } catch (_) {
      return "";
    }
  }

  function bindLocalDashboard() {
    const open = $("local-dash");
    const dialog = $("local-dialog");
    const go = $("local-open");
    const cancel = $("local-cancel");
    if (!open || !dialog || open.dataset.bound === "1") return;
    open.dataset.bound = "1";
    open.addEventListener("click", () => {
      dialog.hidden = false;
      const phone = $("local-phone");
      if (phone) phone.hidden = true;
      if (go) go.setAttribute("data-local-href", LOCAL_DASHBOARD);
      if (go) go.focus();
    });
    if (cancel) cancel.addEventListener("click", () => {
      dialog.hidden = true;
      open.focus();
    });
    if (go) go.addEventListener("click", () => {
      const href = go.getAttribute("data-local-href") || LOCAL_DASHBOARD;
      if (window.matchMedia("(pointer: coarse)").matches) {
        const phone = $("local-phone");
        if (phone) {
          phone.hidden = false;
          phone.textContent = t("local.phone");
        }
        if (navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(href).catch(() => {});
        }
        return;
      }
      location.assign(href);
    });
  }

  function applyWallPalette(id, persist) {
    if (!WALL_PALETTES[id]) return;
    if (state.draft && state.draft.palette !== id) closePublish();
    state.palette = id;
    if (id !== "newsprint") {
      try { sessionStorage.removeItem("wheretoken.newsprint.creases.v1"); } catch (_) {}
    }
    document.documentElement.setAttribute("data-activity-palette", id);
    if (!persist) return;
    state.explicit = true;
    try { localStorage.setItem("wt-visitor-palette", id); } catch (_) {}
  }

  function wallPalette() {
    return WALL_PALETTES[state.palette] || WALL_PALETTES.newsprint;
  }

  function resolvedScheme() {
    const mode = document.documentElement.getAttribute("data-theme");
    if (mode === "dark" || mode === "light") return mode;
    return window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
  }

  function activeRamp(palette) {
    const scheme = resolvedScheme();
    if (palette.texture) return palette[scheme] || palette.light;
    return palette[scheme] || palette.light;
  }

  function presentationIntensity(value, level) {
    if (state.metric === "tokens") {
      return Math.sqrt(Math.min(Math.max(Number(value) || 0, 0) / ABSOLUTE_TOKEN_CAP, 1));
    }
    return level > 0 ? Math.min(level / 5, 1) : 0;
  }

  function rampColor(ramp, intensity) {
    intensity = Math.min(Math.max(intensity, 0), 1);
    let from = ramp.stops[0];
    let to = ramp.stops[ramp.stops.length - 1];
    for (let i = 1; i < ramp.stops.length; i++) {
      if (intensity <= ramp.stops[i][0]) {
        from = ramp.stops[i - 1];
        to = ramp.stops[i];
        break;
      }
    }
    const span = to[0] - from[0] || 1;
    const t = (intensity - from[0]) / span;
    return from[1].map((value, i) => value + (to[1][i] - value) * t);
  }

  function linearSRGB(l, c, h) {
    const radians = h * Math.PI / 180;
    const a = c * Math.cos(radians);
    const b = c * Math.sin(radians);
    const lRoot = l + 0.3963377774 * a + 0.2158037573 * b;
    const mRoot = l - 0.1055613458 * a - 0.0638541728 * b;
    const sRoot = l - 0.0894841775 * a - 1.291485548 * b;
    const ll = lRoot ** 3;
    const mm = mRoot ** 3;
    const ss = sRoot ** 3;
    return [
      4.0767416621 * ll - 3.3077115913 * mm + 0.2309699292 * ss,
      -1.2684380046 * ll + 2.6097574011 * mm - 0.3413193965 * ss,
      -0.0041960863 * ll - 0.7034186147 * mm + 1.707614701 * ss,
    ];
  }

  function inSRGB(l, c, h) {
    return linearSRGB(l, c, h).every((channel) => channel >= 0 && channel <= 1);
  }

  function gamutMap(color) {
    if (inSRGB(color[0], color[1], color[2])) return color;
    let low = 0;
    let high = color[1];
    for (let i = 0; i < 24; i++) {
      const mid = (low + high) / 2;
      if (inSRGB(color[0], mid, color[2])) low = mid;
      else high = mid;
    }
    return [color[0], low, color[2]];
  }

  function oklchHex(l, c, h) {
    const channel = (linear) => {
      const encoded = linear <= 0.0031308 ? 12.92 * linear : 1.055 * linear ** (1 / 2.4) - 0.055;
      return Math.round(Math.min(Math.max(encoded, 0), 1) * 255).toString(16).padStart(2, "0");
    };
    return "#" + linearSRGB(l, c, h).map(channel).join("");
  }

  function heatColor(ramp, intensity) {
    const color = gamutMap(rampColor(ramp, intensity));
    return oklchHex(color[0], color[1], color[2]);
  }

  function paintCell(node, palette, stateName, intensity) {
    const ramp = activeRamp(palette);
    if (palette.texture) {
      if (stateName === "active" && intensity > 0) {
        node.style.background = heatColor(palette.light, intensity);
        node.classList.add("newsprint");
      }
      return;
    }
    node.classList.remove("newsprint");
    let color = ramp.empty;
    if (stateName === "future") color = ramp.future;
    else if (stateName === "unknown") color = ramp.unknown;
    else if (stateName === "active" && intensity > 0) color = heatColor(ramp, intensity);
    node.style.background = color;
  }

  function periodOf(snap, id) {
    return snap.periods[id] || snap.periods.all;
  }

  function metricOf(series) {
    return series && series.metric ? series.metric : "tokens";
  }

  function validateSnapshot(snap) {
    if (!snap || typeof snap !== "object") throw new Error("snapshot must be an object");
    if (snap.schema !== "wheretoken.public-profile" || (snap.schema_version !== 1 && snap.schema_version !== 2)) {
      throw new Error("schema mismatch");
    }
    if (!/^sha256:[0-9a-f]{64}$/.test(snap.snapshot_id || "")) throw new Error("snapshot id mismatch");
    const provenance = snap.provenance || {};
    const local = provenance.kind === "local_sanitized_snapshot" && provenance.refresh_mode === "manual_publish";
    const demo = provenance.kind === "synthetic_demo" && provenance.refresh_mode === "committed_fixture";
    if ((!local && !demo) || provenance.live_sync !== false) throw new Error("provenance mismatch");
    for (const id of ["all", "today", "7d", "30d", "53w"]) {
      const period = snap.periods && snap.periods[id];
      if (!period || !period.totals || !period.totals.total || !period.range) throw new Error("period mismatch");
    }
    const activity = snap.activity || {};
    if (!Array.isArray(activity.dates) || activity.dates.length !== 371 || !Array.isArray(activity.series)) throw new Error("activity mismatch");
    for (const series of activity.series) {
      if (![series.values, series.levels, series.states].every((items) => Array.isArray(items) && items.length === activity.dates.length)) {
        throw new Error("activity series mismatch");
      }
    }
    return snap;
  }

  function writeURL() {
    const prev = new URLSearchParams(location.search);
    const q = new URLSearchParams();
    if (prev.get("paper") === "classic") q.set("paper", "classic");
    const lang = prev.get("lang");
    if (lang === "en" || lang === "zh-CN") q.set("lang", lang);
    if (state.range !== "all") q.set("range", state.range);
    if (state.tab !== "agents") q.set("tab", state.tab);
    if (state.filter) q.set("filter", state.filter);
    if (state.metric !== "tokens") q.set("metric", state.metric);
    if (state.palette && state.palette !== state.published) q.set("palette", state.palette);
    const s = q.toString();
    history.replaceState(null, "", (s ? "?" + s : location.pathname) + (location.hash || ""));
  }

  function seriesFor(snap) {
    const wantDim = state.tab === "providers" ? "vendor" : state.tab === "models" ? "model" : "agent";
    const series = snap.activity.series || [];
    if (!state.filter) {
      return series.find((s) => s.dimension === "all" && metricOf(s) === state.metric) || null;
    }
    return series.find((s) => s.dimension === wantDim && s.id === state.filter && metricOf(s) === state.metric) || null;
  }

  function coverageOf(row) {
    if (row && row.coverage && row.coverage.tokens) return row.coverage;
    const total = row && row.totals && row.totals.total ? row.totals.total : {};
    const zero = total.value == null || total.value === 0;
    const unavailable = row && row.quality === "degraded" && zero;
    return {
      tokens: unavailable ? "unavailable" : (total.status || "available"),
      requests: row && row.requests ? row.requests.status : "available",
      token_source: "unknown",
      reason: unavailable ? "local_tokens_missing" : "",
    };
  }

  function compact(n) {
    if (n == null || n < 0) return "—";
    if (n < 1000) return String(n);
    const units = [[1e12, "T"], [1e9, "B"], [1e6, "M"], [1e3, "K"]];
    for (const [div, suffix] of units) {
      if (n >= div) {
        const scaled = n / div;
        const text = scaled >= 100 ? scaled.toFixed(1) : scaled >= 10 ? scaled.toFixed(1) : scaled.toFixed(2);
        return String(text).replace(/\.0+$/, "").replace(/(\.\d*[1-9])0+$/, "$1") + suffix;
      }
    }
    return String(n);
  }

  // The wall has up to 371 accessible date labels. Share the formatter
  // across cells and replace it when the visitor switches languages.
  let dayLocale, dayFormatter;
  function formatDay(iso) {
    if (!iso) return "";
    if (!/^\d{4}-\d{2}-\d{2}$/.test(iso)) return iso;
    const d = new Date(iso + "T00:00:00Z");
    if (Number.isNaN(d.getTime())) return iso;
    const locale = localeTag();
    if (!dayFormatter || dayLocale !== locale) {
      dayFormatter = new Intl.DateTimeFormat(locale, { month: "short", day: "numeric", year: "numeric", timeZone: "UTC" });
      dayLocale = locale;
    }
    return dayFormatter.format(d);
  }

  function monthName(iso) {
    const d = new Date(iso + "T00:00:00Z");
    if (Number.isNaN(d.getTime())) return "";
    return new Intl.DateTimeFormat(localeTag(), { month: "short", timeZone: "UTC" }).format(d);
  }

  function unitLabel() {
    return state.metric === "requests" ? t("unit.requests") : t("unit.tokens");
  }

  function selectedRow(snap) {
    const p = periodOf(snap, state.range);
    const rows = state.tab === "providers" ? p.by_vendor : state.tab === "models" ? (p.by_model || []) : p.by_agent;
    return (rows || []).find((row) => row.id === state.filter) || null;
  }

  function hasMixedCoverage(snap) {
    const rows = (snap.periods && snap.periods.all && snap.periods.all.by_agent) || [];
    return rows.some((row) => coverageOf(row).token_source === "account_api") &&
      rows.some((row) => coverageOf(row).token_source !== "account_api");
  }

  function renderControls() {
    const rangeLabels = { today: t("range.today"), "7d": t("range.7d"), "30d": t("range.30d"), "53w": t("range.53w"), all: t("range.all") };
    renderSeg($("metrics"), [
      { id: "tokens", label: t("hero.tokens") },
      { id: "requests", label: t("hero.requests") },
    ], state.metric, (id) => { state.metric = id; writeURL(); render(); });
    renderSeg($("ranges"), ["today", "7d", "30d", "53w", "all"].map((id) => ({ id, label: rangeLabels[id] })), state.range, (id) => {
      state.range = id; writeURL(); render({ rangeOnly: true });
    });
    renderPaletteControl();
  }

  function renderPaletteControl() {
    renderSeg($("palettes"), Object.entries(WALL_PALETTES).map(([id, palette]) => ({ id, label: palette.label })), state.palette, (id) => {
      applyWallPalette(id, true);
      writeURL();
      render();
    });
  }

  function render({ rangeOnly = false } = {}) {
    const snap = state.snap;
    if (!snap) {
      renderControls();
      renderBreakdownTabs();
      $("hero-label").textContent = state.metric === "requests" ? t("hero.requests") : t("hero.tokens");
      return;
    }
    dismissTip();
    const p = periodOf(snap, state.range);
    const demo = snap.provenance && snap.provenance.kind === "synthetic_demo";
    const when = state.publicationVerifiedAt || snap.generated_at || snap.as_of_date || "";
    const pretty = relativeAge(when);
    const freshKey = demo ? "freshness.demo" : "freshness." + state.freshnessSource;
    const freshness = $("freshness");
    freshness.textContent = pretty ? t(freshKey, { when: pretty }) : (demo ? t("freshness.demoBare") : "");
    freshness.dataset.snapshotId = snap.snapshot_id;
    freshness.dataset.asOfDate = snap.as_of_date;
    updateOwnerChrome();
    const owner = snap.owner || {};
    const identityNode = $("identity");
    identityNode.textContent = owner.display_name || owner.github_login || "";
    const identity = identityNode.textContent;
    $("identity").hidden = !identity;
    if (snap.links && /^https:\/\//.test(snap.links.project || "")) $("github").href = snap.links.project;

    const total = state.metric === "requests" ? p.requests : p.totals.total;
    $("hero-value").textContent = total.display || "—";
    $("hero-label").textContent = state.metric === "requests" ? t("hero.requests") : t("hero.tokens");
    const heroCoverage = $("hero-coverage");
    const sources = Array.isArray(snap.source_status) ? snap.source_status : [];
    const coverageUnverified = !demo && sources.length === 0;
    const affected = sources.filter((entry) => entry && /^[a-z0-9]{1,20}$/.test(entry.source || "") &&
      entry.status !== "FRESH" && entry.status !== "CONFIRMED_ZERO");
    const coverageIssue = coverageUnverified || affected.length > 0 || hasMixedCoverage(snap) || snap.data_status !== "available";
    heroCoverage.hidden = !coverageIssue;
    const coverageText = heroCoverage.querySelector("span");
    if (coverageText) {
      coverageText.textContent = snap.data_status === "unavailable" ? t("coverage.issueUnavailable") :
        snap.data_status === "partial" ? t("coverage.issuePartial") :
        coverageUnverified ? t("coverage.issueUnverified") : t("coverage.issueVaries");
      for (const entry of affected) {
        const source = snap.periods.all.by_agent.find((row) => row.id === entry.source)?.label || entry.source;
        const day = entry.coverage_through_utc;
        if (entry.status === "AUTH_REQUIRED") {
          coverageText.textContent += " " + t("coverage.sourceAuthRequired", { source }) + ".";
        }
        coverageText.textContent += " " + (/^\d{4}-\d{2}-\d{2}$/.test(day || "")
          ? t("coverage.sourceThroughUTC", { source, day }) : t("coverage.sourceUnverified", { source })) + ".";
      }
    }
    const items = [
      [p.requests.display || "—", t("meta.requests")],
      [p.active_days.display || "—", t("meta.activeDays")],
      [p.current_streak.display || "—", t("meta.streak")],
    ];
    $("hero-meta").replaceChildren();
    items.forEach(([value, note]) => {
      const li = document.createElement("li");
      const strong = document.createElement("strong");
      strong.textContent = value;
      li.append(strong, note ? document.createTextNode(" · " + note) : document.createTextNode(""));
      $("hero-meta").append(li);
    });

    $("status").hidden = snap.data_status !== "unavailable";
    if (snap.data_status === "unavailable") {
      $("status").textContent = t("status.empty");
    }

    renderControls();
    $("range-readout").textContent = t("range.readout", { n: p.active_days.display || "—" });

    const ser = seriesFor(snap);
    const row = selectedRow(snap);
    $("series-heading").textContent = row ? row.label : t("series.all");
    applyWallColors();
    // Date ranges change the trend and breakdown. The full-year buttons
    // keep their series, labels and listeners. Empty-state text can depend
    // on a row specific to the selected period.
    if (!rangeOnly || !ser) renderWall(snap, ser, row);
    renderTrend(snap, ser);
    renderBreakdown(snap, p);
    renderCoverage(snap);
    // A rerender invalidates the resident optical print. Native HTML stays
    // readable until the same whole-document DOM has been recaptured.
    document.documentElement.dataset.profileSnapshot = snap.snapshot_id;
    window.dispatchEvent(new Event("wt:profile-render"));
  }

  function renderSeg(root, items, selected, onPick) {
    const restoreFocus = root.contains(document.activeElement);
    root.replaceChildren();
    items.forEach((item, index) => {
      const b = document.createElement("button");
      b.type = "button";
      b.textContent = item.label;
      b.setAttribute("role", "tab");
      b.setAttribute("aria-selected", selected === item.id ? "true" : "false");
      b.tabIndex = (selected === item.id || (selected == null && index === 0)) ? 0 : -1;
      b.addEventListener("click", () => onPick(item.id));
      b.addEventListener("keydown", (event) => {
        let next = index;
        if (event.key === "ArrowRight" || event.key === "ArrowDown") next = (index + 1) % items.length;
        else if (event.key === "ArrowLeft" || event.key === "ArrowUp") next = (index - 1 + items.length) % items.length;
        else if (event.key === "Home") next = 0;
        else if (event.key === "End") next = items.length - 1;
        else return;
        event.preventDefault();
        onPick(items[next].id);
        requestAnimationFrame(() => root.querySelectorAll('[role="tab"]')[next]?.focus());
      });
      root.append(b);
    });
    if (restoreFocus) root.querySelector('[aria-selected="true"]')?.focus({ preventScroll: true });
  }

  function applyWallColors() {
    const palette = wallPalette();
    const style = document.documentElement.style;
    if (palette.texture) {
      style.removeProperty("--empty");
      style.removeProperty("--surface-2");
    } else {
      const ramp = activeRamp(palette);
      style.setProperty("--empty", ramp.empty);
      style.setProperty("--surface-2", ramp.future);
    }
  }

  // The fallback wall already uses the Newsprint ramp. When an owner
  // palette arrives late, keep the user's hovered/focused cell and legend.
  function finishOwnerPalette() {
    renderPaletteControl();
    applyWallColors();
    const ser = seriesFor(state.snap);
    const palette = wallPalette();
    if (ser && !palette.texture) {
      const cells = $("wall").children;
      let next = 0;
      state.snap.activity.dates.forEach((date, i) => {
        if (date > state.snap.activity.to) return;
        paintCell(cells[next++], palette, ser.states[i], presentationIntensity(ser.values[i] || 0, ser.levels[i] || 0));
      });
      paintLegend($("legend").querySelector(".legend-ramp"), palette);
    }
    if (tipTarget) placeTip(tipTarget, $("tip"));
    window.dispatchEvent(new Event("wt:profile-render"));
  }

  function renderWall(snap, ser, row) {
    const wall = $("wall");
    const empty = $("wall-empty");
    const dates = snap.activity.dates || [];
    const palette = wallPalette();
    wall.replaceChildren();
    $("months").replaceChildren();
    $("weekdays").replaceChildren();
    $("legend").replaceChildren();
    if (!ser) {
      empty.hidden = false;
      empty.replaceChildren();
      const title = document.createElement("p");
      const emptyKey = state.metric === "requests" ? (row ? "empty.requestFor" : "empty.request") : (row ? "empty.tokenFor" : "empty.token");
      title.textContent = t(emptyKey, row ? { label: row.label } : undefined);
      empty.append(title);
      if (state.metric === "tokens") {
        const alt = (snap.activity.series || []).find((s) => s.dimension === (state.filter ? (state.tab === "providers" ? "vendor" : "agent") : "all") && s.id === (state.filter || "all") && metricOf(s) === "requests");
        if (alt) {
          const b = document.createElement("button");
          b.type = "button";
          b.textContent = t("empty.viewRequests");
          b.addEventListener("click", () => { state.metric = "requests"; writeURL(); render(); });
          empty.append(b);
        }
      }
      return;
    }
    empty.hidden = true;

    const weekdays = document.createElement("span");
    weekdays.style.height = "18px";
    $("weekdays").append(weekdays);
    ["weekday.mon", "", "weekday.wed", "", "weekday.fri", "", ""].forEach((key) => {
      const s = document.createElement("span");
      s.textContent = key ? t(key) : "";
      $("weekdays").append(s);
    });

    let lastMonth = "";
    for (let col = 0; col < 53; col++) {
      const date = dates[col * 7];
      const label = document.createElement("span");
      if (date) {
        const m = date.slice(0, 7);
        if (m !== lastMonth) {
          label.textContent = monthName(date);
          lastMonth = m;
        }
      }
      $("months").append(label);
    }
    updateMonthLabelVisibility();

    let peak = -1;
    let peakIdx = -1;
    dates.forEach((_, i) => {
      if ((ser.states[i] || "") === "active" && ser.values[i] > peak) {
        peak = ser.values[i];
        peakIdx = i;
      }
    });

    dates.forEach((date, i) => {
      // The schema includes the rest of this week; those days are not rendered.
      if (date > snap.activity.to) return;
      const st = (ser.states[i]) || "empty";
      const val = ser.values[i] || 0;
      const lv = ser.levels[i] || 0;
      const cell = document.createElement("button");
      cell.type = "button";
      cell.className = "cell " + st + (i === peakIdx ? " peak" : "");
      paintCell(cell, palette, st, presentationIntensity(val, lv));
      cell.dataset.date = date;
      cell.setAttribute("aria-describedby", "tip");
      cell.setAttribute("aria-label", formatDay(date) + ", " + tipValue(val, st) + (state.filter && ser.label ? ", " + ser.label : ""));
      const show = (e) => showTip(e, date, val, st, ser);
      const enter = (e) => { hoverTarget = cell; show(e); };
      const leave = () => {
        if (hoverTarget === cell) hoverTarget = null;
        scheduleTipHide(cell);
      };
      cell.addEventListener("focus", (e) => { focusTarget = cell; show(e); });
      cell.addEventListener("pointerenter", enter);
      cell.addEventListener("mouseenter", enter);
      cell.addEventListener("blur", () => {
        if (focusTarget === cell) focusTarget = null;
        scheduleTipHide(cell);
      });
      cell.addEventListener("pointerleave", leave);
      cell.addEventListener("mouseleave", leave);
      wall.append(cell);
    });
    if (!wall.dataset.positioned) {
      wall.dataset.positioned = "true";
      requestAnimationFrame(() => {
        const scroller = $("heat-scroll");
        scroller.scrollLeft = scroller.scrollWidth;
      });
    }

    const legend = $("legend");
    legend.setAttribute("aria-label", t("legend.aria"));
    const less = document.createElement("span");
    less.className = "legend-label";
    less.id = "legend-less";
    less.textContent = t("legend.less");
    const ramp = document.createElement("span");
    ramp.className = "legend-ramp";
    ramp.setAttribute("aria-hidden", "true");
    paintLegend(ramp, palette);
    const more = document.createElement("span");
    more.className = "legend-label";
    more.id = "legend-more";
    more.textContent = t("legend.more");
    legend.append(less, ramp, more);
  }

  function paintLegend(ramp, palette) {
    const legendRamp = palette.texture ? palette.light : activeRamp(palette);
    const legendSteps = [null, 0, HEAT_MID_POSITION, HEAT_HIGH_POSITION, 1];
    legendSteps.forEach((intensity, index) => {
      const i = ramp.children[index] || document.createElement("i");
      i.className = palette.texture ? "newsprint" : "";
      if (intensity == null) {
        if (!palette.texture) i.style.background = legendRamp.empty;
      } else {
        i.style.background = heatColor(legendRamp, intensity);
      }
      if (!i.parentNode) ramp.append(i);
    });
  }

  function updateMonthLabelVisibility() {
    const scroller = $("heat-scroll");
    const bounds = scroller.getBoundingClientRect();
    $("months").querySelectorAll("span").forEach((label) => {
      const rect = label.getBoundingClientRect();
      const fullyVisible = rect.left >= bounds.left && rect.right <= bounds.right;
      label.style.visibility = label.textContent && fullyVisible ? "" : "hidden";
    });
  }

  function renderTrend(snap, ser) {
    const host = $("trend");
    const label = $("trend-value");
    host.replaceChildren();
    if (!ser) {
      label.textContent = "";
      return;
    }
    const dates = snap.activity.dates || [];
    let end = dates.findIndex((date) => date > snap.activity.to);
    if (end < 0) end = dates.length;
    const windowDays = { today: 1, "7d": 7, "30d": 30, "53w": 371, all: 371 }[state.range] || 30;
    const start = Math.max(0, end - windowDays);
    const trendLabels = { today: t("trend.today"), "7d": t("trend.7d"), "30d": t("trend.30d"), "53w": t("trend.53w"), all: t("trend.all") };
    $("trend-label").textContent = trendLabels[state.range];
    host.setAttribute("aria-label", trendLabels[state.range]);
    // Each point keeps its calendar slot. Unknown days break the line and
    // never contribute to a sum, even when hovering or leaving the chart.
    const pts = dates.slice(start, end).map((date, offset) => {
      const i = start + offset;
      const known = ser.states[i] === "active" || ser.states[i] === "empty";
      return { date, value: known && Number.isFinite(ser.values[i]) ? ser.values[i] : null };
    });
    const measured = pts.filter(p => p.value !== null);
    if (!measured.length) {
      label.textContent = "—";
      return;
    }
    const max = Math.max(1, ...measured.map(p => p.value));
    const sum = measured.reduce((n, p) => n + p.value, 0);
    const summary = measured.length < pts.length ? t("coverage.partial") : compact(sum) + " " + unitLabel();
    label.textContent = summary;
    const w = 1000;
    const h = 72;
    const ns = "http://www.w3.org/2000/svg";
    const svg = document.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", "0 0 " + w + " " + h);
    svg.setAttribute("preserveAspectRatio", "none");
    const pad = 4;
    const xy = pts.map((p, i) => {
      const x = pts.length === 1 ? w / 2 : pad + (i * (w - pad * 2)) / (pts.length - 1);
      const y = p.value === null ? null : h - pad - (p.value / max) * (h - pad * 2);
      return { x, y, ...p };
    });
    const d = xy.map((p, i) => {
      if (p.y === null) return "";
      const point = p.x.toFixed(1) + " " + p.y.toFixed(1);
      if (i && xy[i - 1].y !== null) return "L" + point;
      // A zero-length segment with round caps shows isolated measurements.
      return "M" + point + "l0 0";
    }).join(" ");
    const line = document.createElementNS(ns, "path");
    line.setAttribute("class", "line");
    line.setAttribute("d", d);
    line.setAttribute("stroke-linecap", "round");
    svg.append(line);
    const dot = document.createElementNS(ns, "circle");
    dot.setAttribute("class", "dot");
    dot.setAttribute("r", "4");
    dot.setAttribute("visibility", "hidden");
    svg.append(dot);
    svg.addEventListener("mousemove", (ev) => {
      const r = svg.getBoundingClientRect();
      const x = ((ev.clientX - r.left) / r.width) * w;
      const fraction = Math.max(0, Math.min(1, (x - pad) / (w - 2 * pad)));
      const p = xy[Math.round(fraction * (xy.length - 1))];
      if (p.y === null) {
        dot.setAttribute("visibility", "hidden");
        label.textContent = formatDay(p.date) + " · " + t("tip.unknown");
        return;
      }
      dot.setAttribute("cx", p.x);
      dot.setAttribute("cy", p.y);
      dot.setAttribute("visibility", "visible");
      label.textContent = formatDay(p.date) + " · " + compact(p.value) + " " + unitLabel();
    });
    svg.addEventListener("mouseleave", () => {
      dot.setAttribute("visibility", "hidden");
      label.textContent = summary;
    });
    host.append(svg);
  }

  function renderBreakdownTabs(period) {
    const tabs = [{ id: "agents", label: t("tab.agents") }, { id: "providers", label: t("tab.providers") }];
    if (period?.by_model?.length) tabs.push({ id: "models", label: t("tab.models") });
    if (period && state.tab === "models" && tabs.length < 3) state.tab = "agents";
    renderSeg($("tabs"), tabs, state.tab, (id) => { state.tab = id; state.filter = ""; writeURL(); render(); });
  }

  function renderBreakdown(snap, p) {
    renderBreakdownTabs(p);
    const rows = state.tab === "providers" ? p.by_vendor : state.tab === "models" ? (p.by_model || []) : p.by_agent;
    $("rows").replaceChildren();
    const max = Math.max(1, ...(rows || []).map((row) => {
      const cov = coverageOf(row);
      if (cov.tokens === "unavailable") return 0;
      return row.totals.total.value || 0;
    }));
    (rows || []).forEach((row, idx) => {
      const cov = coverageOf(row);
      const b = document.createElement("button");
      b.type = "button";
      b.className = "rank-row";
      b.setAttribute("aria-pressed", state.filter === row.id ? "true" : "false");
      const n = document.createElement("span");
      n.className = "rank-n";
      n.textContent = String(idx + 1);
      const body = document.createElement("span");
      const top = document.createElement("span");
      top.className = "rank-top";
      const name = document.createElement("span");
      name.className = "rank-name";
      name.textContent = row.label;
      const value = document.createElement("span");
      value.className = "rank-value";
      value.textContent = cov.tokens === "unavailable" ? "—" : row.totals.total.display;
      top.append(name, value);
      const bar = document.createElement("span");
      bar.className = "rank-bar";
      const fill = document.createElement("i");
      const pct = cov.tokens === "unavailable" ? 0 : Math.max(0, (row.totals.total.value || 0) / max * 100);
      fill.style.width = pct + "%";
      bar.append(fill);
      const meta = document.createElement("span");
      meta.className = "rank-meta";
      const req = compact(row.requests && row.requests.value);
      if (cov.tokens === "unavailable") {
        meta.textContent = t("rank.requests", { n: req });
      } else {
        meta.textContent = t("rank.share", { share: row.share || "—", n: req });
      }
      body.append(top, bar, meta);
      const noteText = coverageNote(cov, snap.as_of_date);
      if (noteText) {
        const note = document.createElement("span");
        note.className = "rank-note";
        note.dataset.freshness = agentFreshness(cov, snap.as_of_date);
        note.textContent = noteText;
        body.append(note);
      }
      b.append(n, body);
      b.addEventListener("click", () => {
        state.filter = state.filter === row.id ? "" : row.id;
        writeURL();
        render();
      });
      $("rows").append(b);
    });
  }

  function renderCoverage(snap) {
    const host = $("coverage-table");
    host.replaceChildren();
    const table = document.createElement("table");
    table.className = "coverage-table";
    const head = document.createElement("tr");
    [t("coverage.col.source"), t("coverage.col.tokens"), t("coverage.col.requests"), t("coverage.col.notes")].forEach((label) => {
      const th = document.createElement("th");
      th.textContent = label;
      head.append(th);
    });
    table.append(head);
    (snap.periods.all.by_agent || []).forEach((row) => {
      const cov = coverageOf(row);
      const tr = document.createElement("tr");
      const tokenState = cov.tokens === "available" ? "available" : cov.tokens === "partial" ? "partial" : "missing";
      const requestState = cov.requests === "available" ? "available" : "missing";
      const kind = agentFreshness(cov, snap.as_of_date);
      const note = coverageNote(cov, snap.as_of_date);
      const word = t("agent." + kind);
      const notes = kind === "fresh" ? (note ? word + " · " + note : word) : (note || word);
      const cells = [
        row.label,
        t("coverage." + tokenState),
        t("coverage." + requestState),
        notes,
      ];
      const states = ["", tokenState, requestState, ""];
      cells.forEach((text, i) => {
        const td = document.createElement("td");
        td.textContent = text;
        if (i === 1 || i === 2) td.className = states[i] === "missing" ? "miss" : "ok";
        tr.append(td);
      });
      table.append(tr);
    });
    host.append(table);
  }

  function agentFreshness(cov, asOf) {
    if (!cov || cov.tokens === "unavailable") return "unavailable";
    const win = cov.token_window;
    // A reused account observation keeps the label "account usage" and a
    // window that ends before the snapshot date. A fresh account pull uses
    // "53w account usage" through the snapshot date. The snapshot date is
    // not this observation's date.
    if (cov.token_source === "account_api" && win && win.label === "account usage" && win.to && asOf && win.to < asOf) return "retained";
    if (cov.tokens === "partial") return "partial";
    if (cov.tokens === "available") return "fresh";
    return "unavailable";
  }

  function reasonText(cov) {
    switch (cov.reason) {
      case "account_api_skipped": return t("coverage.accountSkipped");
      case "auth_missing": return t("coverage.authMissing");
      case "api_failed": return t("coverage.apiFailed");
      case "local_tokens_missing": return t("coverage.ledgerMissing");
      default:
        if (cov.token_source === "account_api" && cov.token_window) {
          const from = cov.token_window.from ? formatDay(cov.token_window.from) : t("coverage.startUnavailable");
          return from + " – " + formatDay(cov.token_window.to);
        }
        if (cov.token_source === "account_api") return t("coverage.account");
        return "";
    }
  }

  function coverageNote(cov, asOf) {
    const kind = agentFreshness(cov, asOf);
    if (kind === "retained" && cov.token_window) {
      const from = cov.token_window.from ? formatDay(cov.token_window.from) : t("coverage.startUnavailable");
      return t("agent.retained", { from: from, to: formatDay(cov.token_window.to) });
    }
    const detail = reasonText(cov);
    if (kind === "partial") return detail ? t("agent.partial") + " · " + detail : t("agent.partial");
    if (kind === "unavailable") return detail || t("agent.unavailable");
    return detail;
  }

  function tipValue(val, st) {
    if (st === "future") return t("tip.future");
    if (st === "unknown") return t("tip.unknown");
    return compact(val) + " " + unitLabel();
  }

  function showTip(ev, date, val, st, ser) {
    const tip = $("tip");
    const target = ev.currentTarget;
    clearTimeout(tipTimer);
    cancelAnimationFrame(tipFrame);
    tipTarget = target;
    tip.hidden = false;
    tip.replaceChildren();
    const title = document.createElement("b");
    title.textContent = formatDay(date);
    const body = document.createElement("div");
    body.textContent = tipValue(val, st);
    const src = document.createElement("div");
    src.className = "muted";
    src.textContent = state.filter && ser && ser.label ? ser.label : "";
    tip.append(title, body);
    if (src.textContent) tip.append(src);
    tip.classList.add("is-on");
    placeTip(target, tip);
    tipFrame = requestAnimationFrame(() => {
      if (tipTarget !== target || !target.isConnected) return;
      placeTip(target, tip);
    });
  }

  function placeTip(target, tip) {
    const r = target.getBoundingClientRect();
    const tw = tip.offsetWidth || 180;
    const th = tip.offsetHeight || 64;
    const margin = 8;
    let left = r.left + r.width / 2 - tw / 2;
    let top = r.top - th - 8;
    if (top < margin) top = r.bottom + 8;
    const maxLeft = Math.max(margin, window.innerWidth - tw - margin);
    const maxTop = Math.max(margin, window.innerHeight - th - margin);
    left = Math.min(Math.max(left, margin), maxLeft);
    top = Math.min(Math.max(top, margin), maxTop);
    tip.style.left = left + "px";
    tip.style.top = top + "px";
  }

  function scheduleTipHide(target) {
    if (tipTarget !== target || hoverTarget === target || focusTarget === target) return;
    clearTimeout(tipTimer);
    tipTimer = setTimeout(() => {
      if (tipTarget !== target || hoverTarget === target || focusTarget === target) return;
      dismissTip();
    }, 160);
  }

  function dismissTip() {
    const tip = $("tip");
    clearTimeout(tipTimer);
    cancelAnimationFrame(tipFrame);
    tipTimer = 0;
    tipFrame = 0;
    tipTarget = null;
    hoverTarget = null;
    focusTarget = null;
    tip.classList.remove("is-on");
    tip.hidden = true;
  }

  $("coverage-chip").addEventListener("click", () => {
    const box = $("coverage");
    box.open = true;
    box.scrollIntoView({ block: "nearest" });
  });
  document.querySelectorAll("[data-theme-set]").forEach((b) => {
    b.addEventListener("click", () => applyTheme(b.getAttribute("data-theme-set")));
  });
  bindLocalDashboard();
  bindApply();
  document.querySelectorAll("[data-lang-set]").forEach((b) => {
    b.addEventListener("click", () => {
      if (window.WT_I18N) window.WT_I18N.setLang(b.getAttribute("data-lang-set"), true);
    });
  });
  window.__WT_RERENDER = function () {
    if (window.WT_I18N) window.WT_I18N.applyStatic();
    render();
  };
  $("heat-scroll").addEventListener("scroll", () => { dismissTip(); updateMonthLabelVisibility(); }, { passive: true });
  window.addEventListener("resize", () => { dismissTip(); updateMonthLabelVisibility(); }, { passive: true });
  window.addEventListener("scroll", dismissTip, { passive: true, capture: true });
  document.documentElement.dataset.paper = params.get("paper") === "classic" ? "classic" : "press";
  const urlPalette = params.get("palette");
  if (WALL_PALETTES[urlPalette]) {
    state.palette = urlPalette;
    state.explicit = true;
  } else {
    const saved = visitorPalette();
    if (saved) {
      state.palette = saved;
      state.explicit = true;
    }
  }
  // Do not start a speculative newspaper download for an unknown owner.
  if (state.explicit) applyWallPalette(state.palette, false);
  try { applyTheme(localStorage.getItem("wt-theme") || "system"); } catch (_) { applyTheme("system"); }
  render();
  window.matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => {
    if (!document.documentElement.getAttribute("data-theme") && state.snap) render();
  });

  function relativeAge(iso) {
    if (!iso) return "";
    const at = Date.parse(iso);
    if (Number.isNaN(at)) return "";
    const deltaSec = Math.round((at - Date.now()) / 1000);
    const abs = Math.abs(deltaSec);
    if (abs >= 14 * 86400) return formatDay(String(iso).slice(0, 10));
    const rtf = new Intl.RelativeTimeFormat(localeTag(), { numeric: "auto" });
    if (abs < 45) return rtf.format(deltaSec, "second");
    if (abs < 3600) return rtf.format(Math.round(deltaSec / 60), "minute");
    if (abs < 36 * 3600) return rtf.format(Math.round(deltaSec / 3600), "hour");
    return rtf.format(Math.round(deltaSec / 86400), "day");
  }

  function liveOrigin() {
    const hooked = window.__WT_LIVE_ORIGIN;
    if (typeof hooked === "string" && /^https:\/\/[A-Za-z0-9.-]+(?::\d+)?$/.test(hooked)) return hooked.replace(/\/$/, "");
    if (location.hostname === "rainhuang0220.github.io") return "https://wheretoken.plainlist.space";
    return "";
  }

  function liveOwner(snap) {
    const hooked = window.__WT_LIVE_OWNER;
    if (typeof hooked === "string" && /^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$/.test(hooked)) return hooked;
    const login = snap && snap.owner && snap.owner.github_login;
    if (typeof login === "string" && login) return login;
    if (location.hostname === "rainhuang0220.github.io" && location.pathname.indexOf("/profile-demo/") < 0 && location.pathname.indexOf("/profile") >= 0) {
      return "rainhuang0220";
    }
    return "";
  }

  function readSession() {
    try {
      const raw = sessionStorage.getItem(SESSION_KEY);
      if (!raw) return null;
      const sess = JSON.parse(raw);
      if (!sess || typeof sess.token !== "string" || typeof sess.csrf !== "string" || typeof sess.login !== "string") return null;
      if (sess.expires_at && Date.parse(sess.expires_at) < Date.now()) return null;
      return sess;
    } catch (_) {
      return null;
    }
  }

  function writeSession(sess) {
    sessionStorage.setItem(SESSION_KEY, JSON.stringify({
      token: sess.token,
      csrf: sess.csrf,
      login: sess.login,
      expires_at: sess.expires_at || "",
    }));
  }

  function unsafeSnapshot(snap) {
    let raw = "";
    try { raw = JSON.stringify(snap); } catch (_) { return true; }
    const low = raw.toLowerCase();
    return low.indexOf("/users/") >= 0 || low.indexOf("/home/") >= 0 || low.indexOf("access_token") >= 0 ||
      low.indexOf("device_token") >= 0 || low.indexOf("begin rsa") >= 0 || Boolean(snap.privacy && snap.privacy.raw_events);
  }

  function hostedNewer(fallback, envelope, owner) {
    if (!envelope || envelope.schema !== "wheretoken.public-profile-live" || envelope.schema_version !== 1) return false;
    const fresh = envelope.freshness || {};
    if (fresh.mode !== "near_real_time" || fresh.source !== "hosted" || !Number.isFinite(Date.parse(fresh.updated_at))) return false;
    if (!envelope.owner || envelope.owner.github_login !== owner) return false;
    const snap = envelope.snapshot;
    if (!snap || snap.provenance?.kind !== "local_sanitized_snapshot") return false;
    if (snap.owner?.github_login && snap.owner.github_login !== owner) return false;

    // The verified wall must describe the exact projection. A pending upload
    // may be newer than the README while its predecessor stays verified.
    const wall = envelope.wall || {};
    const total = snap.periods?.all?.totals?.total?.value;
    if (wall.phase !== "verified" || wall.verified_snapshot_id !== snap.snapshot_id ||
        envelope.data_revision !== snap.snapshot_id || wall.verified_as_of_date !== snap.as_of_date ||
        !Number.isFinite(Date.parse(wall.verified_at)) || !Number.isSafeInteger(total) || wall.verified_total !== total) return false;
    if (!/^\d{4}-\d{2}-\d{2}$/.test(snap.as_of_date) || !Number.isFinite(Date.parse(snap.generated_at))) return false;

    // Hosted updated_at can advance on a re-upload of old data. Compare the
    // actual snapshot dates and cumulative totals, then break same-day ties
    // by the generation time when the data revision has changed.
    if (snap.as_of_date < fallback.as_of_date) return false;
    const generated = Date.parse(snap.generated_at);
    const previous = Date.parse(fallback.generated_at);
    if (Number.isFinite(previous) && generated < previous) return false;
    const ahead = Date.now() + 36 * 60 * 60 * 1000;
    if (generated > ahead || Date.parse(wall.verified_at) > ahead) return false;
    if (snap.as_of_date > new Date(ahead).toISOString().slice(0, 10)) return false;
    const staticTotal = fallback.periods.all.totals.total.value;
    if (Number.isSafeInteger(staticTotal) && total < staticTotal) return false;
    if (snap.as_of_date === fallback.as_of_date && snap.snapshot_id !== fallback.snapshot_id &&
        generated < previous) return false;
    return true;
  }

  // The tab retains one verified public profile across reloads.
  function saveVerifiedProfile(origin, owner, envelope) {
    try {
      const { schema, schema_version, data_revision, snapshot } = envelope;
      const { mode, source, updated_at } = envelope.freshness;
      const { phase, verified_at, verified_snapshot_id, verified_as_of_date, verified_total } = envelope.wall;
      const raw = JSON.stringify({ origin, envelope: {
        schema, schema_version, data_revision, snapshot,
        owner: { github_login: owner },
        freshness: { mode, source, updated_at },
        presentation: { schema_version: 1, public_palette: publishedPalette(envelope.presentation) },
        wall: { phase, verified_at, verified_snapshot_id, verified_as_of_date, verified_total },
      } });
      if (raw.length <= MAX_VERIFIED_PROFILE_LENGTH) sessionStorage.setItem(VERIFIED_PROFILE_KEY, raw);
    } catch (_) {}
  }

  function readVerifiedProfile(fallback, origin, owner) {
    try {
      const raw = sessionStorage.getItem(VERIFIED_PROFILE_KEY);
      if (!raw || raw.length > MAX_VERIFIED_PROFILE_LENGTH) return null;
      const saved = JSON.parse(raw);
      const envelope = saved.envelope;
      if (saved.origin !== origin || !hostedNewer(fallback, envelope, owner) ||
          envelope.snapshot.snapshot_id === fallback.snapshot_id || unsafeSnapshot(envelope.snapshot)) return null;
      validateSnapshot(envelope.snapshot);
      return envelope;
    } catch (_) {
      return null;
    }
  }

  function applyVerifiedProfile(envelope, source) {
    state.snap = envelope.snapshot;
    state.publicationVerifiedAt = envelope.wall.verified_at;
    state.freshnessSource = source;
    state.published = publishedPalette(envelope.presentation);
    if (!state.explicit) applyWallPalette(state.published, false);
  }

  function profileDemo() {
    return location.pathname.indexOf("/profile-demo/") >= 0;
  }

  function updateOwnerChrome() {
    const mode = $("palette-mode");
    const button = $("apply-github");
    if (!mode || !button) return;
    if (!state.published && !state.explicit) {
      mode.textContent = "";
      button.hidden = true;
      return;
    }
    const owner = liveOwner(state.snap);
    const session = readSession();
    const label = (WALL_PALETTES[state.published] || WALL_PALETTES.newsprint).label;
    if (profileDemo() || !liveOrigin() || !owner) {
      button.hidden = true;
      mode.textContent = t("publish.previewOnly");
      return;
    }
    if (session && session.login !== owner) {
      button.hidden = true;
      mode.textContent = t("publish.previewOnly");
      return;
    }
    button.hidden = false;
    if (session && session.login === owner) {
      button.textContent = t("publish.publish");
      mode.textContent = state.palette === state.published ? t("publish.modePublished", { label: label }) : t("publish.modePreview");
      return;
    }
    button.textContent = t("publish.signIn");
    mode.textContent = t("publish.modePreview");
  }

  function openPublish() {
    if (!state.snap || !state.palette) return;
    const dialog = $("publish-dialog");
    if (!dialog) return;
    const to = (WALL_PALETTES[state.palette] || WALL_PALETTES.newsprint).label;
    const owner = liveOwner(state.snap);
    state.draft = { owner, palette: state.palette };
    state.jobID = "";
    $("publish-title").textContent = t("publish.title");
    $("publish-summary").textContent = owner ? t("publish.summary", { palette: to, owner: owner }) : t("publish.summaryGeneric", { palette: to });
    $("publish-target").textContent = owner ? "https://github.com/" + owner : "";
    $("publish-progress").textContent = t("publish.pending");
    $("publish-confirm").textContent = t("publish.confirm");
    $("publish-cancel").textContent = t("publish.cancel");
    $("publish-confirm").hidden = false;
    $("publish-confirm").disabled = false;
    $("publish-retry").hidden = true;
    dialog.hidden = false;
  }

  function closePublish() {
    state.draft = null;
    const dialog = $("publish-dialog");
    if (dialog) dialog.hidden = true;
  }

  function showJob(job) {
    state.jobID = job && job.id || state.jobID;
    const progress = $("publish-progress");
    const phase = job && job.phase;
    if (phase === "published" || phase === "already_published") {
      progress.textContent = t("publish.done");
      if (WALL_PALETTES[job.palette]) state.published = job.palette;
      $("publish-confirm").hidden = true;
      $("publish-retry").hidden = true;
      updateOwnerChrome();
      return;
    }
    if (phase === "failed") {
      progress.textContent = t("publish.failed");
      $("publish-confirm").disabled = false;
      return;
    }
    if (phase === "partial_failure" || phase === "conflict") {
      progress.textContent = t("publish.incomplete") + (job.retry_readme ? " " + t("publish.retryHint") : "");
      $("publish-confirm").hidden = true;
      $("publish-retry").hidden = !job.retry_readme;
      return;
    }
    progress.textContent = t("publish.working");
  }

  function authHeaders() {
    const session = readSession();
    return {
      "Content-Type": "application/json",
      "Authorization": "Bearer " + (session ? session.token : ""),
      "X-CSRF-Token": session ? session.csrf : "",
    };
  }

  function pollJob(owner, id, left) {
    if (!id || left <= 0) return Promise.resolve();
    return fetch(liveOrigin() + LIVE_PROFILE + encodeURIComponent(owner) + "/jobs/" + encodeURIComponent(id), {
      headers: authHeaders(),
    }).then((r) => r.ok ? r.json() : Promise.reject(new Error("job"))).then((job) => {
      showJob(job);
      if (job.phase === "published" || job.phase === "already_published" || job.phase === "failed" || job.phase === "partial_failure" || job.phase === "conflict") {
        return job;
      }
      return new Promise((resolve) => setTimeout(resolve, 400)).then(() => pollJob(owner, id, left - 1));
    });
  }

  function confirmPublish() {
    const session = readSession();
    const owner = liveOwner(state.snap);
    const draft = state.draft;
    if (!draft || !session || session.login !== owner || draft.owner !== owner || draft.palette !== state.palette) return;
    $("apply-github").disabled = true;
    $("publish-progress").textContent = t("publish.working");
    $("publish-confirm").disabled = true;
    fetch(liveOrigin() + LIVE_PROFILE + encodeURIComponent(owner) + "/publish", {
      method: "POST",
      headers: authHeaders(),
      body: JSON.stringify({ palette: draft.palette, confirm: true }),
    }).then((r) => r.json().then((job) => ({ ok: r.ok, job }))).then(({ job }) => {
      showJob(job);
      if (job && job.id && job.phase !== "published" && job.phase !== "already_published" && job.phase !== "failed" && job.phase !== "partial_failure" && job.phase !== "conflict") {
        return pollJob(owner, job.id, 8);
      }
      return job;
    }).catch(() => {
      $("publish-progress").textContent = t("publish.failed");
      $("publish-confirm").disabled = false;
    }).finally(() => { $("apply-github").disabled = false; });
  }

  function retryPublish() {
    const owner = liveOwner(state.snap);
    if (!state.jobID || !readSession()) return;
    $("publish-progress").textContent = t("publish.retrying");
    fetch(liveOrigin() + LIVE_PROFILE + encodeURIComponent(owner) + "/jobs/" + encodeURIComponent(state.jobID) + "/retry", {
      method: "POST",
      headers: authHeaders(),
      body: JSON.stringify({ confirm: true }),
    }).then((r) => r.json()).then((job) => showJob(job)).catch(() => {
      $("publish-progress").textContent = t("publish.failed");
    });
  }

  function bindApply() {
    const button = $("apply-github");
    if (!button || button.dataset.bound === "1") return;
    button.dataset.bound = "1";
    button.addEventListener("click", () => {
      const owner = liveOwner(state.snap);
      const session = readSession();
      if (!session || session.login !== owner) {
        const back = location.origin + location.pathname;
        location.assign(liveOrigin() + LIVE_AUTH + "?return_to=" + encodeURIComponent(back));
        return;
      }
      openPublish();
    });
    const cancel = $("publish-cancel");
    const confirm = $("publish-confirm");
    const retry = $("publish-retry");
    if (cancel) cancel.addEventListener("click", closePublish);
    if (confirm) confirm.addEventListener("click", confirmPublish);
    if (retry) retry.addEventListener("click", retryPublish);
  }

  function consumeExchange() {
    const origin = liveOrigin();
    if (!origin) return Promise.resolve();
    const match = location.hash.match(/(?:^#|&)wt_code=([^&]+)/);
    if (!match) return Promise.resolve();
    const code = decodeURIComponent(match[1]);
    history.replaceState(null, "", location.pathname + location.search);
    return fetch(origin + LIVE_PROFILE + "session", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ code: code }),
    }).then((r) => { if (!r.ok) throw new Error("auth"); return r.json(); }).then((sess) => {
      writeSession(sess);
      updateOwnerChrome();
      if (sess.login && sess.login === liveOwner(state.snap)) {
        if (!state.palette) return initial.presentation.then(openPublish);
        openPublish();
      }
    }).catch(() => {});
  }

  function refreshHosted(fallback, origin, owner) {
    return fetch(origin + LIVE_PROFILE + encodeURIComponent(owner) + "?view=verified", { cache: "no-store" })
      .then((r) => { if (!r.ok) throw new Error("hosted status"); return r.json(); })
      .then((envelope) => {
        if (!hostedNewer(state.snap, envelope, owner)) throw new Error("hosted schema");
        const snap = envelope.snapshot;
        if (unsafeSnapshot(snap)) throw new Error("hosted privacy");
        validateSnapshot(snap);
        if (snap.snapshot_id !== fallback.snapshot_id) saveVerifiedProfile(origin, owner, envelope);
        applyVerifiedProfile(envelope, "hosted");
        render();
      })
      .catch(() => {
        if (state.freshnessSource === "saved") return;
        state.freshnessSource = "offline";
        state.publicationVerifiedAt = "";
        render();
      });
  }

  // The head may have been served by an older shell, or failed to load.
  const initial = window.__WT_PROFILE_LOAD || {
    presentation: fetch("./presentation.json", { cache: "no-store" }).then((r) => r.ok ? r.json() : null).catch(() => null),
    snapshot: fetch("./profile.json", { cache: "no-store" }).then((r) => r.ok ? r.json() : null),
  };
  delete window.__WT_PROFILE_LOAD;
  // A slow palette must not hold up the report or overwrite a newer
  // verified presentation. Only a visitor action can change an explicit pick.
  initial.presentation.then((pres) => {
    if (state.published) return;
    state.published = publishedPalette(pres);
    if (!state.explicit) applyWallPalette(state.published, false);
    if (!state.snap) return;
    updateOwnerChrome();
    if (!state.explicit) finishOwnerPalette();
  });
  initial.snapshot
    .then((snap) => {
      if (!snap) throw new Error("snapshot missing");
      validateSnapshot(snap);
      state.snap = snap;
      $("apply-github").disabled = false;
      state.freshnessSource = "snapshot";
      const origin = liveOrigin();
      const owner = liveOwner(snap);
      if (!origin || !owner || (snap.provenance.kind === "synthetic_demo" && !window.__WT_LIVE_ORIGIN)) {
        render();
        return consumeExchange();
      }
      const saved = readVerifiedProfile(snap, origin, owner);
      if (saved) applyVerifiedProfile(saved, "saved");
      render();
      return refreshHosted(snap, origin, owner).then(() => consumeExchange());
    })
    .catch((err) => {
      $("status").hidden = false;
      $("status").textContent = t("status.loadFailed", { message: err.message });
    });
})();
