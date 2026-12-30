// The add-ons' passwords, keys and choices, kept on this computer by the running agent: the same
// parts and words as an add-on's Secrets page (docs/SETUP-PARITY.md, build item 3), here for when
// jarvisd can't be reached. A sensitive value never comes back to the page.
"use strict";
let secretsView = null;
let secretsPatch = {};
function secretsDirty() {
  const dirty = Object.keys(secretsPatch).length > 0;
  $("secrets-save").disabled = !dirty;
  $("secrets-reload").textContent = dirty ? "Discard changes and reload" : "Reload";
}
function secretChanged(s, value) {
  if (value === (s.is_sensitive ? "" : (s.value || ""))) delete secretsPatch[s.key];
  else secretsPatch[s.key] = value;
  secretsDirty(); $("secrets-result").textContent = "";
}
// A setup guide is whatever the package wrote: text, a list of steps, or {title, description,
// steps, url}. Shown as text only.
// A package's setup_guide is Markdown: the little the guides use (headings, lists, bold,
// italics, code, https links) built as DOM nodes, never innerHTML.
function mdInline(text) {
  const out = [];
  const re = /\*\*(.+?)\*\*|`([^`]+)`|\[([^\]]+)\]\((https:\/\/[^)\s]+)\)|\*([^*]+)\*/g;
  let last = 0, m;
  while ((m = re.exec(text))) {
    if (m.index > last) out.push(document.createTextNode(text.slice(last, m.index)));
    let el;
    if (m[1] !== undefined) { el = document.createElement("strong"); el.append(...mdInline(m[1])); }
    else if (m[2] !== undefined) { el = document.createElement("code"); el.textContent = m[2]; }
    else if (m[3] !== undefined) { el = document.createElement("a"); el.href = m[4]; el.target = "_blank"; el.rel = "noopener noreferrer"; el.textContent = m[3]; }
    else { el = document.createElement("em"); el.textContent = m[5]; }
    out.push(el); last = re.lastIndex;
  }
  if (last < text.length) out.push(document.createTextNode(text.slice(last)));
  return out;
}
function mdBlock(block) {
  if (!block) return [];
  const lines = block.split("\n");
  const item = /^\s*(?:[-*]|\d+\.)\s+/;
  if (lines.every(l => item.test(l))) {
    const list = document.createElement(/^\s*\d+\./.test(lines[0]) ? "ol" : "ul");
    for (const l of lines) { const li = document.createElement("li"); li.append(...mdInline(l.replace(item, ""))); list.append(li); }
    return [list];
  }
  const h = /^#{1,6}\s+(.*)$/.exec(lines[0]);
  if (h) {
    const el = document.createElement("h4"); el.append(...mdInline(h[1]));
    return [el, ...mdBlock(lines.slice(1).join("\n").trim())];
  }
  const p = document.createElement("p");
  p.append(...mdInline(lines.map(l => l.replace(/^>\s?/, "")).join(" ")));
  return [p];
}
// guideButton opens the package's guide in a dialog, so a long guide doesn't push the fields away.
function guideButton(name, guide) {
  const dlg = document.createElement("dialog");
  dlg.className = "guide";
  const head = document.createElement("div"); head.className = "guide-head";
  const title = document.createElement("h2"); title.textContent = name + ": where to get these";
  const close = document.createElement("button"); close.type = "button"; close.className = "secondary"; close.textContent = "Close";
  close.addEventListener("click", () => dlg.close());
  head.append(title, close);
  const body = document.createElement("div"); body.className = "guide-body";
  body.append(...guideNodes(guide));
  dlg.append(head, body);
  dlg.addEventListener("click", e => { if (e.target === dlg) dlg.close(); }); // a click outside it
  const open = document.createElement("button"); open.type = "button"; open.className = "link"; open.textContent = "Where to get these";
  open.addEventListener("click", () => dlg.showModal());
  const wrap = document.createElement("div"); wrap.className = "guide-open";
  wrap.append(open, dlg);
  return wrap;
}

function guideNodes(g) {
  const out = [];
  if (typeof g === "string") {
    for (const block of g.split(/\n\s*\n/)) out.push(...mdBlock(block.trim()));
  } else if (Array.isArray(g)) {
    const ol = document.createElement("ol");
    for (const step of g) {
      const li = document.createElement("li");
      if (typeof step === "string") li.textContent = step;
      else if (step && typeof step === "object") li.append(...guideNodes(step));
      ol.append(li);
    }
    out.push(ol);
  } else if (g && typeof g === "object") {
    if (g.title) { const p = document.createElement("p"); const b = document.createElement("strong"); b.textContent = g.title; p.append(b); out.push(p); }
    for (const k of ["description", "text", "body"]) if (typeof g[k] === "string") out.push(...guideNodes(g[k]));
    if (Array.isArray(g.steps)) out.push(...guideNodes(g.steps));
    const url = g.url || g.link;
    if (typeof url === "string" && /^https:\/\//i.test(url)) {
      const a = document.createElement("a"); a.href = url; a.target = "_blank"; a.rel = "noopener noreferrer";
      a.textContent = g.link_text || url; const p = document.createElement("p"); p.append(a); out.push(p);
    }
  }
  return out;
}
function secretInput(s, id) {
  let input;
  const choices = s.enum_values?.length ? s.enum_values
    : ["bool", "boolean"].includes((s.value_type || "").toLowerCase()) ? ["true", "false"] : null;
  if (choices) {
    input = document.createElement("select");
    const none = document.createElement("option"); none.value = ""; none.textContent = "Not set"; input.append(none);
    for (const v of choices) { const o = document.createElement("option"); o.value = v; o.textContent = v; input.append(o); }
    input.value = s.value || "";
  } else {
    input = document.createElement("input");
    input.type = s.is_sensitive ? "password" : ["int", "integer", "float", "number"].includes((s.value_type || "").toLowerCase()) ? "number" : "text";
    if (input.type === "number") input.step = "any";
    input.autocomplete = s.is_sensitive ? "new-password" : "off";
    input.spellcheck = false;
    input.value = s.is_sensitive ? "" : (s.value || "");
    if (s.is_sensitive && s.is_set) input.placeholder = "Type a new one to change it";
  }
  input.id = id; input.name = s.key; input.dataset.key = s.key;
  input.addEventListener(choices ? "change" : "input", () => {
    secretChanged(s, input.value);
    // A preset fills the package's other fields for that choice (a provider's server names).
    const preset = s.presets?.[input.value];
    if (preset) for (const [k, v] of Object.entries(preset)) {
      const other = $("secrets-fields").querySelector(`[data-key="${CSS.escape(k)}"]`);
      const spec = secretsView.packages.flatMap(p => p.secrets).find(x => x.key === k);
      if (other && spec) { other.value = v; secretChanged(spec, v); }
    }
  });
  return input;
}
function renderSecrets(view) {
  secretsView = view;
  secretsPatch = {};
  const root = $("secrets-fields");
  root.replaceChildren();
  show("secrets-stopped", !view.running);
  show("secrets-none", view.running && !view.packages.length);
  show("secrets-no-k2", view.running && view.packages.length > 0 && !view.has_k2);
  for (const pkg of view.packages) {
    const section = document.createElement("fieldset");
    section.className = "settings-group";
    const legend = document.createElement("legend");
    legend.textContent = pkg.name;
    section.append(legend);
    if (pkg.setup_guide) section.append(guideButton(pkg.name, pkg.setup_guide));
    let part = "";
    for (const s of [...pkg.secrets.filter(x => x.is_sensitive), ...pkg.secrets.filter(x => !x.is_sensitive)]) {
      const heading = s.is_sensitive ? "Passwords and keys" : "Choices";
      if (heading !== part) {
        const h = document.createElement("h3"); h.textContent = part = heading; section.append(h);
      }
      const id = "secret-" + s.key;
      const row = document.createElement("div");
      row.className = "row";
      const head = document.createElement("div");
      head.className = "secret-head";
      const label = document.createElement("label");
      label.htmlFor = id;
      label.textContent = (s.friendly_name || s.key) + (s.required ? " (required)" : "");
      const state = document.createElement("span");
      state.className = "secret-state" + (s.is_set ? " set" : "");
      state.textContent = s.is_set ? "Set" : "";
      head.append(label, state);
      const input = secretInput(s, id);
      const line = document.createElement("div");
      line.className = "inline";
      line.append(input);
      if (s.is_set) {
        const clear = document.createElement("button");
        clear.type = "button"; clear.className = "link danger"; clear.textContent = "Remove";
        clear.setAttribute("aria-label", "Remove " + (s.friendly_name || s.key));
        clear.addEventListener("click", () => {
          secretsPatch[s.key] = ""; input.value = ""; state.textContent = "Removed when you save"; state.className = "secret-state";
          secretsDirty();
        });
        line.append(clear);
      }
      row.append(head, line);
      if (s.description) {
        const help = document.createElement("p"); help.id = id + "-help"; help.className = "muted"; help.textContent = s.description;
        input.setAttribute("aria-describedby", help.id); row.append(help);
      }
      section.append(row);
    }
    if (pkg.personal) {
      const p = document.createElement("p"); p.className = "muted";
      p.textContent = "Only for you: " + (pkg.personal === 1 ? "1 more setting is" : pkg.personal + " more settings are")
        + " each person's own. Set yours on this add-on's page in Jarvis, under Add-ons.";
      section.append(p);
    }
    root.append(section);
  }
  show("secrets-loading", false); show("secrets-form", view.packages.length > 0);
  secretsDirty();
}
async function loadSecrets() {
  setError("secrets-error", "");
  try { renderSecrets(await api("secrets")); }
  catch(e) { show("secrets-loading", false); setError("secrets-error", e.message); }
}
document.addEventListener("DOMContentLoaded", () => {
  $("secrets-form").addEventListener("submit", async e => {
    e.preventDefault();
    if (!Object.keys(secretsPatch).length) return;
    const controls = $("secrets-form").querySelectorAll("input,select,button");
    controls.forEach(el => { el.disabled = true; });
    setError("secrets-error", "");
    try {
      renderSecrets(await api("secrets", {secrets: secretsPatch}));
      $("secrets-result").textContent = "Saved on this computer.";
    } catch(e) { setError("secrets-error", e.message); }
    finally { $("secrets-form").querySelectorAll("input,select,button").forEach(el => { el.disabled = false; }); secretsDirty(); }
  });
  $("secrets-reload").addEventListener("click", loadSecrets);
  void loadSecrets();
});
