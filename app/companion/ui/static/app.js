// MAPLE Badger setup page. Talks only to the local companion API; every string from
// the API is written with textContent.
"use strict";

const $ = (id) => document.getElementById(id);
const TEST_SESSION = "ui:test";
const TEST_AGENT = "setup page";
let state = { settings: null, view: null, ports: [], health: null, badge: null };
let signedOut = false;

async function api(method, path, body) {
  let res;
  try {
    res = await fetch(path, {
      method,
      credentials: "same-origin",
      headers: { "X-Badger-UI": "1", ...(body ? { "Content-Type": "application/json" } : {}) },
      body: body ? JSON.stringify(body) : undefined,
    });
  } catch {
    setConn("off", "Companion not running");
    throw new Error("Can't reach the companion. Is `maple-badger serve` still running?");
  }
  if (res.status === 401) {
    showSignin();
    throw new Error("signed out");
  }
  const data = res.status === 204 ? null : await res.json().catch(() => null);
  if (!res.ok) throw new Error((data && data.message) || `Request failed (${res.status})`);
  return data;
}

function toast(msg) {
  const t = $("toast");
  t.textContent = msg;
  t.hidden = false;
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => (t.hidden = true), 5000);
}

function flash(form, msg) {
  const s = form.querySelector(".saved");
  if (!s) return;
  s.textContent = msg;
  clearTimeout(s.timer);
  s.timer = setTimeout(() => (s.textContent = ""), 3000);
}

function showSignin(why) {
  signedOut = true;
  document.body.classList.remove("in");
  $("app").hidden = true;
  $("signin").hidden = false;
  if (why) $("signin-why").textContent = why;
  setConn("warn", "Signed out");
}

// Shell-quote for the "same thing from a terminal" lines.
function q(s) {
  if (s === "") return '""';
  if (/^[\w@%+=:,./-]+$/.test(s)) return s;
  return '"' + s.replace(/(["\\$`])/g, "\\$1") + '"';
}

function setConn(kind, label) {
  $("conn").dataset.s = kind;
  $("conn-l").textContent = label;
}

function pip(dd, kind, main, detail) {
  dd.replaceChildren();
  const p = document.createElement("span");
  p.className = "pip " + kind;
  p.setAttribute("aria-hidden", "true");
  const m = document.createElement("span");
  m.textContent = main;
  dd.append(p, m);
  if (detail) {
    const d = document.createElement("small");
    d.textContent = detail;
    dd.append(d);
  }
}

function fmtTTL(sec) {
  if (sec % 60 === 0) return sec / 60 + (sec === 60 ? " minute" : " minutes");
  return sec + " seconds";
}

const LIGHTS = { all: "Everything", questions: "Questions only", off: "Off" };

function renderHealth() {
  const h = state.health, s = state.settings;
  if (!h || !s) return;
  const b = h.badge;
  let g;
  if (!b) {
    setConn("off", "No badge");
    g = ["off", "Off", "port set to none"];
  } else if (b.connected && /^(ble|wifi):/.test(b.transport)) {
    const via = b.transport.startsWith("ble:") ? "Bluetooth" : "Wi-Fi";
    setConn("ok", "Badge on " + via);
    g = ["ok", "Connected", via + " · " + b.transport.split(":")[1]];
  } else if (b.connected) {
    setConn("ok", "Badge connected");
    g = ["ok", "Connected", "USB · " + (state.view.running_port === "auto" ? "auto-detected" : state.view.running_port)];
  } else if (b.problem) {
    setConn("off", "Badge port blocked");
    g = ["off", "Can't open the USB port", "on Linux, add the udev rule (Help: Troubleshooting), then replug"];
  } else {
    setConn("warn", "Looking for badge");
    g = ["warn", "Not found yet", "plug it in with a data cable"];
  }
  pip($("g-badge"), ...g);
  pip($("s-badge"), g[0], g[0] === "ok" ? (g[2].split(" · ")[0]) : g[1]);
  renderDevice(b && b.connected ? b.device : null);
  const mirrors = [s.herdr_enabled && "Herdr", s.rex_enabled && "Rex", s.github_enabled && "GitHub"].filter(Boolean);
  pip($("g-herdr"), mirrors.length ? "ok" : "", mirrors.length ? mirrors.join(" + ") : "Off", mirrors.length ? "every " + s.herdr_interval_seconds + "s" : "only agents that call badger");
  pip($("s-mirrors"), mirrors.length ? "ok" : "", mirrors.length ? mirrors.join(" + ") : "Hooks only");
  $("g-lights").textContent = (LIGHTS[s.lights || "all"] || s.lights) + (s.lights !== "off" && !s.dnd_lights ? ", dark face-down" : "");
  $("g-ttl").textContent = fmtTTL(s.default_ttl_seconds);
}

// Desk readings the badge sends with every ping (battery, face-down, light).
function renderDevice(d) {
  if (!d) {
    pip($("g-battery"), "", "—", "shows once the badge reports in");
    pip($("g-desk"), "", "—", "face down to pause, room light dims the screen");
    return;
  }
  if (d.battery == null) pip($("g-battery"), "", "Unknown");
  else pip($("g-battery"), d.charging ? "ok" : d.battery <= 15 ? "off" : d.battery <= 35 ? "warn" : "ok",
    d.battery + "%", d.charging ? "charging" : d.battery <= 15 ? "charge it soon" : "on battery");
  const dim = d.light == null ? "" : d.light < 16 ? "dark room, screen dimmed" : d.light < 160 ? "dim room, screen dimmed a little" : "bright room";
  if (d.dnd) pip($("g-desk"), "warn", "Do not disturb", "face down · turn it over to resume");
  else pip($("g-desk"), "ok", "Face up", dim);
}

// Overview: what the badge is showing --------------------------------------

const STATE_ORDER = { blocked: 0, working: 1, idle: 2, done: 3 };
const STATE_PIP = { blocked: "off", working: "ok", idle: "", done: "" };
const STATE_WORD = { blocked: "Needs you", working: "Working", idle: "Idle", done: "Done" };
const SOURCE = { herdr: "Herdr", rex: "Rex", api: "badger" };

function ago(t) {
  const s = Math.max(0, Math.round((Date.now() - new Date(t).getTime()) / 1000));
  if (s < 10) return "just now";
  if (s < 60) return s + " s ago";
  if (s < 3600) return Math.round(s / 60) + " min ago";
  return Math.round(s / 3600) + " h ago";
}

function until(t) {
  const s = Math.round((new Date(t).getTime() - Date.now()) / 1000);
  if (s <= 0) return "expiring";
  if (s < 60) return "closes in " + s + " s";
  return "closes in " + Math.round(s / 60) + " min";
}

function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text != null) e.textContent = text;
  return e;
}

function renderLive(statuses, reqs) {
  // Rebuilding the rows drops keyboard focus; keep them while focus is inside and nothing changed.
  const sig = JSON.stringify([statuses.map((x) => [x.key, x.state, x.text]), reqs.map((r) => [r.id, r.version])]);
  const inside = ["ov-agent-list", "ov-q-list"].some((id) => $(id).contains(document.activeElement));
  if (inside && sig === renderLive.sig) return;
  renderLive.sig = sig;
  const typing = document.activeElement && document.activeElement.dataset ? document.activeElement.dataset.draft : null;
  const list = statuses
    .filter((x) => x.state !== "done" || Date.now() - new Date(x.updated_at).getTime() < 120000)
    .sort((a, b) => (STATE_ORDER[a.state] ?? 9) - (STATE_ORDER[b.state] ?? 9) || new Date(b.updated_at) - new Date(a.updated_at));
  const ul = $("ov-agent-list");
  ul.replaceChildren(...list.map((x) => {
    const li = el("li", "row-" + (x.state || "idle"));
    const p = el("span", "pip " + (STATE_PIP[x.state] ?? ""));
    p.setAttribute("aria-hidden", "true");
    const main = el("div", "b-main");
    const top = el("div", "b-top");
    top.append(el("strong", "b-name", x.agent || "agent"), el("span", "b-state", STATE_WORD[x.state] || x.state));
    main.append(top);
    if (x.text) main.append(el("p", "b-text", x.text));
    main.append(itemActions(x));
    const meta = el("div", "b-meta");
    meta.append(el("span", "tag", SOURCE[x.source] || x.source), el("span", "b-when", ago(x.updated_at)));
    li.append(p, main, meta);
    return li;
  }));
  $("ov-agents-empty").hidden = list.length > 0;

  const ql = $("ov-q-list");
  ql.replaceChildren(...reqs.map((r) => {
    const li = el("li", "row-q");
    const p = el("span", "pip warn");
    p.setAttribute("aria-hidden", "true");
    const main = el("div", "b-main");
    const top = el("div", "b-top");
    top.append(el("strong", "b-name", r.question));
    main.append(top);
    const ch = el("div", "b-choices");
    ch.setAttribute("role", "group");
    ch.setAttribute("aria-label", "Answer: " + r.question);
    if (r.multi) {
      // Multi-select: choices toggle, Send answers with every pressed one. Ticks survive a refresh.
      const key = r.id + "/" + r.version;
      const t = (pageTicks[key] = pageTicks[key] || []);
      const send = el("button", "btn primary", "");
      const label = () => (send.textContent = t.length ? "Send " + t.length : "Send");
      (r.choices || []).forEach((c, i) => {
        const b = el("button", "btn", c);
        b.type = "button";
        b.setAttribute("aria-pressed", t.includes(i) ? "true" : "false");
        b.addEventListener("click", () => {
          const at = t.indexOf(i);
          if (at < 0) t.push(i);
          else t.splice(at, 1);
          b.setAttribute("aria-pressed", at < 0 ? "true" : "false");
          label();
        });
        ch.append(b);
      });
      send.type = "button";
      label();
      send.addEventListener("click", () => {
        if (!t.length) return toast("Pick at least one first.");
        answerFromPage(r, t.slice().sort((a, b) => a - b), ch);
      });
      ch.append(send);
    } else {
      (r.choices || []).forEach((c, i) => {
        const b = el("button", "btn", c);
        b.type = "button";
        b.addEventListener("click", () => answerFromPage(r, i, ch));
        ch.append(b);
      });
    }
    main.append(ch);
    if (r.free_text) main.append(textReply(r, ch));
    const meta = el("div", "b-meta");
    meta.append(el("span", "b-who", r.agent || "agent"), el("span", "b-when", until(r.expires_at)));
    li.append(p, main, meta);
    return li;
  }));
  $("ov-q-empty").hidden = reqs.length > 0;
  if (typing) {
    const box = ql.querySelector('[data-draft="' + CSS.escape(typing) + '"]');
    if (box) {
      box.focus();
      box.setSelectionRange(box.value.length, box.value.length);
    }
  }

  const blocked = list.filter((x) => x.state === "blocked").length;
  const working = list.filter((x) => x.state === "working").length;
  pip($("s-agents"), blocked ? "off" : working ? "ok" : "",
    blocked ? blocked + (blocked === 1 ? " needs you" : " need you") : working ? working + " working" : list.length ? list.length + " idle" : "None");
  pip($("s-questions"), reqs.length ? "warn" : "", reqs.length ? reqs.length + " waiting" : "None");
}

function muteScope(x) {
  return x.kind === "pr" ? "repo " + (x.agent || "").split("#")[0] : "agent " + (x.agent || "agent");
}

function itemActions(x) {
  const row = el("div", "b-acts");
  row.setAttribute("role", "group");
  row.setAttribute("aria-label", "Actions for " + (x.agent || "agent"));
  if (x.url && /^https?:\/\//i.test(x.url)) {
    const a = el("a", "btn ghost", "Open");
    a.href = x.url;
    a.target = "_blank";
    a.rel = "noopener noreferrer";
    row.append(a);
  }
  const acts = [["snooze", "Snooze 1 h", "Snoozed for an hour"], ["dismiss", "Dismiss", "Dismissed until it changes"],
    ["mute", "Mute " + muteScope(x), "Muted " + muteScope(x)]];
  for (const [action, label, done] of acts) {
    const b = el("button", "btn ghost", label);
    b.type = "button";
    b.addEventListener("click", async () => {
      for (const o of row.querySelectorAll("button")) o.disabled = true;
      try {
        await api("POST", "/v1/triage", { key: x.key, action });
        toast(done + ". Bring it back from Hidden from the badge.");
      } catch (e) {
        if (e.message !== "signed out") toast("Not done: " + e.message);
      }
      await Promise.all([loadLive(), loadMuted()]).catch(() => {});
    });
    row.append(b);
  }
  return row;
}

// Multi-select picks and half-typed replies made on the page, by request id/version, so a refresh keeps them.
const pageTicks = {};
const pageDrafts = {};

// textReply is the "type your own answer" box under a free-text question.
function textReply(r, choices) {
  const key = r.id + "/" + r.version;
  const f = el("form", "b-reply");
  const id = "txt-" + r.id;
  const lab = el("label", "vh", "Type your own answer to: " + r.question);
  lab.htmlFor = id;
  const box = el("textarea", "", "");
  box.id = id;
  box.rows = 2;
  box.maxLength = 2000;
  box.placeholder = "Or type your own answer";
  box.dataset.draft = key;
  box.value = pageDrafts[key] || "";
  box.addEventListener("input", () => {
    pageDrafts[key] = box.value;
    box.removeAttribute("aria-invalid");
  });
  box.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) f.requestSubmit();
  });
  const send = el("button", "btn primary", "Send text");
  send.type = "submit";
  f.append(lab, box, send);
  f.addEventListener("submit", async (e) => {
    e.preventDefault();
    const text = box.value.trim();
    if (!text) {
      box.setAttribute("aria-invalid", "true");
      return toast("Type an answer first, or pick one of the buttons.");
    }
    for (const b of [...choices.querySelectorAll("button"), send]) b.disabled = true;
    box.disabled = true;
    try {
      await api("POST", "/v1/requests/" + encodeURIComponent(r.id) + "/answer",
        { session_id: r.session_id, version: r.version, text, by: "page" });
      delete pageDrafts[key];
      toast("Sent your answer. " + (r.agent || "The agent") + " has it.");
    } catch (err) {
      if (err.message !== "signed out") toast("Not sent: " + err.message);
    }
    await loadLive().catch(() => {});
  });
  return f;
}

// answerFromPage sends one choice index, or a list of them for a multi-select request.
async function answerFromPage(r, i, group) {
  for (const b of group.querySelectorAll("button")) b.disabled = true;
  const many = Array.isArray(i);
  try {
    await api("POST", "/v1/requests/" + encodeURIComponent(r.id) + "/answer",
      many ? { session_id: r.session_id, version: r.version, choice_indexes: i, by: "page" }
        : { session_id: r.session_id, version: r.version, choice_index: i, by: "page" });
    const said = many ? i.map((k) => r.choices[k]).join(", ") : r.choices[i];
    toast("Answered \u201c" + said + "\u201d. " + (r.agent || "The agent") + " has it.");
  } catch (e) {
    if (e.message !== "signed out") toast("Not sent: " + e.message);
  }
  await loadLive().catch(() => {});
}

async function loadLive() {
  if (signedOut) return;
  const [st, rq] = await Promise.all([api("GET", "/v1/status"), api("GET", "/v1/requests")]);
  renderLive(st.statuses || [], rq.requests || []);
}

// Muted -------------------------------------------------------------------

function mutedRows(items) {
  return items.map((m) => {
    const li = document.createElement("li");
    const name = document.createElement("span");
    name.textContent = m.label;
    const b = document.createElement("button");
    b.type = "button";
    b.className = "btn ghost";
    b.textContent = "Unmute";
    b.setAttribute("aria-label", "Unmute " + m.label);
    b.addEventListener("click", async () => {
      b.disabled = true;
      try {
        await api("DELETE", "/v1/muted/" + encodeURIComponent(m.scope));
      } finally {
        await Promise.all([loadMuted(), loadLive()]).catch(() => {});
      }
    });
    li.append(name, b);
    return li;
  });
}

// Snoozed and dismissed items, brought back in one go (mutes stay).
function parkedRow(n) {
  if (!n) return [];
  const li = document.createElement("li");
  const name = document.createElement("span");
  name.textContent = n + (n === 1 ? " item snoozed or dismissed" : " items snoozed or dismissed");
  const b = document.createElement("button");
  b.type = "button";
  b.className = "btn ghost";
  b.textContent = "Show again";
  b.setAttribute("aria-label", "Show snoozed and dismissed items on the badge again");
  b.addEventListener("click", async () => {
    b.disabled = true;
    try {
      const r = await api("POST", "/v1/unpark");
      toast(r.restored === 1 ? "1 item is back on the badge." : r.restored + " items are back on the badge.");
    } finally {
      await Promise.all([loadMuted(), loadLive()]).catch(() => {});
    }
  });
  li.append(name, b);
  return [li];
}

// The same list shows on Overview and Agents, so a mute is never out of sight.
async function loadMuted() {
  if (signedOut) return;
  const data = await api("GET", "/v1/muted");
  const items = data.muted || [], parked = data.parked || 0;

  $("muted-list").replaceChildren(...mutedRows(items), ...parkedRow(parked));
  $("muted-list").hidden = !items.length && !parked;
  $("muted-empty").hidden = items.length > 0 || parked > 0;

  $("ov-muted-list").replaceChildren(...mutedRows(items), ...parkedRow(parked));
  $("ov-muted-list").hidden = !items.length && !parked;
  $("ov-muted-text").textContent = items.length ? "Muted repos and agents stay off the badge until you unmute them." : "";
  $("ov-muted-text").hidden = !items.length;
  $("ov-muted").hidden = !items.length && !parked;
}

// Badge port ---------------------------------------------------------------

function renderPorts() {
  const sel = $("port"), cur = state.settings.badge_port;
  sel.replaceChildren();
  const add = (value, label) => {
    const o = document.createElement("option");
    o.value = value;
    o.textContent = label;
    sel.append(o);
  };
  add("auto", "Auto-detect (recommended)");
  for (const p of state.ports) add(p.name, p.name + (p.badge ? " (badge)" : p.label ? " (" + p.label + ")" : ""));
  add("none", "No badge: agents and this page only");
  add("custom", "Another device path…");
  const known = [...sel.options].some((o) => o.value === cur);
  sel.value = known ? cur : "custom";
  $("port-custom").value = known ? "" : cur;
  $("port-custom-wrap").hidden = sel.value !== "custom";
  const found = state.ports.filter((p) => p.badge);
  $("port-help").textContent = found.length
    ? "Badge found on " + found.map((p) => p.name).join(", ") + "."
    : "No badge on USB right now. Plug it in with a data USB-C cable, then Rescan.";
  renderPortCLI();
}

function portValue() {
  return $("port").value === "custom" ? $("port-custom").value.trim() : $("port").value;
}

function renderPortCLI() {
  $("cli-port").textContent = "maple-badger serve --port " + q(portValue() || "auto");
}

function renderRestart() {
  const v = state.view;
  $("restart-note").hidden = !v.restart_required;
  $("running-port").textContent = v.running_port;
  $("override-port").hidden = !v.overrides.includes("badge_port");
  $("override-agents").hidden = !v.overrides.some((o) => o !== "badge_port");
}

// Agents -------------------------------------------------------------------

function renderAgents() {
  const s = state.settings;
  $("herdr").checked = s.herdr_enabled;
  $("rex").checked = s.rex_enabled;
  $("interval").value = s.herdr_interval_seconds;
  $("ttl").value = Math.max(1, Math.round(s.default_ttl_seconds / 60));
  $("lights").value = s.lights || "all";
  $("github").checked = !!s.github_enabled;
  $("dnd-lights").checked = s.dnd_lights !== false;
  syncAgents();
}

function syncAgents() {
  $("interval").disabled = !$("herdr").checked && !$("rex").checked;
  $("cli-agents").textContent =
    "maple-badger serve --herdr=" + $("herdr").checked + " --rex=" + $("rex").checked + " --github=" + $("github").checked + " --herdr-interval " + ($("interval").value || "2") + "s --ttl " + ($("ttl").value || "5") + "m --lights " + $("lights").value + " --dnd-lights=" + $("dnd-lights").checked;
  $("dnd-lights").disabled = $("lights").value === "off";
}

function intIn(el, lo, hi) {
  const n = Number(el.value);
  const ok = Number.isInteger(n) && n >= lo && n <= hi;
  el.setAttribute("aria-invalid", ok ? "false" : "true");
  return ok ? n : null;
}

async function saveSettings(patch, form) {
  const btn = form.querySelector("button[type=submit]");
  btn.disabled = true;
  try {
    // Send only the change: the companion keeps every field left out, so a page opened before a change made
    // elsewhere (pairing from a terminal turns Wi-Fi on) cannot undo it.
    const v = await api("PUT", "/v1/settings", patch);
    applyView(v);
    flash(form, "Saved");
  } catch (e) {
    if (!signedOut) toast(e.message);
  } finally {
    btn.disabled = false;
  }
}

function applyView(v) {
  state.view = v;
  state.settings = v.settings;
  renderRestart();
  renderHealth();
  renderTailnet();
}

// Tailnet ------------------------------------------------------------------

function renderTailnet() {
  const v = state.view;
  if (!v) return;
  const t = v.tailnet || { url: "", error: "" };
  // The server reports a URL or a reason only while tailnet is in effect.
  const live = !!(t.url || t.error);
  $("tailnet").checked = !!state.settings.tailnet_enabled;
  $("cli-tailnet").textContent = "maple-badger serve --tailnet=" + $("tailnet").checked;
  $("override-tailnet").hidden = !v.overrides.includes("tailnet_enabled");
  const st = $("tailnet-state");
  st.hidden = !live;
  st.classList.toggle("warn", !!t.error && t.error !== "starting");
  if (t.url) st.textContent = "Listening on " + t.url + " for agents in your tailnet.";
  else if (t.error === "starting") st.textContent = "Starting…";
  else st.textContent = "Not listening: " + t.error;
  $("tailnet-how").hidden = !t.url;
  $("tailnet-code").textContent = t.url ? "export BADGER_URL=" + t.url + "\nexport BADGER_TOKEN=<paste the token>" : "";
}

// Start at login. The switch changes only the next login; the server never stops this companion.
let loginWasThis = false;

function applyLogin(s) {
  const box = $("login"), note = $("login-state");
  box.checked = !!s.enabled;
  box.disabled = !s.supported;
  $("cli-login").textContent = s.enabled ? "maple-badger service install" : "maple-badger service uninstall";
  note.hidden = false;
  note.className = "note";
  if (!s.supported) note.textContent = "Starting at login works on macOS and Linux only.";
  else if (s.enabled && s.this_process) note.textContent = "On. This companion is the login service.";
  else if (s.enabled && s.running) note.textContent = "On. The login service is running.";
  else if (s.enabled) note.textContent = "On. The companion starts at your next login. This one keeps running until you stop it.";
  else if (loginWasThis) note.textContent = "Off. This companion keeps running until you log out or stop it, then no longer starts by itself.";
  else note.textContent = "Off. The companion runs only when you start it.";
  if (s.this_process) loginWasThis = true;
  if (s.enabled && s.path) note.textContent += " File: " + s.path;
}

async function loadLogin() {
  applyLogin(await api("GET", "/v1/service"));
}

async function toggleLogin() {
  const box = $("login");
  box.disabled = true;
  try {
    applyLogin(await api("PUT", "/v1/service", { enabled: box.checked }));
  } catch (e) {
    box.checked = !box.checked;
    box.disabled = false;
    if (!signedOut) toast(e.message);
  }
}

async function reloadSettings() {
  applyView(await api("GET", "/v1/settings"));
}

async function toggleTailnet() {
  const box = $("tailnet");
  box.disabled = true;
  try {
    applyView(await api("PUT", "/v1/settings", { tailnet_enabled: box.checked }));
    // The listener starts in the background; read its address once it has.
    setTimeout(() => reloadSettings().catch(() => {}), 800);
  } catch (e) {
    box.checked = !box.checked;
    if (!signedOut) toast(e.message);
  } finally {
    box.disabled = false;
  }
}

// Projects -----------------------------------------------------------------

function base(p) {
  return p.replace(/\/+$/, "").split("/").pop() || p;
}

async function loadProjects() {
  const data = await api("GET", "/v1/projects");
  const list = $("projects-list");
  list.replaceChildren();
  for (const p of data.projects) {
    const li = document.createElement("li");
    const d = document.createElement("span");
    d.className = "p-dir";
    const n = document.createElement("span");
    n.className = "p-name";
    n.textContent = base(p.dir);
    const pa = document.createElement("span");
    pa.className = "p-path";
    pa.textContent = p.dir;
    pa.title = p.dir;
    d.append(n, pa);
    li.append(d);
    if (p.installed) {
      const t = document.createElement("span");
      t.className = "tag ok";
      t.textContent = "Added";
      li.append(t);
    }
    const b = document.createElement("button");
    b.type = "button";
    b.className = "btn" + (p.installed ? " ghost" : "");
    b.textContent = p.installed ? "Update" : "Add skill";
    b.setAttribute("aria-label", (p.installed ? "Update the skill in " : "Add the skill to ") + base(p.dir));
    b.addEventListener("click", () => install(p.dir, b));
    li.append(b);
    list.append(li);
  }
  $("projects-empty").hidden = data.projects.length > 0;
  $("projects-empty").textContent = data.herdr
    ? "No agents running in Herdr or Rex right now. Type a folder below instead."
    : "Neither Herdr nor Rex is available, so there are no suggestions. Type a folder below.";
}

async function install(dir, btn) {
  const out = $("install-result");
  btn.disabled = true;
  try {
    const r = await api("POST", "/v1/install-skills", { dir });
    out.className = "note ok";
    out.replaceChildren(document.createTextNode("Added to " + base(dir) + ". Commit these so your agents pick them up:"));
    const ul = document.createElement("ul");
    for (const f of r.files) {
      const li = document.createElement("li");
      li.textContent = f.startsWith(dir) ? f.slice(dir.length).replace(/^\//, "") : f;
      ul.append(li);
    }
    out.append(ul);
    out.hidden = false;
    loadProjects().catch(() => {});
  } catch (e) {
    if (signedOut) return;
    out.className = "note err";
    out.textContent = "Couldn't add the skill: " + e.message;
    out.hidden = false;
  } finally {
    btn.disabled = false;
  }
}

// Harness hooks ------------------------------------------------------------

let hookSeq = 0;

async function loadHooks() {
  const from = $("h-for").value;
  const want = $("h-gate").checked;
  const seq = ++hookSeq;
  const r = await api("GET", "/v1/hooks?for=" + encodeURIComponent(from) + (want ? "&gate=1" : ""));
  if (seq !== hookSeq) return; // a newer pick already rendered
  $("h-path").textContent = r.path;
  $("h-code").textContent = r.content;
  const name = $("h-for").selectedOptions[0].textContent.replace(/ \(.*\)$/, "");
  $("h-gate-help").textContent = r.can_gate
    ? "Allow, Deny or Ask at the computer. If no badge is connected or nobody answers in 2 minutes, the harness asks as usual."
    : name + " can't take an answer from a hook, so the badge shows its status only.";
  $("cli-hooks").textContent = "maple-badger hooks print --for " + from + (want && r.can_gate ? " --gate" : "");
}

// Try it -------------------------------------------------------------------

function choiceValues() {
  return [...$("choices").querySelectorAll("input")].map((i) => i.value.trim()).filter(Boolean);
}

function renderAskCLI() {
  const parts = ["maple-badger ask -q", q($("q").value.trim())];
  for (const c of choiceValues()) parts.push("-c", q(c));
  $("cli-ask").textContent = parts.join(" ");
}

function renderStatusCLI() {
  const t = $("st-text").value.trim();
  $("cli-status").textContent = "maple-badger status --state " + $("st-state").value + (t ? " --text " + q(t) : "");
}

let asking = null;

function askResult(kind, nodes) {
  const r = $("ask-result");
  r.className = "result" + (kind ? " " + kind : "");
  r.replaceChildren(...nodes);
  r.hidden = false;
}

function text(s) {
  return document.createTextNode(s);
}

async function ask(e) {
  e.preventDefault();
  const question = $("q").value.trim();
  const choices = choiceValues();
  $("q").setAttribute("aria-invalid", question ? "false" : "true");
  if (!question || choices.length < 2) {
    askResult("warn", [text(!question ? "Type a question first." : "Add at least two choices.")]);
    return;
  }
  const btn = $("ask-btn");
  btn.disabled = true;
  try {
    let r = await api("POST", "/v1/requests", { session_id: TEST_SESSION, agent: TEST_AGENT, question, choices });
    asking = r;
    $("ask-cancel").hidden = false;
    const spin = document.createElement("span");
    spin.className = "spinner";
    spin.setAttribute("aria-hidden", "true");
    const connected = state.health && state.health.badge && state.health.badge.connected;
    askResult("", [spin, text(connected
      ? "On the badge now. Pick an answer with the buttons. Open until " + new Date(r.expires_at).toLocaleTimeString() + "."
      : "Sent, but the badge isn't connected. It will show up as soon as it is.")]);
    while (r.state === "pending" && asking && asking.id === r.id) {
      r = await api("GET", "/v1/requests/" + encodeURIComponent(r.id) + "/wait?timeout=25");
    }
    if (r.state === "answered") {
      const s = document.createElement("strong");
      s.textContent = r.answer.choice;
      askResult("ok", [text("Answered on the " + (r.answer.by === "badge" ? "badge" : r.answer.by) + ": "), s]);
    } else if (r.state === "expired") {
      askResult("warn", [text("Nobody answered before it expired. Agents get exit code 2 in this case.")]);
    } else {
      askResult("", [text("Question withdrawn.")]);
    }
  } catch (err) {
    if (!signedOut) askResult("warn", [text(err.message)]);
  } finally {
    asking = null;
    btn.disabled = false;
    $("ask-cancel").hidden = true;
    refreshHealth();
  }
}

async function withdraw() {
  if (!asking) return;
  try {
    await api("POST", "/v1/requests/" + encodeURIComponent(asking.id) + "/cancel", { session_id: TEST_SESSION });
  } catch (e) {
    if (!signedOut) toast(e.message);
  }
}

async function postStatus(e) {
  e.preventDefault();
  const form = $("f-status");
  const btn = form.querySelector("button[type=submit]");
  btn.disabled = true;
  try {
    await api("POST", "/v1/status", { session_id: TEST_SESSION, agent: TEST_AGENT, state: $("st-state").value, text: $("st-text").value.trim() });
    flash(form, "Sent to the badge");
  } catch (err) {
    if (!signedOut) toast(err.message);
  } finally {
    btn.disabled = false;
  }
}

// Wireless -----------------------------------------------------------------

const BRIDGE = {
  starting: ["warn", "Bluetooth helper starting"],
  scanning: ["warn", "Bluetooth: looking for the badge. Open Maple Badger on it, unplugged."],
  connected: ["ok", "Bluetooth: connected"],
  error: ["off", "Bluetooth helper hit an error"],
  stopped: ["", "Bluetooth helper stopped"],
};

function renderWireless() {
  const st = state.badge;
  const usb = !!(st && st.usb);
  $("w-install").disabled = !usb;
  $("p-btn").disabled = !usb;
  $("w-facts").hidden = !usb;
  if (!st) {
    $("w-usb").textContent = "Badge setup isn't available from this companion.";
  } else if (!usb) {
    $("w-usb").textContent = "Plug the badge in over USB to install the app or pair. Pairing you already did keeps working unplugged.";
  } else {
    const b = st.badge;
    $("w-usb").textContent = b.badge_id ? "Badge on USB, paired as " + b.badge_id + (b.configured ? " (" + b.configured.replace(",", " and ") + ")" : "") + "." : "Badge on USB, not paired yet.";
    pip($("w-app"), b.app_installed ? "ok" : "warn", b.app_installed ? "Installed" : "Not yet");
    $("w-ssid").textContent = b.wifi_ssid || "None";
    $("w-install").textContent = b.app_installed ? "Reinstall on badge" : "Install on badge";
    $("p-ssid").placeholder = b.wifi_ssid || "Your network name";
    $("p-ssid-help").textContent = b.wifi_ssid ? "Leave blank to keep " + b.wifi_ssid + ", saved on the badge." : "The badge has no saved network; enter one.";
  }
  const hosts = (st && st.hosts) || [];
  $("p-wifi-help").textContent = hosts.length
    ? "Badge and computer must be on the same network. The badge will reach this computer at " + hosts.join(" or ") + "."
    : "This computer isn't on a private network right now, so Wi-Fi pairing won't work.";

  const ul = $("pairings");
  ul.replaceChildren();
  for (const p of (st && st.pairings) || []) {
    const li = document.createElement("li");
    const d = document.createElement("span");
    d.className = "p-dir";
    const n = document.createElement("span");
    n.className = "p-name";
    n.textContent = p.id;
    const m = document.createElement("span");
    m.className = "p-path";
    m.textContent = [p.ble && "Bluetooth", p.wifi && "Wi-Fi"].filter(Boolean).join(" + ") + " · paired " + new Date(p.paired_at).toLocaleDateString();
    d.append(n, m);
    const b = document.createElement("button");
    b.type = "button";
    b.className = "btn ghost";
    b.textContent = "Unpair";
    b.setAttribute("aria-label", "Unpair " + p.id);
    b.addEventListener("click", () => unpair(p.id, b));
    li.append(d, b);
    ul.append(li);
  }
  $("pairings-empty").hidden = ul.children.length > 0;

  const br = st && st.ble_bridge, on = state.settings.ble_enabled;
  $("w-bridge").hidden = !on || !br;
  if (on && br) {
    const [kind, label] = BRIDGE[br.state] || ["", br.state];
    pip($("w-bridge"), kind, label, br.error || (br.badge ? br.badge : ""));
  }
  renderPairCLI();
}

function renderPairCLI() {
  const ble = $("p-ble").checked, wifi = $("p-wifi").checked;
  $("p-wifi-fields").hidden = !wifi;
  let c = "maple-badger pair" + (ble ? " --ble" : "") + (wifi ? " --wifi" : "");
  const ssid = $("p-ssid").value.trim();
  if (wifi && ssid) c += " --wifi-ssid " + q(ssid);
  $("cli-pair").textContent = c;
}

async function loadBadge(refresh) {
  try {
    state.badge = await api("GET", refresh ? "/v1/badge?refresh=1" : "/v1/badge");
  } catch (e) {
    state.badge = null;
    if (signedOut) throw e;
  }
  renderWireless();
}

function note(el, kind, msg) {
  el.className = "note " + kind;
  el.textContent = msg;
  el.hidden = false;
}

async function busy(btn, label, fn) {
  const was = btn.textContent;
  btn.disabled = true;
  btn.textContent = label;
  try {
    return await fn();
  } finally {
    btn.textContent = was;
    btn.disabled = false;
  }
}

async function installApp() {
  const out = $("w-install-result");
  note(out, "", "Installing. The badge restarts as a USB disk, then comes back. Don't unplug it.");
  try {
    await busy($("w-install"), "Installing…", () => api("POST", "/v1/badge/install"));
    note(out, "ok", "Maple Badger is in the badge menu. Now pair below.");
  } catch (e) {
    note(out, "err", e.message);
  }
  await loadBadge();
}

async function pair(e) {
  e.preventDefault();
  const out = $("p-result");
  const body = { ble: $("p-ble").checked, wifi: $("p-wifi").checked };
  if (!body.ble && !body.wifi) {
    note(out, "err", "Choose Bluetooth, Wi-Fi, or both.");
    return;
  }
  if (body.wifi) {
    const ssid = $("p-ssid").value.trim();
    if (ssid) {
      body.ssid = ssid;
      body.password = $("p-pass").value;
    }
  }
  try {
    const p = await busy($("p-btn"), "Pairing…", () => api("POST", "/v1/badge/pair", body));
    $("p-pass").value = "";
    const how = body.ble ? "Unplug the badge, or open Maple Badger from its menu, and it connects over " + (body.wifi ? "Bluetooth or Wi-Fi." : "Bluetooth.") : "Unplug the badge and it joins Wi-Fi.";
    note(out, "ok", "Paired as " + p.id + ". " + how);
    const v = await api("GET", "/v1/settings");
    state.view = v;
    state.settings = v.settings;
  } catch (err) {
    note(out, "err", err.message);
  }
  await loadBadge();
}

async function unpair(id, btn) {
  if (!confirm("Unpair " + id + "? It stops connecting wirelessly until you pair it again.")) return;
  try {
    await busy(btn, "Unpairing…", () => api("DELETE", "/v1/badge/pair?id=" + encodeURIComponent(id)));
    toast("Unpaired " + id + ".");
  } catch (e) {
    toast(e.message);
  }
  await loadBadge();
}

// Wiring -------------------------------------------------------------------

async function refreshHealth() {
  if (signedOut) return;
  try {
    state.health = await api("GET", "/v1/health");
    renderHealth();
    const t = state.view && state.view.tailnet;
    await Promise.all([loadLive(), loadMuted(), t && (t.url || t.error) ? reloadSettings() : null]);
  } catch {}
}

async function loadPorts() {
  try {
    state.ports = (await api("GET", "/v1/ports")).ports || [];
  } catch (e) {
    state.ports = [];
    if (signedOut) throw e;
  }
  renderPorts();
}

function wire() {
  $("port").addEventListener("change", () => {
    $("port-custom-wrap").hidden = $("port").value !== "custom";
    if ($("port").value === "custom") $("port-custom").focus();
    renderPortCLI();
  });
  $("port-custom").addEventListener("input", renderPortCLI);
  $("port-refresh").addEventListener("click", () => loadPorts().catch(() => {}));
  $("f-badge").addEventListener("submit", (e) => {
    e.preventDefault();
    const p = portValue();
    if (!p) {
      $("port-custom").setAttribute("aria-invalid", "true");
      $("port-custom").focus();
      return;
    }
    $("port-custom").setAttribute("aria-invalid", "false");
    saveSettings({ badge_port: p }, e.target);
  });

  for (const id of ["herdr", "rex", "github", "interval", "ttl", "lights", "dnd-lights"]) $(id).addEventListener("input", syncAgents);
  $("f-agents").addEventListener("submit", (e) => {
    e.preventDefault();
    const iv = !$("interval").disabled ? intIn($("interval"), 1, 60) : state.settings.herdr_interval_seconds;
    const ttl = intIn($("ttl"), 1, 60);
    if (iv === null || ttl === null) {
      toast("Check the highlighted numbers: both must be whole numbers from 1 to 60.");
      return;
    }
    saveSettings({ herdr_enabled: $("herdr").checked, rex_enabled: $("rex").checked, herdr_interval_seconds: iv, default_ttl_seconds: ttl * 60, lights: $("lights").value, github_enabled: $("github").checked, dnd_lights: $("dnd-lights").checked }, e.target);
  });

  $("f-install").addEventListener("submit", (e) => {
    e.preventDefault();
    const d = $("dir").value.trim();
    const ok = d.startsWith("/") || /^[A-Za-z]:\\/.test(d);
    $("dir").setAttribute("aria-invalid", ok ? "false" : "true");
    if (!ok) {
      $("install-result").className = "note err";
      $("install-result").textContent = "Use the full path, starting with /.";
      $("install-result").hidden = false;
      return;
    }
    install(d, e.submitter || e.target.querySelector("button"));
  });

  for (const id of ["h-for", "h-gate"]) $(id).addEventListener("change", () => loadHooks().catch(() => {}));
  $("tailnet").addEventListener("change", toggleTailnet);
  $("login").addEventListener("change", toggleLogin);
  $("f-login").addEventListener("submit", (e) => e.preventDefault());
  $("f-tailnet").addEventListener("submit", (e) => e.preventDefault());
  $("tailnet-copy").addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText($("tailnet-code").textContent);
      $("tailnet-copy").textContent = "Copied";
      setTimeout(() => ($("tailnet-copy").textContent = "Copy"), 1500);
    } catch {
      toast("Couldn't copy. Select the text and copy it instead.");
    }
  });
  $("h-copy").addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText($("h-code").textContent);
      $("h-copy").textContent = "Copied";
      setTimeout(() => ($("h-copy").textContent = "Copy"), 1500);
    } catch {
      toast("Couldn't copy. Select the text and copy it instead.");
    }
  });

  $("w-install").addEventListener("click", installApp);
  $("w-refresh").addEventListener("click", () => loadBadge(true).catch(() => {}));
  for (const id of ["p-ble", "p-wifi", "p-ssid"]) $(id).addEventListener("input", renderPairCLI);
  $("f-pair").addEventListener("submit", pair);

  $("q").addEventListener("input", renderAskCLI);
  $("choices").addEventListener("input", renderAskCLI);
  $("f-question").addEventListener("submit", ask);
  $("ask-cancel").addEventListener("click", withdraw);
  $("st-state").addEventListener("change", renderStatusCLI);
  $("st-text").addEventListener("input", renderStatusCLI);
  $("f-status").addEventListener("submit", postStatus);

  for (const b of document.querySelectorAll("[data-copy]")) {
    b.addEventListener("click", async () => {
      try {
        await navigator.clipboard.writeText(b.dataset.copy);
        b.textContent = "Copied";
        setTimeout(() => (b.textContent = "Copy"), 1500);
      } catch {}
    });
  }

  $("theme").addEventListener("click", () => {
    const order = ["auto", "light", "dark"];
    const next = order[(order.indexOf(document.documentElement.dataset.themePref) + 1) % 3];
    localStorage.setItem("badger-theme", next);
    const dark = next === "dark" || (next === "auto" && matchMedia("(prefers-color-scheme: dark)").matches);
    document.documentElement.dataset.themePref = next;
    document.documentElement.dataset.theme = dark ? "dark" : "light";
    $("theme").setAttribute("aria-label", "Colour theme: " + next);
  });
  matchMedia("(prefers-color-scheme: dark)").addEventListener("change", (m) => {
    if (document.documentElement.dataset.themePref === "auto") document.documentElement.dataset.theme = m.matches ? "dark" : "light";
  });
  $("theme").setAttribute("aria-label", "Colour theme: " + document.documentElement.dataset.themePref);

  wireNav();
}

// Pages, Find anything, (?) and the phone menu ------------------------------

const ALIAS = { "": "overview", glance: "overview", main: "overview" };

function pageOf(name) {
  name = ALIAS[name] ?? name;
  return document.querySelector("section.page#p-" + CSS.escape(name)) ? name : "overview";
}

function sublinks(page) {
  for (const old of document.querySelectorAll(".side .subs")) old.remove();
  const heads = [...$("p-" + page).querySelectorAll("h2[id]")];
  const a = document.querySelector(`.side a[data-page="${page}"]`);
  if (heads.length < 2 || !a) return;
  const ul = el("ul", "subs");
  for (const h of heads) {
    const li = el("li");
    const s = el("a", null, h.textContent.replace(/^\d+\.\s*/, ""));
    s.href = "#" + page + "/" + h.id;
    li.append(s);
    ul.append(li);
  }
  a.after(ul);
}

let routed = false;

function route() {
  const [raw, target] = decodeURIComponent(location.hash.slice(1)).split("/");
  const page = pageOf(raw);
  for (const p of document.querySelectorAll(".page")) p.hidden = p.id !== "p-" + page;
  for (const a of document.querySelectorAll(".side a[data-page]")) {
    if (a.dataset.page === page) a.setAttribute("aria-current", "page");
    else a.removeAttribute("aria-current");
  }
  sublinks(page);
  const sec = $("p-" + page);
  document.title = sec.dataset.title + " · MAPLE Badger";
  closeMenu();
  const t = target && $(target);
  if (t) {
    t.scrollIntoView({ block: "start" });
    spot(t);
  } else {
    window.scrollTo(0, 0);
    if (routed) sec.querySelector("h1").focus({ preventScroll: true });
  }
  routed = true;
  if (page === "overview") { loadLive().catch(() => {}); loadMuted().catch(() => {}); }
  if (page === "agents") loadMuted().catch(() => {});
}

// Briefly mark what Find or a link jumped to, then hand focus to it.
function spot(t) {
  const box = t.closest(".field, .card, section") || t;
  box.classList.remove("found");
  void box.offsetWidth;
  box.classList.add("found");
  const ctl = t.tagName === "LABEL" ? $(t.htmlFor) : t;
  if (ctl && typeof ctl.focus === "function") {
    if (!ctl.hasAttribute("tabindex") && !/^(INPUT|SELECT|TEXTAREA|BUTTON|A)$/.test(ctl.tagName)) ctl.setAttribute("tabindex", "-1");
    ctl.focus({ preventScroll: true });
  }
}

let findIndex = [];

function buildIndex() {
  findIndex = [];
  for (const p of document.querySelectorAll(".page")) {
    const page = p.id.slice(2), title = p.dataset.title;
    findIndex.push({ kind: "Page", label: title, page, id: "", words: (p.dataset.words || "") + " " + p.querySelector(".lede").textContent });
    for (const h of p.querySelectorAll("h2[id]")) findIndex.push({ kind: "Section", label: h.textContent.replace(/^\d+\.\s*/, ""), page, id: h.id, words: title });
    for (const l of p.querySelectorAll("label[for], legend")) {
      if (l.closest(".find")) continue;
      const field = l.closest(".field, .check");
      const help = field && field.querySelector(".help");
      const key = field && field.querySelector(".more code");
      if (!l.id) l.id = "lbl-" + (l.htmlFor || Math.random().toString(36).slice(2, 8));
      findIndex.push({ kind: "Setting", label: l.childNodes[0].textContent.trim(), page, id: l.id, key: key ? key.textContent : "", words: title + " " + (help ? help.textContent : "") });
    }
  }
}

let findSel = -1, findHits = [];

function renderFind() {
  const q = $("find").value.trim().toLowerCase();
  const list = $("find-list");
  if (!q) {
    list.hidden = true;
    $("find").setAttribute("aria-expanded", "false");
    return;
  }
  const terms = q.split(/\s+/);
  const score = (e) => {
    const lab = e.label.toLowerCase(), all = (lab + " " + e.words + " " + (e.key || "")).toLowerCase();
    if (!terms.every((t) => all.includes(t))) return -1;
    return (lab.startsWith(q) ? 0 : lab.includes(q) ? 1 : 2) * 3 + { Page: 0, Section: 1, Setting: 2 }[e.kind];
  };
  findHits = findIndex.map((e) => [score(e), e]).filter(([s]) => s >= 0).sort((a, b) => a[0] - b[0]).slice(0, 8).map(([, e]) => e);
  findSel = findHits.length ? 0 : -1;
  list.replaceChildren(...(findHits.length ? findHits.map((e, i) => {
    const li = el("li", "find-hit");
    li.id = "fh-" + i;
    li.setAttribute("role", "option");
    li.append(el("span", "fh-l", e.label));
    const where = el("span", "fh-w", e.kind === "Page" ? "Page" : $("p-" + e.page).dataset.title);
    li.append(where);
    if (e.key) li.append(el("code", "fh-k", e.key));
    li.addEventListener("mousedown", (ev) => { ev.preventDefault(); go(e); });
    return li;
  }) : [el("li", "find-none", "Nothing matches “" + $("find").value.trim() + "”.")]));
  list.hidden = false;
  $("find").setAttribute("aria-expanded", "true");
  markFind();
}

function markFind() {
  [...$("find-list").children].forEach((li, i) => li.setAttribute("aria-selected", i === findSel ? "true" : "false"));
  if (findSel >= 0) $("find").setAttribute("aria-activedescendant", "fh-" + findSel);
  else $("find").removeAttribute("aria-activedescendant");
}

function go(e) {
  $("find").value = "";
  renderFind();
  $("find").blur();
  const h = "#" + e.page + (e.id ? "/" + e.id : "");
  if (location.hash === h) route();
  else location.hash = h;
}

function closeMenu() {
  document.body.classList.remove("menu-open");
  $("menu").setAttribute("aria-expanded", "false");
}

function wireNav() {
  buildIndex();
  $("find").addEventListener("input", renderFind);
  $("find").addEventListener("blur", () => setTimeout(() => {
    $("find-list").hidden = true;
    $("find").setAttribute("aria-expanded", "false");
  }, 100));
  $("find").addEventListener("focus", renderFind);
  $("find").addEventListener("keydown", (ev) => {
    if (ev.key === "ArrowDown" || ev.key === "ArrowUp") {
      if (!findHits.length) return;
      ev.preventDefault();
      findSel = (findSel + (ev.key === "ArrowDown" ? 1 : -1) + findHits.length) % findHits.length;
      markFind();
    } else if (ev.key === "Enter") {
      ev.preventDefault();
      if (findHits[findSel]) go(findHits[findSel]);
    } else if (ev.key === "Escape") {
      $("find").value = "";
      renderFind();
      $("find").blur();
      closeMenu();
    }
  });
  document.addEventListener("keydown", (ev) => {
    const typing = /^(INPUT|SELECT|TEXTAREA)$/.test(document.activeElement.tagName);
    if ((ev.key === "k" && (ev.metaKey || ev.ctrlKey)) || (ev.key === "/" && !typing)) {
      if (signedOut) return;
      ev.preventDefault();
      document.body.classList.add("menu-open");
      $("menu").setAttribute("aria-expanded", "true");
      $("find").focus();
      $("find").select();
    } else if (ev.key === "Escape" && document.body.classList.contains("menu-open")) {
      closeMenu();
      $("menu").focus();
    }
  });
  if (!/Mac|iPhone|iPad/.test(navigator.platform)) $("find-keys").textContent = "Ctrl K";

  $("menu").addEventListener("click", () => {
    const open = !document.body.classList.contains("menu-open");
    document.body.classList.toggle("menu-open", open);
    $("menu").setAttribute("aria-expanded", String(open));
  });

  for (const b of document.querySelectorAll(".qm")) {
    b.addEventListener("click", () => {
      const more = $(b.getAttribute("aria-controls"));
      const open = b.getAttribute("aria-expanded") !== "true";
      b.setAttribute("aria-expanded", String(open));
      more.hidden = !open;
    });
  }

  window.addEventListener("hashchange", route);
}

async function start() {
  wire();
  const params = new URLSearchParams(location.search);
  if (params.get("login") === "expired") {
    history.replaceState(null, "", "/");
    showSignin("That sign-in link was already used or has expired. Links work once, for 15 minutes.");
    return;
  }
  try {
    const [view, health] = await Promise.all([api("GET", "/v1/settings"), api("GET", "/v1/health")]);
    state.view = view;
    state.settings = view.settings;
    state.health = health;
  } catch (e) {
    if (!signedOut) setConn("off", "Companion not running");
    if (!signedOut) showSignin("Can't reach the companion. Start it with `maple-badger serve`, then run `maple-badger ui`.");
    return;
  }
  $("signin").hidden = true;
  $("app").hidden = false;
  document.body.classList.add("in");
  route();
  renderRestart();
  renderHealth();
  renderAgents();
  renderTailnet();
  renderAskCLI();
  renderStatusCLI();
  await Promise.all([loadPorts().catch(() => {}), loadProjects().catch(() => {}), loadBadge().catch(() => {}), loadHooks().catch(() => {}), loadLive().catch(() => {}), loadMuted().catch(() => {}), loadLogin().catch(() => {})]);
  // Cards above a linked section grow once their data arrives; land on the section again.
  const t = location.hash.split("/")[1];
  if (t && $(t)) $(t).scrollIntoView({ block: "start" });
  setInterval(refreshHealth, 5000);
}

start();
