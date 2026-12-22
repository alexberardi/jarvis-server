// The packages' secrets (accounts, keys, options), kept on this computer by the running agent.
// The phone's app sees the same values. A sensitive value never comes back to the page.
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
function guideNodes(g) {
  const out = [];
  if (typeof g === "string") {
    for (const para of g.split(/\n\s*\n/)) { const p = document.createElement("p"); p.textContent = para.trim(); out.push(p); }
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
    if (s.is_sensitive && s.is_set) input.placeholder = "Saved. Type a new value to replace it.";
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
    if (pkg.setup_guide) {
      const det = document.createElement("details");
      const sum = document.createElement("summary"); sum.textContent = "How to set this up";
      det.append(sum, ...guideNodes(pkg.setup_guide));
      det.open = !pkg.secrets.some(s => s.is_set);
      section.append(det);
    }
    for (const s of pkg.secrets) {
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
      state.textContent = s.is_set ? "Set" : "Not set";
      head.append(label, state);
      const input = secretInput(s, id);
      const line = document.createElement("div");
      line.className = "inline";
      line.append(input);
      if (s.is_set) {
        const clear = document.createElement("button");
        clear.type = "button"; clear.className = "link danger"; clear.textContent = "Clear";
        clear.setAttribute("aria-label", "Clear " + (s.friendly_name || s.key));
        clear.addEventListener("click", () => {
          secretsPatch[s.key] = ""; input.value = ""; state.textContent = "Will be cleared"; state.className = "secret-state";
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
      p.textContent = pkg.personal === 1 ? "1 personal setting is set by each person in the Jarvis app."
        : pkg.personal + " personal settings are set by each person in the Jarvis app.";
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
      $("secrets-result").textContent = "Saved on this computer. The Jarvis app sees the same values.";
    } catch(e) { setError("secrets-error", e.message); }
    finally { $("secrets-form").querySelectorAll("input,select,button").forEach(el => { el.disabled = false; }); secretsDirty(); }
  });
  $("secrets-reload").addEventListener("click", loadSecrets);
  void loadSecrets();
});
