// The setup page of Jarvis for this computer: AgentPair (step 1 of 2), AgentReady (step 2 of 2)
// and, once set up, AgentSettings (docs/SIMPLE-SETUP.md). It talks only to the agent that served
// it, with relative URLs (the page's own path carries the per-launch secret). Text from the
// server goes into the page as text, never as HTML.
"use strict";

const $ = (id) => document.getElementById(id);
const $$ = (sel) => document.querySelectorAll(sel);
const show = (el, on) => { (typeof el === "string" ? $(el) : el).hidden = !on; };

let state = null;
let finished = false;
let busy = false;
let micUntil = 0;
let typing = false;   // "Not your home?": the address form, no picking by itself
let autoPair = "";    // the server a code was asked for by itself (once per server)
let signinOpen = false;
let whoOpen = false;

async function api(path, body) {
  const opts = body === undefined
    ? { method: "GET", cache: "no-store" }
    : { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) };
  let resp;
  try {
    resp = await fetch("api/" + path, opts);
  } catch (e) {
    throw new Error("This page lost touch with Jarvis on this computer. If you closed it, open it again from the Jarvis menu.");
  }
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) throw new Error(data.error || "Something went wrong (" + resp.status + ").");
  return data;
}

function setError(id, msg) {
  const el = $(id);
  el.textContent = msg || "";
  show(el, !!msg);
}

function setText(id, text) {
  $(id).textContent = text || "";
  show(id, !!text);
}

// --- the browser extension's store buttons ---

function browserFamily() {
  const ua = navigator.userAgent;
  if (/Firefox\//.test(ua)) return "firefox";
  if (/(Chrome|Chromium|Edg)\//.test(ua)) return "chrome";
  return "";
}

function storeLink(kind, stores, primary) {
  const s = stores[kind];
  const a = document.createElement("a");
  a.className = "store" + (primary ? "" : " secondary");
  a.target = "_blank";
  a.rel = "noopener noreferrer";
  const name = kind === "firefox" ? "Firefox" : "Chrome";
  a.href = s.published ? s.url : stores.help;
  a.textContent = "Add to " + name + (s.published ? "" : " (coming soon)");
  return a;
}

function renderBrowsers(stores) {
  const fam = browserFamily() || "chrome";
  for (const main of $$("[data-browser]")) main.replaceChildren(storeLink(fam, stores, false));
  for (const all of $$("[data-browser-others]")) {
    all.replaceChildren(storeLink("chrome", stores, false), storeLink("firefox", stores, false));
  }
  const unpublished = !stores.firefox.published || !stores.chrome.published;
  for (const note of $$("[data-browser-note]")) {
    note.textContent = unpublished ? "The browser extension isn't in the stores yet: the button opens help for now." : "";
    show(note, unpublished);
  }
}

// --- which screen ---

// Not joined: AgentPair. Joined on this page: AgentReady. Opened again once set up: AgentSettings.
function viewOf(s) {
  if (!s.joined) return "pair";
  return s.join.mode ? "ready" : "settings";
}

function render(s) {
  state = s;
  if (finished) return;
  const view = viewOf(s);
  show("pair-view", view === "pair");
  show("ready-view", view === "ready");
  show("settings-view", view === "settings");
  $("kicker").textContent = view === "pair" ? "Jarvis for this computer · step 1 of 2"
    : view === "ready" ? "Jarvis for this computer · step 2 of 2" : "Jarvis for this computer";
  if (view === "pair") renderPair(s);
  else {
    renderBrowsers(s.stores);
    renderWho(s);
    renderVoice(s);
    renderHelp(s);
    if (view === "ready") renderReady(s);
    else renderSettingsView(s);
  }
}

// --- AgentPair ---

function whereText(where) {
  if (where === "this computer") return "On this computer";
  if (where === "network") return "On your Wi-Fi";
  return "At the address you typed";
}

function renderPair(s) {
  const j = s.join;
  const picked = !!s.server;
  $("pair-title").textContent = picked ? "Found your Jarvis" : "Find your Jarvis";
  show("server-chosen", picked);
  show("server-pick", !picked);
  show("server-form", !picked && (typing || !$("server-none").hidden));
  show("server-search", !picked);
  if (picked) {
    $("server-name").textContent = s.server.name || s.server.url;
    $("server-where").textContent = whereText(s.server.where);
  }
  show("server-change", picked && j.state !== "confirm_household" && j.state !== "choose_household");

  renderWho(s);
  show("who-pair", picked && !!s.who_uses);
  show("join", picked);
  if (!picked) return;

  const confirming = j.state === "confirm_household";
  const choosing = j.state === "choose_household";
  const waiting = j.state === "waiting";
  const failed = j.state === "failed";
  if (waiting || confirming || choosing) signinOpen = false;
  show("signin-form", signinOpen && !choosing);
  show("join-code", waiting && !signinOpen);
  show("join-confirm", confirming);
  show("household-form", choosing);
  show("join-getting", j.state === "" && !signinOpen && autoPair !== s.server.url);
  show("join-retry", (failed || j.state === "") && !signinOpen && !busy && autoPair === s.server.url);
  if (waiting) {
    const src = "api/pair/qr.svg?c=" + encodeURIComponent(j.code);
    if ($("qr").getAttribute("src") !== src) $("qr").src = src;
    $("qr").alt = "Code for the Jarvis app: " + j.code;
    $("code").textContent = j.code;
    $("code-name").textContent = s.computer;
    const m = Math.floor(j.expires_in / 60), sec = String(j.expires_in % 60).padStart(2, "0");
    $("code-left").textContent = "The code works for " + m + ":" + sec + ".";
  }
  if (confirming) {
    $("confirm-household").textContent = j.household;
    const by = [j.approved_by ? "Approved by " + j.approved_by : "", j.room ? "room: " + j.room : ""].filter(Boolean);
    setText("confirm-by", by.join(", "));
  }
  if (choosing && $("household-list").childElementCount === 0) {
    j.households.forEach((h, i) => {
      const li = document.createElement("li");
      const label = document.createElement("label");
      const r = document.createElement("input");
      r.type = "radio"; r.name = "household"; r.value = h.id; r.checked = i === 0;
      label.append(r, document.createTextNode(" " + h.name));
      li.append(label);
      $("household-list").append(li);
    });
  }
  if (!choosing) $("household-list").replaceChildren();
  setError("join-error", failed ? j.error : "");
  // A code is asked for once per server by itself; after that, "Show a new code".
  if (j.state === "" && !signinOpen && autoPair !== s.server.url) {
    if (busy) { setTimeout(() => render(state), 50); return; } // the action that picked the server is finishing
    autoPair = s.server.url;
    act(async () => render(await api("pair", {})), "join-error");
  }
}

// --- "Who uses this computer?" (both screens) ---

function renderWho(s) {
  if (!s.who_uses) { show($$("[data-row=who]")[0], false); return; }
  const v = s.who_uses.value || "me"; // unset is "Just me"
  for (const r of $$("input[data-who]")) r.checked = r.value === v;
  $("who-now").textContent = v === "family" ? "The whole family" : "Just me";
  show($$("[data-row=who]")[0], true);
  show("who-settings", whoOpen);
  $("who-change").setAttribute("aria-expanded", String(whoOpen));
}

// --- listening, the microphone ---

function renderVoice(s) {
  for (const row of $$("[data-row=listen]")) show(row, !!s.voice);
  for (const sw of $$("input[data-voice]")) sw.checked = !!(s.voice && s.voice.on);
  for (const st of $$("[data-voice-state]")) st.textContent = s.voice && s.voice.on ? "On" : "Off";
  for (const b of $$("#ready-view .mic-test")) show(b, s.mic);
  show($$("[data-row=mic]")[0], s.mic);
}

async function micLoop() {
  const bars = $$(".mic-bar"), meters = $$(".meter");
  if (finished || Date.now() > micUntil) {
    bars.forEach((b) => { b.style.width = "0"; });
    meters.forEach((m) => show(m, false));
    $$(".mic-test").forEach((b) => { b.textContent = b.closest("#ready-view") ? "Test mic" : "Test"; });
    micUntil = 0;
    return;
  }
  try {
    const r = await api("mic");
    setError("mic-error", r.error);
    setError("ready-error", r.error);
    bars.forEach((b) => { b.style.width = Math.round(r.level * 100) + "%"; });
    if (r.error) micUntil = 0;
  } catch (e) {
    setError("mic-error", e.message);
    micUntil = 0;
  }
  setTimeout(micLoop, 120);
}

// --- "Help on this computer": computer control, and what the OS must allow for it ---

// helpOn: Jarvis may help here (always, where computer control has no switch).
function helpOn(s) {
  return s.computer_control ? s.computer_control.on : true;
}

// helpReady: Jarvis may help, and every permission it needs is given.
function helpReady(s) {
  const perms = (s.permissions || []).every((p) => p.status === "granted");
  const portal = !s.portal || s.portal.allowed;
  return helpOn(s) && perms && portal;
}

function renderHelp(s) {
  const has = !!s.computer_control || (s.permissions && s.permissions.length > 0) || !!s.portal;
  for (const row of $$("[data-row=help]")) show(row, has);
  if (!has) return;
  const on = helpOn(s);
  const ready = helpReady(s);
  for (const st of $$("[data-help-state]")) {
    st.textContent = ready ? "On" : on ? "Needs your OK" : "Off";
    st.classList.toggle("ok", ready);
  }
  for (const sub of $$("[data-help-sub]")) {
    sub.textContent = ready ? "Allowed · asks before anything risky" : on ? "Your computer still has to allow it: see below."
      : "Open apps, type and click for you. Always asks before anything risky.";
  }
  for (const sw of $$("input[data-help-switch]")) { sw.checked = on; show(sw.closest("label"), !!s.computer_control); }
  for (const b of $$("[data-help-allow]")) show(b, !on);
  for (const box of $$("[data-perm-box]")) {
    const need = on && !ready;
    show(box, need);
    if (need) fillPermissions(box, s);
  }
}

// fillPermissions lists what the OS must still allow, in plain words, each with its button.
function fillPermissions(box, s) {
  const list = document.createElement("ul");
  list.className = "perms";
  for (const p of s.permissions || []) {
    const ok = p.status === "granted";
    const li = document.createElement("li");
    const dot = document.createElement("span");
    dot.className = "dot" + (ok ? " ok" : "");
    dot.textContent = ok ? "✓" : "";
    dot.setAttribute("role", "img");
    dot.setAttribute("aria-label", ok ? "allowed" : "not allowed yet");
    const label = document.createElement("strong");
    label.textContent = p.why || p.label;
    const action = document.createElement("span");
    if (!ok && p.how) {
      const code = document.createElement("code");
      code.textContent = p.how;
      action.append(code);
    } else if (!ok) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "secondary";
      b.textContent = p.status === "denied" ? "Open Settings" : "Allow";
      b.addEventListener("click", () => act(() => api("permission", { id: p.id }), errorTarget()));
      action.append(b);
    } else {
      action.className = "muted";
      // macOS gives the running agent this grant only when it starts again.
      action.textContent = p.restart ? "Allowed: restart Jarvis to use it" : "Allowed";
    }
    const why = document.createElement("span");
    why.className = "why";
    why.textContent = p.how ? "Run this once in a terminal. Only Jarvis restarts." : "Shown as " + p.label + " in your computer's settings.";
    li.append(dot, label, action, why);
    list.append(li);
  }
  if (s.portal) {
    const li = document.createElement("li");
    const dot = document.createElement("span");
    dot.className = "dot" + (s.portal.allowed ? " ok" : "");
    dot.textContent = s.portal.allowed ? "✓" : "";
    dot.setAttribute("role", "img");
    dot.setAttribute("aria-label", s.portal.allowed ? "allowed" : "not allowed yet");
    const label = document.createElement("strong");
    label.textContent = "Type what you dictate";
    const action = document.createElement("span");
    const why = document.createElement("span");
    why.className = "why";
    if (s.portal.allowed) {
      action.className = "muted";
      action.textContent = "Allowed";
    } else if (s.portal.available) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "secondary";
      b.textContent = "Allow";
      b.addEventListener("click", () => act(async () => {
        why.textContent = "Your desktop is asking now. Choose Allow (it may say Share), and keep \"remember\" on.";
        render(await api("portal", {}));
      }, errorTarget()));
      action.append(b);
    } else {
      why.textContent = "Your desktop can't allow this right now: " + s.portal.why;
    }
    li.append(dot, label, action, why);
    list.append(li);
  }
  box.replaceChildren(list);
}

function errorTarget() {
  return state && viewOf(state) === "ready" ? "ready-error" : "settings-view-error";
}

// --- AgentReady ---

function renderReady(s) {
  $("ready-intro").textContent = s.os === "darwin"
    ? "Turn on what you want. Your Mac will ask you to allow each one."
    : "Turn on what you want. Your computer may ask you to allow some of them.";
  setText("join-warning", s.join.warning);
  const family = s.who_uses && s.who_uses.value === "family";
  show($$("#ready-view [data-row=voices]")[0], family);
}

// --- AgentSettings ---

function renderSettingsView(s) {
  // The address is technical: it is under Advanced (the node keeps no household name).
  const listening = s.voice && s.voice.on ? " · listening for \"Hey Jarvis\"" : "";
  $("status-line").textContent = "Connected to your Jarvis" + listening;
  show("not-running", !s.running);
  $("adv-server").textContent = s.server ? s.server.url : "";
  $("logs").textContent = s.logs || "";
  show("logs-block", !!s.logs);
  show("remove-open", s.can_remove && $("remove-confirm").hidden);
}

// --- servers ---

async function refreshServers() {
  try {
    const r = await api("servers");
    const list = $("server-list");
    list.replaceChildren();
    for (const s of r.servers) {
      const li = document.createElement("li");
      const b = document.createElement("label");
      const radio = document.createElement("input");
      radio.type = "radio";
      radio.name = "server";
      radio.addEventListener("change", () => pickServer(s.url));
      const where = document.createElement("span");
      where.className = "where";
      where.textContent = whereText(s.where);
      b.append(radio, document.createTextNode(" " + (s.name || s.url)), where);
      li.append(b);
      list.append(li);
    }
    show("server-searching", r.searching);
    show("server-none", !r.searching && r.servers.length === 0);
    show("server-form", typing || (!r.searching && r.servers.length === 0));
    // Defaults are chosen for the person: the one Jarvis found is used without asking.
    if (!r.searching && r.servers.length === 1 && !typing && state && !state.server) pickServer(r.servers[0].url);
    if (r.searching) setTimeout(refreshServers, 800);
  } catch (e) {
    setError("server-error", e.message);
  }
}

async function pickServer(url) {
  setError("server-error", "");
  await act(async () => render(await api("server", { url })), "server-error");
}

// --- actions ---

async function act(fn, errId) {
  if (busy) return;
  busy = true;
  try {
    await fn();
  } catch (e) {
    setError(errId, e.message);
  } finally {
    busy = false;
  }
}

async function poll() {
  if (finished) return;
  try {
    render(await api("state"));
    setError("fatal", "");
  } catch (e) {
    setError("fatal", e.message);
  }
  setTimeout(poll, document.hidden ? 10000 : 2000);
}

function finish(title, text) {
  finished = true;
  for (const v of $$(".view")) show(v, false);
  $("finished-title").textContent = title;
  $("finished-text").textContent = text;
  show("finished", true);
}

function wire() {
  $("server-search").addEventListener("click", () => act(async () => {
    await api("servers/search", {});
    show("server-searching", true);
    refreshServers();
  }, "server-error"));
  $("server-form").addEventListener("submit", (e) => {
    e.preventDefault();
    pickServer($("server-address").value);
  });
  // "Not your home? Type its address": drop the code on screen and the server, then the form.
  $("server-change").addEventListener("click", () => act(async () => {
    typing = true;
    signinOpen = false;
    if (state.join.state === "waiting") await api("pair/cancel", {});
    render(await api("server/forget", {}));
    show("server-form", true);
    $("server-address").focus();
    refreshServers();
  }, "server-error"));
  $("join-retry").addEventListener("click", () => act(async () => render(await api("pair", {})), "join-error"));
  $("confirm-yes").addEventListener("click", () => act(async () => render(await api("pair/confirm", {})), "join-error"));
  $("confirm-no").addEventListener("click", () => act(async () => render(await api("pair/cancel", {})), "join-error"));
  $("join-signin").addEventListener("click", () => {
    setError("join-error", "");
    signinOpen = true;
    render(state);
    $("email").focus();
  });
  $("signin-back").addEventListener("click", () => act(async () => {
    signinOpen = false;
    render(await api("pair", {}));
  }, "join-error"));
  $("signin-form").addEventListener("submit", (e) => {
    e.preventDefault();
    const pw = $("password");
    act(async () => {
      try {
        render(await api("signin", { email: $("email").value, password: pw.value }));
      } finally {
        pw.value = "";
      }
    }, "join-error");
  });
  $("household-form").addEventListener("submit", (e) => {
    e.preventDefault();
    const r = document.querySelector('input[name="household"]:checked');
    if (!r) return;
    act(async () => render(await api("signin/household", { household_id: r.value })), "join-error");
  });
  for (const r of $$("input[data-who]")) {
    r.addEventListener("change", () => act(async () => render(await api("who", { who: r.value })),
      viewOf(state) === "pair" ? "join-error" : "settings-view-error"));
  }
  $("who-change").addEventListener("click", () => { whoOpen = !whoOpen; render(state); });
  for (const sw of $$("input[data-voice]")) {
    sw.addEventListener("change", () => act(async () => render(await api("voice", { on: sw.checked })), errorTarget()));
  }
  for (const b of $$(".mic-test")) {
    b.addEventListener("click", () => {
      if (micUntil) { micUntil = 0; return; }
      micUntil = Date.now() + 30000;
      b.textContent = "Stop";
      show(b.parentElement.querySelector(".meter"), true);
      micLoop();
    });
  }
  // Allow: Jarvis may help here; the OS's own permissions are then listed under the row.
  for (const b of $$("[data-help-allow]")) {
    b.addEventListener("click", () => act(async () => {
      render(await api("computer", { on: true }));
    }, errorTarget()));
  }
  for (const sw of $$("input[data-help-switch]")) {
    sw.addEventListener("change", () => act(async () => render(await api("computer", { on: sw.checked })), errorTarget()));
  }
  $("secrets-open").addEventListener("click", () => {
    const open = $("secrets-step").hidden;
    show("secrets-step", open);
    $("secrets-open").setAttribute("aria-expanded", String(open));
  });
  $("start-now").addEventListener("click", () => act(async () => { await api("restart", {}); render(await api("state")); }, "settings-view-error"));
  $("restart").addEventListener("click", () => act(async () => {
    $("restart-result").textContent = "Restarting…";
    try {
      await api("restart", {});
      $("restart-result").textContent = "Jarvis restarted.";
    } catch (e) {
      $("restart-result").textContent = "";
      throw e;
    }
  }, "settings-view-error"));
  $("done").addEventListener("click", () => act(async () => {
    await api("done", {});
    const listening = state && state.voice && state.voice.on;
    finish("You're all set", "Jarvis is running on this computer." + (listening ? " Say \"Hey Jarvis\" to start." : "") +
      " You can close this tab. To come back here, choose Set up / Settings… in the Jarvis menu (the shield icon).");
  }, "ready-error"));
  $("remove-open").addEventListener("click", () => { show("remove-confirm", true); show("remove-open", false); });
  $("remove-no").addEventListener("click", () => { show("remove-confirm", false); show("remove-open", true); });
  $("remove-yes").addEventListener("click", () => act(async () => {
    $("remove-yes").disabled = true;
    try {
      const r = await api("remove", { confirm: "remove" });
      finish("Removed", "Jarvis was removed from this computer. " + (r.note || ""));
    } finally {
      $("remove-yes").disabled = false;
    }
  }, "remove-error"));
}

// The agent serves icon.png only when it has icon bytes; without them the image is a 404, so it
// goes rather than showing a broken-image box.
function dropMissingIcon() {
  const icon = $("icon");
  if (icon.complete && !icon.naturalWidth) icon.remove();
  else icon.addEventListener("error", () => icon.remove());
}

async function start() {
  dropMissingIcon();
  wire();
  if (location.hash === "#advanced") $("advanced").open = true; // settings search opens it unfolded (S8)
  try {
    render(await api("state"));
  } catch (e) {
    setError("fatal", e.message);
  }
  if (state && !state.joined && !state.server) {
    api("servers/search", {}).then(refreshServers).catch((e) => setError("server-error", e.message));
  }
  setTimeout(poll, 2000);
}

start();
