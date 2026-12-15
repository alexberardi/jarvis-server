// Copied verbatim from internal/agent/browser/extension/background.js (TestPageScriptMatchesTheExtension
// fails when they drift): the element layer, run in an isolated world of the server browser's pages.

// snapCollect lists this frame's visible interactive elements (the snapshot command; snapCommit
// then stamps the ones kept). Names follow what a person reads: aria-labelledby, aria-label, the
// <label>, placeholder, title, then the text. Values are left out for password, card and
// one-time-code fields. The elements stay in this extension's isolated world (__jarvisSnap), out
// of the page's reach, so act finds the very element even if the page copies a ref attribute.
function snapCollect(gen, max, viewport) {
  const NAME_MAX = 120;
  const SEL = "button, input, select, textarea, [contenteditable], a[href], summary, [role]";
  const ROLES = new Set(["button", "link", "checkbox", "radio", "switch", "tab", "menuitem", "menuitemcheckbox",
    "menuitemradio", "option", "combobox", "textbox", "searchbox", "listbox", "slider", "spinbutton", "treeitem"]);
  const INPUT_ROLE = { checkbox: "checkbox", radio: "radio", range: "slider", number: "spinbutton", search: "searchbox",
    button: "button", submit: "button", reset: "button", image: "button", file: "button", color: "button" };
  const clean = (s) => String(s ?? "").replace(/\s+/g, " ").trim();
  const short = (s) => {
    s = clean(s);
    return s.length > NAME_MAX ? s.slice(0, NAME_MAX - 1) + "…" : s;
  };
  const visible = (el) => (typeof el.checkVisibility === "function" ? el.checkVisibility({ visibilityProperty: true }) : true) && el.getClientRects().length > 0;
  const onScreen = (el) => {
    const r = el.getBoundingClientRect();
    return r.width > 0 && r.height > 0 && r.bottom > 0 && r.right > 0 && r.top < innerHeight && r.left < innerWidth;
  };
  const typeOf = (el) => (el.localName === "input" ? (el.getAttribute("type") || "text").toLowerCase() : el.localName);
  const isField = (el) => ["input", "select", "textarea"].includes(el.localName) || el.isContentEditable;
  const textOf = (id) => {
    const e = document.getElementById(id);
    return e ? e.textContent : "";
  };
  const roleOf = (el) => {
    const r = (el.getAttribute("role") || "").trim().split(/\s+/)[0].toLowerCase();
    if (ROLES.has(r)) return r;
    switch (el.localName) {
      case "a":
        return el.hasAttribute("href") ? "link" : "";
      case "button":
      case "summary":
        return "button";
      case "select":
        return el.multiple || el.size > 1 ? "listbox" : "combobox";
      case "textarea":
        return "textbox";
      case "input": {
        const t = typeOf(el);
        return t === "hidden" ? "" : INPUT_ROLE[t] ?? "textbox";
      }
    }
    return el.isContentEditable && !(el.parentElement && el.parentElement.isContentEditable) ? "textbox" : "";
  };
  const nameOf = (el) => {
    const by = (el.getAttribute("aria-labelledby") || "").split(/\s+/).filter(Boolean).map(textOf).join(" ");
    const out = [by, el.getAttribute("aria-label")];
    if (el.labels) for (const l of el.labels) out.push(l.textContent);
    const wrap = el.closest("label");
    if (wrap) out.push(wrap.textContent);
    out.push(el.getAttribute("placeholder"), el.getAttribute("title"));
    if (!isField(el)) out.push(el.innerText ?? el.textContent, el.querySelector("img[alt]")?.getAttribute("alt"));
    if (el.localName === "input" && INPUT_ROLE[typeOf(el)] === "button") out.push(el.value, el.getAttribute("alt"));
    return short(out.map(clean).find(Boolean) || "");
  };
  // Small nearby context helps distinguish repeated controls. Read text nodes from only the
  // nearest semantic container; avoid innerText (layout) and skip editable subtrees so drafts
  // never leak into selection context. Cache by container because many controls share a row.
  const contextCache = new WeakMap();
  const contextLimit = 200;
  const SMALL_BLOCK = 400; // characters of text in a block small enough to be one card or group
  const blockText = (parent) => {
    let text = contextCache.get(parent);
    if (text === undefined) {
      const walker = document.createTreeWalker(parent, NodeFilter.SHOW_TEXT);
      const chunks = [];
      let size = 0;
      let visited = 0;
      for (let node = walker.nextNode(); node && visited < 40 && size < contextLimit; node = walker.nextNode()) {
        visited++;
        const owner = node.parentElement;
        if (!owner || owner.closest("input, textarea, select, [contenteditable]:not([contenteditable=false]), [role=textbox], [aria-hidden=true], [hidden], [inert], script, style, noscript")) continue;
        if (!visible(owner)) continue; // display:none or visibility:hidden (A8)
        const chunk = clean(node.nodeValue);
        if (!chunk) continue;
        const part = chunk.slice(0, contextLimit - size);
        chunks.push(part);
        size += part.length + 1;
      }
      text = clean(chunks.join(" ")).slice(0, contextLimit);
      contextCache.set(parent, text);
    }
    return text;
  };
  const contextOf = (el) => {
    let parent = el.parentElement;
    for (let depth = 0; parent && depth < 6; depth++, parent = parent.parentElement) {
      if (!parent.matches("article, li, fieldset, blockquote, [role=article], [role=group], [role=listitem], [role=comment], [role=row]")) continue;
      const text = blockText(parent);
      if (text && text !== nameOf(el)) return short(text);
      return "";
    }
    // No semantic container: a small block built of divs (a listing's card, a labelled pair of
    // fields) still says which "max" a field is and what a listing costs. Craigslist's three
    // unlabelled min/max pairs and priceless listing links, 2026-11-17.
    parent = el.parentElement;
    // A block of only punctuation ("-" between two fields, "$ – $", a gallery's dots) says
    // nothing: the label is one block further up (Craigslist's gallery view, 2026-11-17).
    for (let depth = 0; parent && depth < 4 && parent.textContent.length <= SMALL_BLOCK; depth++, parent = parent.parentElement) {
      const text = blockText(parent);
      if (/[\p{L}\p{N}]/u.test(text) && text !== nameOf(el)) return short(text);
    }
    return "";
  };
  // targetOf is a link's destination, or "" when it is over TARGET_MAX UTF-8 bytes (computeruse.TargetMax):
  // dropped here, never cut (a cut URL points elsewhere), so one huge data: URL can't push the
  // snapshot past the native message cap (A9). A string longer than the limit is over it in bytes.
  const TARGET_MAX = 2048;
  const targetOf = (el, role) => {
    if (role !== "link") return "";
    const href = (el.localName === "a" ? el : el.closest("a[href]"))?.href || "";
    if (href.length > TARGET_MAX) return "";
    let bytes = 0;
    for (const ch of href) {
      const c = ch.codePointAt(0);
      bytes += c < 0x80 ? 1 : c < 0x800 ? 2 : c < 0x10000 ? 3 : 4;
    }
    return bytes > TARGET_MAX ? "" : href;
  };
  // positionOf is where the element's centre sits in the viewport, one of nine labels; "" when the
  // centre is off screen, or in a subframe (its viewport isn't the page's: not mapped yet).
  const positionOf = (el) => {
    if (window.top !== window) return "";
    const r = el.getBoundingClientRect();
    const x = (r.left + r.width / 2) / Math.max(innerWidth, 1);
    const y = (r.top + r.height / 2) / Math.max(innerHeight, 1);
    if (!(x >= 0 && x <= 1 && y >= 0 && y <= 1)) return "";
    const horizontal = x < 1 / 3 ? "left" : x > 2 / 3 ? "right" : "center";
    const vertical = y < 1 / 3 ? "top" : y > 2 / 3 ? "bottom" : "middle";
    return `${vertical}-${horizontal}`;
  };
  const secret = (el) => {
    const t = typeOf(el);
    const auto = (el.getAttribute("autocomplete") || "").toLowerCase().split(/\s+/);
    return t === "password" || t === "hidden" || auto.some((a) => a.startsWith("cc-") || a === "one-time-code");
  };
  const valueOf = (el) => {
    if (secret(el)) return undefined;
    if (el.localName === "select") return short([...el.selectedOptions].map((o) => o.label || o.text).join(", "));
    if (el.localName === "textarea") return short(el.value);
    if (el.localName === "input") {
      const t = typeOf(el);
      return t === "checkbox" || t === "radio" || INPUT_ROLE[t] === "button" ? undefined : short(el.value);
    }
    if (el.isContentEditable) return short(el.innerText);
    return undefined;
  };
  const stateOf = (el) => {
    const a = (n) => el.getAttribute(n) === "true";
    const s = [];
    if ((el.localName === "input" && el.checked) || a("aria-checked")) s.push("checked");
    if (el.disabled || a("aria-disabled")) s.push("disabled");
    if (a("aria-expanded") || (el.localName === "summary" && el.parentElement?.open)) s.push("expanded");
    if (a("aria-selected") || (el.localName === "option" && el.selected)) s.push("selected");
    if (el.required || a("aria-required")) s.push("required");
    return s;
  };

  for (const el of document.querySelectorAll("[data-jarvis-ref]")) el.removeAttribute("data-jarvis-ref");
  const pending = [];
  const elements = [];
  // Over the cap, what is on screen is kept before what is not, in page order all the same: a
  // menu a site appends to the end of a long page (Craigslist's sort list, after 400 listing
  // links) was cut off, and opening it "changed nothing" (2026-11-17).
  let found = [...document.querySelectorAll(SEL)].filter(
    (el) => roleOf(el) && visible(el) && !el.closest("[aria-hidden=true], [inert]") && (!viewport || onScreen(el)));
  if (found.length > max) {
    const keep = new Set(found.filter(onScreen).slice(0, max));
    for (const el of found) {
      if (keep.size >= max) break;
      keep.add(el);
    }
    found = found.filter((el) => keep.has(el));
  }
  for (const el of found) {
    const role = roleOf(el);
    pending.push(el);
    const e = { k: pending.length, role, name: nameOf(el), type: typeOf(el), autocomplete: clean(el.getAttribute("autocomplete")), state: stateOf(el) };
    // Both snapshot kinds: voice targeting and computer tasks (ELEMENT-LAYER-WORK.md §2).
    const context = contextOf(el);
    const position = positionOf(el);
    const target = targetOf(el, role);
    if (context) e.context = context;
    if (position) e.position = position;
    if (target) e.target = target;
    // Voice target snapshots only need names and context; don't read drafts from visible fields.
    if (!viewport) {
      const v = valueOf(el);
      if (v) e.value = v;
    }
    elements.push(e);
  }
  const token = Math.random().toString(36).slice(2) + Date.now().toString(36);
  globalThis.__jarvisSnap = { gen, token, pending, refs: null };
  return { token, url: location.href, title: document.title, elements };
}

// snapCommit stamps the elements the snapshot kept with data-jarvis-ref="<gen>.<n>"; commit maps
// each frame's token to its [offset, keep].
function snapCommit(gen, commit) {
  const s = globalThis.__jarvisSnap;
  if (!s || s.gen !== gen || !s.pending) return { ok: false };
  const [offset, keep] = commit[s.token] || [0, 0];
  const refs = new Map();
  s.pending.forEach((el, i) => {
    if (i >= keep) return;
    el.setAttribute("data-jarvis-ref", gen + "." + (offset + i + 1));
    refs.set(offset + i + 1, el);
  });
  s.pending = null;
  s.refs = refs;
  return { ok: true, count: refs.size };
}

// actDo does op on ref n of snapshot gen in this frame. Typing goes through execCommand so
// frameworks see input events, with the native value setter as the fallback (fieldAct's writer).
function actDo(gen, n, op, value, keys, submit) {
  const s = globalThis.__jarvisSnap;
  const el = s?.refs && s.gen === gen ? s.refs.get(n) : null;
  if (!el || !el.isConnected || el.ownerDocument !== document) return { error: "the element is no longer on the page; take a new snapshot", code: "stale_ref" };
  const TEXTY = new Set(["", "text", "email", "search", "tel", "url", "password", "number"]);
  const DATEY = new Set(["date", "time", "datetime-local", "month", "week"]);
  const KEY_CODES = { Enter: 13, Escape: 27, Tab: 9, ArrowLeft: 37, ArrowUp: 38, ArrowRight: 39, ArrowDown: 40 };
  const norm = (x) => String(x ?? "").toLowerCase().replace(/\s+/g, " ").trim();
  const type = el.localName === "input" ? (el.getAttribute("type") || "").toLowerCase() : "";
  const role = (el.getAttribute("role") || "").toLowerCase();
  if ((el.disabled || el.getAttribute("aria-disabled") === "true") && op !== "focus" && op !== "scroll_into_view") {
    return { error: "that element is disabled", code: "disabled" };
  }
  el.scrollIntoView({ block: "center", behavior: "instant" });
  switch (op) {
    case "press":
      el.click();
      break;
    case "focus":
      el.focus();
      break;
    case "scroll_into_view":
      break;
    case "set_value": {
      if (el.localName === "input" && type === "password") {
        return { error: "that is a password field: Jarvis doesn't type passwords there; the user enters it", code: "password_field" };
      }
      const dateLike = el.localName === "input" && DATEY.has(type);
      const editable = el.localName === "textarea" || (el.localName === "input" && TEXTY.has(type)) || el.isContentEditable || dateLike;
      if (!editable || el.readOnly) return { error: "that element isn't a text field", code: "invalid_argument" };
      el.focus();
      if (dateLike) {
        // No typing into a date picker's segments: its value is set whole ("2026-11-01").
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(el, value);
        el.dispatchEvent(new Event("input", { bubbles: true }));
        el.dispatchEvent(new Event("change", { bubbles: true }));
        break;
      }
      if (el.isContentEditable) {
        const r = document.createRange();
        r.selectNodeContents(el);
        const sel = window.getSelection();
        sel.removeAllRanges();
        sel.addRange(r);
      } else {
        el.select();
      }
      let ok = false;
      try {
        ok = value ? document.execCommand("insertText", false, value) : document.execCommand("delete", false);
      } catch {}
      if (!ok) {
        if (el.isContentEditable) {
          el.textContent = value;
        } else {
          const proto = el.localName === "textarea" ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
          Object.getOwnPropertyDescriptor(proto, "value").set.call(el, value);
        }
        el.dispatchEvent(new Event("input", { bubbles: true }));
        el.dispatchEvent(new Event("change", { bubbles: true }));
      }
      break;
    }
    case "select": {
      if (el.localName !== "select") return { error: "select works on a drop-down list; press the option instead", code: "invalid_argument" };
      const want = norm(value);
      const opts = [...el.options];
      const o = opts.find((x) => norm(x.label || x.text) === want) ?? opts.find((x) => norm(x.getAttribute("value")) === want);
      if (!o) {
        const have = opts.slice(0, 20).map((x) => (x.label || x.text).trim()).join("; ");
        return { error: `no option ${JSON.stringify(String(value).slice(0, 60))}; the options are: ${have}`, code: "not_found" };
      }
      if (o.disabled) return { error: "that option is disabled", code: "disabled" };
      el.focus();
      o.selected = true; // in a single-choice list, unselects the rest
      el.dispatchEvent(new Event("input", { bubbles: true }));
      el.dispatchEvent(new Event("change", { bubbles: true }));
      break;
    }
    case "check": {
      const box = type === "checkbox" || type === "radio";
      if (!box && !["checkbox", "radio", "switch", "menuitemcheckbox", "menuitemradio"].includes(role)) {
        return { error: "check works on a checkbox, radio button or switch", code: "invalid_argument" };
      }
      const want = !/^(false|off|0|no|unchecked)$/i.test(String(value).trim());
      const now = box ? el.checked : el.getAttribute("aria-checked") === "true";
      if (now !== want) {
        if (!want && (type === "radio" || role === "radio" || role === "menuitemradio")) {
          return { error: "a radio button can't be unchecked; check another one", code: "invalid_argument" };
        }
        el.click();
      }
      break;
    }
    case "keys": {
      el.focus();
      for (const k of keys) {
        const target = document.activeElement || el;
        const init = { key: k, code: k, keyCode: KEY_CODES[k], which: KEY_CODES[k], bubbles: true, cancelable: true };
        target.dispatchEvent(new KeyboardEvent("keydown", init));
        if (k === "Enter") target.dispatchEvent(new KeyboardEvent("keypress", init));
        target.dispatchEvent(new KeyboardEvent("keyup", init));
      }
      break;
    }
    default:
      return { error: "unknown op", code: "invalid_argument" };
  }
  let submitted = false;
  if (op === "set_value" && submit) {
    const form = el.form || el.closest("form");
    if (form && typeof form.requestSubmit === "function") {
      form.requestSubmit();
      submitted = "form";
    } else {
      for (const type of ["keydown", "keypress", "keyup"]) {
        el.dispatchEvent(new KeyboardEvent(type, { key: "Enter", code: "Enter", keyCode: 13, which: 13, bubbles: true, cancelable: true }));
      }
      submitted = "enter_key";
    }
  }
  return { done: op, submitted };
}

// robotCheck is whether the page shows a CAPTCHA (reCAPTCHA, hCaptcha, Cloudflare's Turnstile or
// its "Just a moment" interstitial): Jarvis's own browser hands those to the member.
function robotCheck() {
  const sel = 'iframe[src*="recaptcha"], iframe[src*="hcaptcha.com"], iframe[src*="challenges.cloudflare.com"], ' +
    '.g-recaptcha, .h-captcha, .cf-turnstile, #challenge-form, #cf-challenge-running';
  return { captcha: !!document.querySelector(sel) };
}

// extractText returns the page's visible text, main content first, never form-field values.
function extractText(maxChars) {
  const SKIP = new Set(["script", "style", "noscript", "template", "svg", "canvas", "iframe", "object", "embed",
    "input", "textarea", "select", "option", "datalist", "head", "audio", "video"]);
  const BLOCK = new Set(["p", "div", "li", "ul", "ol", "h1", "h2", "h3", "h4", "h5", "h6", "tr", "table", "section",
    "article", "main", "header", "footer", "nav", "aside", "blockquote", "pre", "figure", "figcaption", "dt", "dd",
    "dl", "form", "fieldset", "details", "summary", "hr", "br", "td", "th"]);
  let root = document.body;
  let rootName = "body";
  for (const s of ["main", "[role=main]", "article"]) {
    const el = document.querySelector(s);
    if (el && (el.textContent || "").trim().length >= 500) {
      root = el;
      rootName = s === "[role=main]" ? "main" : s;
      break;
    }
  }
  if (!root) return { title: document.title, text: "", truncated: false, root: "none" };
  const visible = (el) => (typeof el.checkVisibility === "function" ? el.checkVisibility({ visibilityProperty: true }) : true);
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT, {
    acceptNode(node) {
      if (node.nodeType === Node.TEXT_NODE) return NodeFilter.FILTER_ACCEPT;
      const el = node;
      if (SKIP.has(el.localName) || el.isContentEditable || el.hidden || el.getAttribute("aria-hidden") === "true" || !visible(el)) {
        return NodeFilter.FILTER_REJECT;
      }
      return NodeFilter.FILTER_ACCEPT;
    },
  });
  const parts = [];
  let n = 0;
  let truncated = false;
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    if (node.nodeType === Node.TEXT_NODE) {
      const s = node.nodeValue.replace(/\s+/g, " ");
      if (!s) continue;
      parts.push(s);
      n += s.length;
    } else if (BLOCK.has(node.localName)) {
      parts.push("\n");
    }
    if (n > maxChars + 200) {
      truncated = true;
      break;
    }
  }
  let text = parts.join("").replace(/ *\n\s*/g, "\n").replace(/ {2,}/g, " ").trim();
  if (text.length > maxChars) {
    text = text.slice(0, maxChars);
    truncated = true;
  }
  return { title: document.title, text, truncated, root: rootName };
}
