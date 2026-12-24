"use strict";
let KEY = "";
const $ = (s, el = document) => el.querySelector(s);
const app = $("#app");
const KINDS = ["Other", "Videos", "Pictures", "Audio", "Documents", "Archives", "Programs & games"];
let env = { os: "windows", disks: [], places: [], sep: "\\" };
let st = null;       // last status of the scan
let turn = 0;        // counts page changes, so a late answer can't undo a newer one
let view = "start";  // start | reading | map | dups | blur | review
let win = () => env.os === "windows";
let BIN = () => (win() ? "Recycle Bin" : "Trash");

// ---- helpers ----
function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "class") el.className = v;
    else if (k === "style") el.style.cssText = v;
    else el.setAttribute(k, v === true ? "" : v);
  }
  for (const c of kids.flat()) if (c != null && c !== false) el.append(c);
  return el;
}
function icon(name, cls = "i") {
  const s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  s.setAttribute("class", cls); s.setAttribute("aria-hidden", "true");
  const u = document.createElementNS("http://www.w3.org/2000/svg", "use");
  u.setAttribute("href", "#i-" + name); s.append(u);
  if (name === "cross") { s.setAttribute("viewBox", "0 0 100 100"); s.setAttribute("preserveAspectRatio", "none"); }
  return s;
}
async function api(path, body) {
  const r = await fetch("/api/" + path, {
    method: body ? "POST" : "GET", headers: { "X-Key": KEY }, body: body ? JSON.stringify(body) : undefined });
  return r.json();
}
function size(n) {
  const b = win() ? 1024 : 1000, u = ["bytes", "KB", "MB", "GB", "TB"];
  let i = 0; while (n >= b * 0.9995 && i < 4) { n /= b; i++; }
  return (i === 0 ? n.toLocaleString() : n.toLocaleString(undefined, { maximumFractionDigits: n < 10 ? 1 : 0 })) + "\u00a0" + (i === 0 && n === 1 ? "byte" : u[i]);
}
const num = (n) => n.toLocaleString();
const many = (n, one, more) => num(n) + "\u00a0" + (n === 1 ? one : more || one + "s");
const day = (ms) => new Date(ms).toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
function ago(ms) {
  const d = (Date.now() - ms) / 864e5;
  if (d < 1) return "today"; if (d < 2) return "yesterday"; if (d < 60) return many(Math.floor(d), "day") + " ago";
  if (d < 730) return many(Math.floor(d / 30.4), "month") + " ago"; return many(Math.floor(d / 365), "year") + " ago";
}
let toastT;
function toast(t) { const el = $("#toast"); el.textContent = t; el.classList.add("on"); clearTimeout(toastT); toastT = setTimeout(() => el.classList.remove("on"), 4200); }
const WHY = () => ({
  system: win() ? "Part of Windows, so it can't be deleted from here." : "Part of the system, so it can't be deleted from here.",
  apps: win() ? "Installed program. Remove it in Windows Settings, under Apps." : "Installed program. Remove it with your software manager.",
  appdata: "Settings and caches that belong to your apps. Clean them from inside the app.",
  library: "Managed by a game launcher. Uninstall it there.",
  userdir: "One of your main folders. Open it and pick what's inside.",
  cloud: "Online only. It takes no space on this PC.",
  denied: "Couldn't be read, so what's inside is unknown.",
  root: "This is what you scanned. Open it and pick what's inside.",
  holds: "Something inside is protected. Open it and pick items one by one.",
  last: "That's the only copy left unmarked. Keep at least one here.",
  gone: "It's already gone.",
});
function tip(e, title, ...lines) {
  const t = $("#tip"); t.replaceChildren(h("b", null, title), ...lines.filter(Boolean).map((l) => h("span", null, l))); t.hidden = false;
  const r = t.getBoundingClientRect();
  t.style.left = Math.min(e.clientX + 14, innerWidth - r.width - 8) + "px";
  t.style.top = (e.clientY + 18 + r.height > innerHeight ? e.clientY - r.height - 10 : e.clientY + 18) + "px";
}
const untip = () => { $("#tip").hidden = true; };
const thumb = (i, big) => `/api/thumb?k=${KEY}&scan=${st.id}&i=${i}${big ? "&big=1" : ""}`;
const ext = (n) => { const i = n.lastIndexOf("."); return i > 0 && n.length - i < 7 ? n.slice(i + 1).toUpperCase() : "FILE"; };
function shot(f, onclick) {
  const el = h(onclick ? "button" : "div", { class: "shot", onclick, "aria-label": onclick ? "Look at " + f.n : null });
  if (f.d) el.append(icon("folder"));
  else if (f.v) el.append(h("img", { src: thumb(f.i), alt: "", loading: "lazy", onerror(e) { e.target.replaceWith(ext(f.n)); } }));
  else el.append(ext(f.n));
  return el;
}

// ---- marking ----
async function setMark(ids, on, src) {
  const r = await api("mark", { ids, on, src });
  if (r.error) return false;
  st.marks = r.marks; drawSide();
  if (r.refused.length) toast(WHY()[r.refused[0].why] || "That can't be marked.");
  return r.refused.length < ids.length;
}
function markBox(f, src, after) {
  if (f.l) return h("span", { class: "lock", title: WHY()[f.l], role: "img", "aria-label": WHY()[f.l] }, icon("lock"));
  if (f.x === 2) return h("button", { class: "mark with", role: "checkbox", "aria-checked": "true", title: "Goes with its folder", disabled: true }, icon("cross", ""));
  const b = h("button", { class: "mark", role: "checkbox", "aria-checked": f.x ? "true" : "false", title: "Mark for review", "aria-label": "Mark " + f.n + " for review",
    async onclick(e) {
      e.stopPropagation();
      const on = !f.x;
      if (await setMark([f.i], on, src)) { f.x = on ? 1 : 0; b.setAttribute("aria-checked", String(on)); after && after(f); }
    } }, icon("cross", ""));
  return b;
}
const showBtn = (f) => h("button", { class: "icon", title: win() ? "Show in File Explorer" : "Show in file manager", "aria-label": "Show " + f.n + " in its folder",
  async onclick(e) { e.stopPropagation(); const r = await api("reveal", { id: f.i }); if (r.error) toast(r.error); } }, icon("show"));

function ask(title, text, warns, yes, cls = "go") {
  return new Promise((done) => {
    const d = $("#ask"); let ok = false;
    d.replaceChildren(h("p", { class: "big" }, title), h("p", { class: "ash" }, text),
      h("ul", { hidden: !warns.length }, warns.map((w) => h("li", null, w))),
      h("div", { class: "acts" }, h("button", { class: "btn", autofocus: true, onclick: () => d.close() }, "Cancel"),
        h("button", { class: "btn " + cls, onclick() { ok = true; d.close(); } }, yes)));
    d.onclose = () => done(ok); d.showModal();
  });
}

// ---- start ----
const chosen = new Map(); // path -> label
let extra = [];
let minDup = "102400";
async function drawStart(refresh = true) {
  view = "start"; turn++;
  if (refresh) env = await api("start");
  const there = new Set([...env.disks, ...env.places].map((p) => p.path).concat(extra));
  for (const p of chosen.keys()) if (!there.has(p)) chosen.delete(p); // an unplugged drive
  if (!chosen.size && env.disks.length) chosen.set(env.disks[0].path, 1);
  const pick = (path, ...kids) => {
    const b = h("button", { class: "pick", "aria-pressed": String(chosen.has(path)), title: path, onclick() {
      chosen.has(path) ? chosen.delete(path) : chosen.set(path, 1); b.setAttribute("aria-pressed", String(chosen.has(path))); go.disabled = !chosen.size; } }, kids);
    return b;
  };
  const add = (p) => { if (p) { if (!extra.includes(p)) extra.push(p); chosen.clear(); chosen.set(p, 1); drawStart(false); } };
  const input = h("input", { placeholder: win() ? "C:\\Users\\you\\Pictures" : "/home/you/Pictures", "aria-label": "Folder path", spellcheck: "false",
    onkeydown(e) { if (e.key === "Enter") add(input.value.trim()); } });
  const go = h("button", { class: "btn main", disabled: !chosen.size, async onclick() {
    go.disabled = true;
    const r = await api("scan", { roots: [...chosen.keys()], minDup: +minDup });
    if (r.error) { toast(r.error); go.disabled = false; return; }
    app.replaceChildren(); st = null; map.id = 0; map.data = null; map.kind = -1; dups.kind = -1; await poll(); } }, "Start X-ray");
  app.replaceChildren(h("main", { class: "start" }, h("div", null,
    h("h1", null, "What should I X-ray?"),
    h("p", { class: "lede" }, "See what fills your disk, find files you have twice, and spot blurry photos. Nothing is deleted until you've looked it over and said yes."),
    h("h2", null, "Whole disks"),
    h("div", { class: "disks" }, env.disks.map((d) => pick(d.path,
      h("div", { class: "t" }, icon("disk"), h("span", null, (d.label || (d.usb ? "USB drive" : "Local disk")) + (d.path === "/" ? "" : " (" + d.path.replace(/\\$/, "") + ")"))),
      h("div", { class: "gauge" }, h("i", { style: `width:${100 * (1 - d.free / d.total)}%` })),
      h("div", { class: "d num" }, `${size(d.total - d.free)} used, ${size(d.free)} free`)))),
    h("h2", null, "Or just some folders"),
    h("div", { class: "places" }, env.places.concat(extra.map((p) => ({ name: p, path: p }))).map((p) => pick(p.path, h("div", { class: "t" }, icon("folder"), h("span", null, p.name)))),
      env.picker ? h("button", { class: "btn", async onclick(e) { const b = e.currentTarget; b.disabled = true; const r = await api("pick", {}); b.disabled = false; if (r.error) { env.picker = false; await drawStart(false); toast(r.error + ". Type the path instead."); } else add(r.path); } }, "Choose a folder…") : null),
    env.picker ? null : h("div", { class: "path" }, input, h("button", { class: "btn", onclick: () => add(input.value.trim()) }, "Add folder")),
    h("div", { class: "goer" }, go, st && st.ready ? h("button", { class: "btn", onclick: () => openDir(map.id) }, "Back to results") : null, h("label", { class: "ash" }, "Skip duplicates smaller than ",
      h("select", { onchange(e) { minDup = e.target.value; } }, [["1", "nothing"], ["102400", "100 KB"], ["1048576", "1 MB"], ["10485760", "10 MB"]].map(([v, t]) =>
        h("option", { value: v, selected: v === minDup }, t))))),
    h("p", { class: "foot" }, `Works offline. Your files never leave this PC. Version ${env.version}`))));
}

// ---- reading ----
function drawReading() {
  if (view !== "reading") {
    view = "reading";
    const cells = [[2, 4, 30, 92], [33, 4, 22, 44], [33, 52, 22, 44], [56, 4, 26, 60], [56, 68, 26, 28], [83, 4, 15, 30], [83, 38, 15, 26], [83, 68, 15, 28]];
    app.replaceChildren(h("main", { class: "reading" },
      h("div", { class: "film", "aria-hidden": "true" }, cells.map(([x, y, w, ht]) => h("i", { style: `left:${x}%;top:${y}%;width:${w}%;height:${ht}%` })), h("b")),
      h("div", { class: "big num", id: "rs" }), h("p", { class: "num", id: "rf" }), h("p", { class: "cur", id: "rc" }),
      h("button", { class: "btn", async onclick() { clearTimeout(timer); round++; await api("stop", {}); st = null; drawStart(); } }, "Stop")));
  }
  $("#rs").textContent = size(st.bytes);
  $("#rf").textContent = `${many(st.files, "file")} in ${many(st.folders, "folder")} so far`;
  $("#rc").textContent = st.current;
}

// ---- shell ----
function shell(name, ...kids) {
  view = name; turn++; untip();
  if (!$(".shell")) app.replaceChildren(h("div", { class: "shell" }, h("nav", { class: "side", "aria-label": "Sections" }), h("main", { class: "view" })));
  $(".view").replaceChildren(...kids);
  drawSide();
}
function drawSide() {
  const side = $(".side"); if (!side || !st) return;
  const pct = (p) => (p.total ? Math.floor((100 * p.done) / p.total) : 0);
  const prog = (p) => (p.state < 2 ? h("span", { class: "bar" }, h("i", { style: `width:${pct(p)}%` })) : null);
  const blurN = st.blur.levels[0] + st.blur.levels[1];
  const item = (name, ic, title, sub, p, has) => h("button", { class: "nav" + (has ? " has" : ""), "data-to": name, "aria-current": view === name ? "page" : null, onclick: () => open(name) },
    h("span", { class: "t" }, icon(ic), title), h("span", { class: "d num" }, sub), p ? prog(p) : null);
  const next = h("nav", null, h("div", { class: "brand" }, h("img", { src: "icon.svg", alt: "" }), "PC X-Ray"),
    item("map", "map", "Disk map", size(st.size)),
    item("dups", "dups", "Duplicates", st.dups.state < 2 ? "Comparing files…" : st.dups.waste ? size(st.dups.waste) + " extra" : "None found", st.dups),
    item("blur", "blur", "Blurry photos", st.blur.state < 2 ? (st.blur.total ? `${num(st.blur.done)} of ${num(st.blur.total)}` : "Checking…") : blurN ? many(blurN, "photo") : "None found", st.blur),
    item("review", "review", "Review", st.marks.count ? `${many(st.marks.count, "item")}, ${size(st.marks.size)}` : "Nothing marked", null, st.marks.count > 0),
    h("div", { class: "end" }, h("div", { class: "p", title: st.roots.join("\n") }, st.roots.length === 1 ? st.roots[0] : many(st.roots.length, "place") + " scanned"),
      h("button", { class: "btn", onclick: again }, "New scan")));
  // Buttons stay in place between updates, or a click that spans one would be lost.
  if (side.dataset.scan !== String(st.id)) { side.replaceChildren(...next.childNodes); side.dataset.scan = st.id; return; }
  for (const b of next.querySelectorAll(".nav")) {
    const old = side.querySelector(`[data-to="${b.dataset.to}"]`);
    old.className = b.className;
    b.hasAttribute("aria-current") ? old.setAttribute("aria-current", "page") : old.removeAttribute("aria-current");
    if (old.innerHTML !== b.innerHTML) old.replaceChildren(...b.childNodes);
  }
}
async function again() {
  if (st.marks.count && !(await ask("Start over?", `You have ${many(st.marks.count, "item")} marked for review. A new scan forgets them. No files are touched.`, [], "Start over", "main"))) return;
  drawStart();
}
function open(name) { $("#toast").classList.remove("on"); ({ map: () => openDir(map.id), dups: drawDups, blur: drawBlur, review: drawReview })[name](); }

// ---- disk map ----
const map = { id: 0, data: null, kind: -1, tab: "here", cells: [], hot: null };
async function openDir(id, from) {
  const mine = ++turn, d = await api("dir?id=" + (id || 0));
  if (d.error || mine !== turn) return;
  map.data = d; map.id = d.id; map.top = null; map.hot = null;
  drawMap(from);
  if (map.tab === "big") loadTop();
}
function drawMap(from) {
  const d = map.data, up = d.trail.length > 1 ? d.trail[d.trail.length - 2] : null;
  const crumbs = [];
  d.trail.forEach((t, i) => { if (i) crumbs.push(h("i", null, "›")); crumbs.push(h("button", { onclick: () => openDir(t.i), title: t.n }, t.n)); });
  let gap = null;
  if (d.disk) {
    const used = d.disk.total - d.disk.free, miss = used - d.size;
    gap = `${size(used)} of ${size(d.disk.total)} is in use. ` + (miss > used * 0.02 ? `${size(miss)} of that isn't shown: ${win() ? "Windows' own hidden storage" : "system storage"}${st.denied ? ` and ${many(st.denied, "folder")} that couldn't be opened` : ""}.` : "");
  } else if (st.denied && d.trail.length === 1) gap = `${many(st.denied, "folder")} couldn't be opened and ${st.denied === 1 ? "isn't" : "aren't"} counted.`;
  const kinds = d.kinds.map((s, k) => [k, s]).filter(([k, s]) => s > 0).sort((a, b) => (a[0] === 0) - (b[0] === 0) || b[1] - a[1]);
  if (map.kind >= 0 && !d.kinds[map.kind]) map.kind = -1;
  const self = d.self, canMark = d.id && d.trail.length > 1 && !(st.roots.length > 1 && d.trail.length === 2);
  shell("map",
    h("header", { class: "head" }, h("div", null, h("div", { class: "trail" }, crumbs), h("p", { class: "num" }, `${size(d.size)} in ${many(d.files, "file")}. `, gap)),
      h("div", { class: "acts" }, up ? h("button", { class: "btn", onclick: () => openDir(up.i) }, icon("up"), "Up") : null,
        canMark ? h("button", { class: "btn", title: self.l ? WHY()[self.l] : null, disabled: !!self.l || self.x === 2, async onclick() { if (await setMark([d.id], !self.x, "space")) openDir(d.id); } }, self.x ? "Unmark this folder" : "Mark this folder") : null)),
    h("div", { class: "chips", role: "group", "aria-label": "Light up a kind of file" }, kinds.map(([k, s]) => h("button", { class: "chip", "aria-pressed": String(map.kind === k), title: "Light these up on the map",
      onclick() { map.kind = map.kind === k ? -1 : k; map.top = null; drawMap(); if (map.tab === "big") loadTop(); } }, h("b", null, KINDS[k]), h("span", { class: "num" }, size(s))))),
    h("div", { class: "split" }, h("div", { class: "mapbox" }, h("canvas", { role: "img", "aria-label": "Map of what fills this folder. The list beside it has the same items." })),
      h("section", { class: "list" }, h("div", { class: "tabs", role: "tablist" },
        [["here", "In this folder"], ["big", "Biggest files"]].map(([t, n]) => h("button", { role: "tab", "aria-selected": String(map.tab === t), onclick() { map.tab = t; drawMap(); if (t === "big" && !map.top) loadTop(); } }, n))),
        h("div", { class: "rows" }))));
  drawRows(); wireMap(from);
}
async function loadTop() {
  const id = map.id, k = map.kind, r = await api(`top?id=${id}&kind=${k}`);
  if (id === map.id && k === map.kind && !r.error) { map.top = r.items; if (view === "map") drawRows(); }
}
const kindShare = (f, k) => (f.d ? (f.s ? f.ks[k] / f.s : 0) : f.k === k ? 1 : 0);
function drawRows() {
  const box = $(".rows"); if (!box) return;
  const d = map.data, big = map.tab === "big";
  let list = big ? map.top : d.items;
  if (!list) { box.replaceChildren(h("div", { class: "empty" }, "Looking…")); return; }
  if (!big && map.kind >= 0) list = list.map((f) => ({ f, w: f.s * kindShare(f, map.kind) })).filter((x) => x.w > 0).sort((a, b) => b.w - a.w).map((x) => x.f);
  const amount = (f) => (!big && map.kind >= 0 ? f.s * kindShare(f, map.kind) : f.s);
  const top = Math.max(1, ...list.map(amount));
  const rows = list.map((f) => {
    const sub = big ? f.p : f.d ? many(f.f, "file") : ago(f.m);
    const row = h("div", { class: "row" + (f.x ? " marked" : ""), "data-i": f.i, onmouseenter: () => heat(f.i), onmouseleave: () => heat(null) },
      h(f.d ? "button" : "div", { class: "m", title: f.n, onclick: f.d ? () => openDir(f.i) : null },
        h("span", { class: "n" }, f.d ? icon("folder") : null, h("span", null, f.n)), h("span", { class: "s", title: big ? f.p : null }, sub),
        h("span", { class: "bar" }, h("i", { style: `width:${Math.max(0.5, (100 * amount(f)) / top)}%` }))),
      showBtn(f), h("span", { class: "z num" }, size(amount(f))),
      markBox(f, "space", () => { row.classList.toggle("marked", !!f.x); syncMark(f); paint(); }));
    return row;
  });
  if (!big && d.restCount) rows.push(h("div", { class: "row ash" }, `${many(d.restCount, "smaller item")}, ${size(d.restSize)}`));
  box.replaceChildren(...(rows.length ? rows : [h("div", { class: "empty" }, "Nothing here.")]));
}
// The same file can be on screen twice, as a list row and as a map cell.
function syncMark(f) { for (const a of map.data.items) { if (a.i === f.i) a.x = f.x; if (a.c) for (const b of a.c) { if (b.i === f.i) b.x = f.x; else if (a.i === f.i && b.x !== 1) b.x = f.x ? 2 : 0; } } }
function heat(i) { map.hot = i; paint(); }

function squarify(items, x, y, w, ht, put) {
  let total = items.reduce((s, f) => s + f.v, 0), i = 0;
  while (i < items.length && w > 0.5 && ht > 0.5) {
    const side = Math.min(w, ht), scale = (w * ht) / total;
    let sum = 0, best = Infinity, j = i;
    for (; j < items.length; j++) {
      const s2 = sum + items[j].v, len = (s2 * scale) / side;
      const worst = Math.max(len / ((items[j].v * scale) / len), (items[i].v * scale) / len / len);
      if (j > i && worst > best) break;
      best = worst; sum = s2;
    }
    const len = Math.min((sum * scale) / side, w >= ht ? w : ht);
    let p = 0;
    for (let k = i; k < j; k++) {
      const l = (items[k].v / sum) * side;
      w >= ht ? put(items[k], x, y + p, len, l) : put(items[k], x + p, y, l, len);
      p += l;
    }
    if (w >= ht) { x += len; w -= len; } else { y += len; ht -= len; }
    total -= sum; i = j;
  }
}
function layout(W, H) {
  const d = map.data, cells = [];
  const usable = (l) => l.filter((f) => f.s > 0).map((f) => ({ f, v: f.s }));
  const items = usable(d.items);
  if (d.restSize) items.push({ f: { i: -1, n: many(d.restCount, "smaller item"), s: d.restSize, ks: [], rest: true }, v: d.restSize });
  squarify(items, 0, 0, W, H, (it, x, y, w, ht) => {
    const c = { f: it.f, x, y, w, h: ht, depth: 0 };
    cells.push(c);
    if (it.f.c && it.f.c.length && w > 56 && ht > 48) {
      c.open = true;
      const kids = usable(it.f.c), rest = it.f.s - kids.reduce((s, k) => s + k.v, 0);
      if (rest > it.f.s * 0.002) kids.push({ f: null, v: rest });
      squarify(kids, x + 4, y + 23, w - 8, ht - 27, (k, x2, y2, w2, h2) => { if (k.f) cells.push({ f: k.f, x: x2, y: y2, w: w2, h: h2, depth: 1, up: c }); });
    }
  });
  return cells;
}
// One hue, dark to bright, like film: the denser the item, the brighter it shows.
const RAMP = [[24, 36, 45], [38, 62, 77], [66, 104, 126], [111, 157, 179], [169, 211, 230], [222, 241, 249]];
function tone(t) {
  t = Math.max(0, Math.min(1, t)) * (RAMP.length - 1);
  const i = Math.min(RAMP.length - 2, Math.floor(t)), k = t - i;
  return RAMP[i].map((v, c) => Math.round(v + (RAMP[i + 1][c] - v) * k));
}
let mapView = { k: 1 };
function wireMap(from) {
  const cv = $(".mapbox canvas"), box = $(".mapbox");
  const fit = () => {
    const r = box.getBoundingClientRect(), dpr = devicePixelRatio || 1;
    if (r.width < 2) return;
    cv.width = Math.round(r.width * dpr); cv.height = Math.round(r.height * dpr);
    map.W = r.width; map.H = r.height; map.cells = layout(r.width, r.height); paint();
  };
  map.ro?.disconnect(); map.ro = new ResizeObserver(fit); map.ro.observe(box);
  const at = (e) => { const r = cv.getBoundingClientRect(), x = e.clientX - r.left, y = e.clientY - r.top;
    let hit = null; for (const c of map.cells) if (x >= c.x && x < c.x + c.w && y >= c.y && y < c.y + c.h) hit = c; return hit; };
  cv.onmousemove = (e) => {
    const c = at(e); if (!c) { untip(); return; }
    cv.style.cursor = c.f.d ? "pointer" : "default";
    if (map.hot !== c.f.i) { heat(c.f.i); $(".row.hot")?.classList.remove("hot"); $(`.row[data-i="${(c.up || c).f.i}"]`)?.classList.add("hot"); }
    const f = c.f, part = map.data.size ? (100 * f.s) / map.data.size : 0;
    tip(e, f.n, `${size(f.s)}, ${part < 0.1 ? "under 0.1" : part.toFixed(1)}% of this view`,
      f.rest ? null : f.d ? many(f.f, "file") : `${KINDS[f.k]}, last changed ${ago(f.m)}`,
      map.kind >= 0 && f.d && f.ks[map.kind] ? `${KINDS[map.kind]}: ${size(f.ks[map.kind])}` : null,
      f.x ? "Marked for review" : f.l && f.l !== "holds" && f.l !== "root" ? WHY()[f.l] : f.d ? "Click to open" : null);
  };
  cv.onmouseleave = () => { untip(); heat(null); $(".row.hot")?.classList.remove("hot"); };
  cv.onclick = (e) => {
    const c = at(e); if (!c || c.f.rest) return;
    if (c.f.d) { openDir(c.f.i, { x: c.x / map.W, y: c.y / map.H, w: c.w / map.W, h: c.h / map.H }); return; }
    if (c.up) { openDir(c.up.f.i, { x: c.up.x / map.W, y: c.up.y / map.H, w: c.up.w / map.W, h: c.up.h / map.H }).then(() => flash(c.f.i)); return; }
    if (map.tab !== "here") { map.tab = "here"; drawMap(); }
    flash(c.f.i);
  };
  mapView = { k: 1 };
  if (from && !matchMedia("(prefers-reduced-motion:reduce)").matches) {
    const t0 = performance.now(); mapView = { k: 0, from };
    const step = (t) => { const k = Math.min(1, (t - t0) / 190); mapView = k < 1 ? { k: 1 - (1 - k) ** 3, from } : { k: 1 }; paint(); if (k < 1 && view === "map") requestAnimationFrame(step); };
    requestAnimationFrame(step);
  }
}
function flash(i) { const r = $(`.row[data-i="${i}"]`); if (r) { r.scrollIntoView({ block: "center" }); $(".row.hot")?.classList.remove("hot"); r.classList.add("hot"); r.querySelector(".mark")?.focus(); } }
function paint() {
  const cv = $(".mapbox canvas"); if (!cv || !map.cells) return;
  const g = cv.getContext("2d"), dpr = devicePixelRatio || 1, { W, H } = map;
  g.setTransform(dpr, 0, 0, dpr, 0, 0); g.clearRect(0, 0, W, H);
  if (mapView.k < 1) { const { k, from: r } = mapView; g.translate(r.x * W * (1 - k), r.y * H * (1 - k)); g.scale(r.w + (1 - r.w) * k, r.h + (1 - r.h) * k); }
  if (!map.cells.length) { g.fillStyle = "#9aabb5"; g.font = "14px Archivo, sans-serif"; g.fillText("This folder is empty.", 12, 26); return; }
  const total = map.data.size || 1;
  for (const c of map.cells) {
    const f = c.f, x = c.x + 1, y = c.y + 1, w = c.w - 2, ht = c.h - 2;
    if (w < 0.6 || ht < 0.6) continue;
    let t = map.kind >= 0 ? (f.rest ? 0 : kindShare(f, map.kind)) * 0.86 : 0.12 + 0.75 * Math.pow(f.s / total, 0.42);
    let col = c.open ? [20, 30, 38] : tone(t);
    if (map.hot === f.i) col = col.map((v) => Math.min(255, v + (c.open ? 16 : 26)));
    g.fillStyle = `rgb(${col})`; g.beginPath(); g.roundRect(x, y, w, ht, Math.min(3, w / 3, ht / 3)); g.fill();
    const bright = (col[0] * 2 + col[1] * 5 + col[2]) / 8 > 118;
    const ink = c.open ? "#c9d6dc" : bright ? "#0b1116" : "#e9eff1";
    if (w > 44 && ht > 17) {
      g.save(); g.beginPath(); g.rect(x, y, w, ht); g.clip(); g.fillStyle = ink; g.textBaseline = "alphabetic";
      if (c.open) { g.font = "600 12.5px Archivo, 'Segoe UI', sans-serif"; g.fillText(clip(g, `${f.n}  `, w - 70), x + 6, y + 15); if (w > 130) { g.textAlign = "right"; g.font = "12px Archivo, 'Segoe UI', sans-serif"; g.fillStyle = "#9aabb5"; g.fillText(size(f.s), x + w - 6, y + 15); g.textAlign = "left"; } }
      else { g.font = (c.depth ? "12px" : "600 13px") + " Archivo, 'Segoe UI', sans-serif"; g.fillText(clip(g, f.n, w - 12), x + 6, y + 15); if (ht > 34) { g.font = "12px Archivo, 'Segoe UI', sans-serif"; g.globalAlpha = 0.8; g.fillText(size(f.s), x + 6, y + 30); } }
      g.restore();
    }
  }
  // Grease-pencil crosses go on top of everything.
  g.strokeStyle = "#ff7a45"; g.lineCap = "round";
  for (const c of map.cells) if (c.f.x === 1 && c.w > 5 && c.h > 5) {
    const p = Math.min(38, c.w * 0.14, c.h * 0.14), x = c.x + p, y = c.y + p, w = c.w - 2 * p, ht = c.h - 2 * p;
    g.lineWidth = Math.max(1.5, Math.min(5, Math.min(c.w, c.h) / 22)); g.beginPath();
    g.moveTo(x, y); g.quadraticCurveTo(x + w * 0.46, y + ht * 0.53, x + w, y + ht);
    g.moveTo(x + w, y); g.quadraticCurveTo(x + w * 0.53, y + ht * 0.46, x, y + ht); g.stroke();
  }
}
function clip(g, s, w) {
  if (w < 12) return ""; if (g.measureText(s).width <= w) return s;
  let a = 0, b = s.length; while (a < b) { const m = (a + b + 1) >> 1; g.measureText(s.slice(0, m) + "…").width <= w ? (a = m) : (b = m - 1); }
  return a > 1 ? s.slice(0, a) + "…" : "";
}

// ---- duplicates ----
const dups = { kind: -1, groups: [], more: false };
async function drawDups() {
  if (st.dups.state < 2) {
    shell("dups", h("div", { class: "empty" }, h("p", { class: "big" }, "Comparing files"),
      h("p", { id: "dp" }, "This reads every file that could be a copy. You can look around the disk map meanwhile.")));
    return;
  }
  await loadDups(0);
}
async function loadDups(from) {
  const keepScroll = from ? $(".scroll")?.scrollTop : 0;
  const mine = ++turn, r = await api(`dups?from=${from}&kind=${dups.kind}`); if (r.error || mine !== turn) return;
  if (!r.total && dups.kind >= 0) { dups.kind = -1; return loadDups(0); }
  dups.groups = from ? dups.groups.concat(r.groups) : r.groups; dups.more = r.more; dups.kinds = r.kinds;
  const d = st.dups;
  if (!d.groups) {
    shell("dups", h("div", { class: "empty" }, h("p", { class: "big" }, "No duplicates found"), h("p", null, d.state === 3 ? "The comparison was stopped before it finished." : "Every file that was checked is one of a kind.")));
    return;
  }
  const rule = (name, label, title) => h("button", { class: "btn", title, async onclick() { const x = await api("dups/pick", { rule: name, kind: dups.kind }); if (x.error) return; st.marks = x.marks; await loadDups(0); if (name !== "none") toast(dups.kind < 0 ? "Extra copies marked. One of each stays." : `Extra copies marked in ${KINDS[dups.kind]}. One of each stays.`); } }, label);
  shell("dups",
    h("header", { class: "head" }, h("div", null, h("h1", null, `${size(d.waste)} in ${many(d.extra, "extra copy", "extra copies")}`),
      h("p", null, "The files in each group have exactly the same contents. Copies inside Windows, programs and game folders are left out because they belong there.".replace("Windows, ", win() ? "Windows, " : "the system, "))),
      h("div", { class: "acts" }, h("span", { class: "ash" }, "Mark extras, keeping the"), rule("best", "Best placed", "Prefers copies outside Downloads and Desktop, without “(1)” or “Copy” in the name"), rule("oldest", "Oldest", "Keeps the copy with the earliest date"), rule("newest", "Newest", "Keeps the copy with the latest date"), rule("none", "Unmark all"))),
    h("div", { class: "chips" }, h("button", { class: "chip", "aria-pressed": String(dups.kind < 0), onclick() { dups.kind = -1; loadDups(0); } }, h("b", null, "All"), h("span", { class: "num" }, num(d.groups))),
      r.kinds.map((n, k) => (n ? h("button", { class: "chip", "aria-pressed": String(dups.kind === k), onclick() { dups.kind = k; loadDups(0); } }, h("b", null, KINDS[k]), h("span", { class: "num" }, num(n))) : null))),
    h("div", { class: "scroll" }, dups.groups.map(groupCard), dups.more ? h("button", { class: "btn more", onclick: () => loadDups(dups.groups.length) }, "Show more") : null));
  if (keepScroll) $(".scroll").scrollTop = keepScroll;
}
function groupCard(g) {
  const names = new Set(g.files.map((f) => f.n)), box = h("div", { style: "min-width:0" });
  const draw = () => {
    const anyMarked = g.files.some((f) => f.x);
    box.replaceChildren(h("h2", { title: g.files[0].n }, g.files[0].n),
      h("div", { class: "sub num" }, h("span", null, `${g.files.length} copies, ${size(g.s)} each`), h("span", null, `${size(g.s * (g.files.length - 1))} to gain`)),
      ...g.files.map((f) => h("div", { class: "copy" + (f.x ? " marked" : "") }, markBox(f, "dups", draw),
        h("span", { class: "w", title: f.p + env.sep + f.n }, names.size > 1 ? f.p + env.sep + f.n : f.p), anyMarked && !f.x ? h("span", { class: "keep" }, "Stays") : null,
        h("span", { class: "date num" }, day(f.m)), showBtn(f))));
  };
  draw();
  const f = g.files[0];
  return h("article", { class: "group" }, shot(f, f.v ? () => look([f], 0, "dups", null) : null), box);
}

// ---- blurry photos ----
const blur = { level: 2, items: [], more: false };
async function drawBlur() {
  if (st.blur.state < 2) {
    shell("blur", h("div", { class: "empty" }, h("p", { class: "big" }, "Checking your photos"), h("p", null, "Each photo is opened and its sharpest details measured. The results show up here when it's done.")));
    return;
  }
  await loadBlur(0);
}
async function loadBlur(from) {
  const keepScroll = from ? $(".scroll")?.scrollTop : 0;
  const mine = ++turn, r = await api(`blur?from=${from}&level=${blur.level}`); if (r.error || mine !== turn) return;
  blur.items = from ? blur.items.concat(r.items) : r.items; blur.more = r.more;
  const L = st.blur.levels, sums = [L[0], L[0] + L[1], L[0] + L[1] + L[2]];
  if (!sums[2]) {
    shell("blur", h("div", { class: "empty" }, h("p", { class: "big" }, "No blurry photos found"), h("p", null, st.blur.state === 3 ? "The check was stopped before it finished." : st.blur.total ? `${many(st.blur.total, "picture")} checked, and all of them look sharp.` : "There were no photos to check in what you scanned.")));
    return;
  }
  const cards = blur.items.map((f, i) => {
    const el = h("div", { class: "frame" + (f.x ? " marked" : "") });
    const s = shot(f, () => look(blur.items, i, "blur", () => el.classList.toggle("marked", !!f.x) || box()));
    s.append(icon("cross", ""));
    let m; const box = () => { const n = markBox(f, "blur", () => el.classList.toggle("marked", !!f.x)); m ? m.replaceWith(n) : null; m = n; return n; };
    el.append(s, box(), h("div", { class: "cap" }, h("span", { title: f.p + env.sep + f.n }, f.n), h("span", { class: "num" }, size(f.s))));
    return el;
  });
  const markAll = async (on) => { await setMark(blur.items.map((f) => f.i), on, "blur"); loadBlur(0); };
  shell("blur",
    h("header", { class: "head" }, h("div", null, h("h1", null, sums[blur.level - 1] ? many(sums[blur.level - 1], ["very blurry photo", "blurry photo", "blurry or soft photo"][blur.level - 1]) : "None this blurry"),
      h("p", null, "Blurriest first. The app can't tell a mistake from a blur you wanted, so look before you mark. Click a photo to see it large.")),
      h("div", { class: "acts" }, h("div", { class: "seg", role: "radiogroup", "aria-label": "How blurry" }, ["Very blurry", "Blurry", "Soft too"].map((t, i) => h("button", { role: "radio", "aria-checked": String(blur.level === i + 1), onclick() { blur.level = i + 1; loadBlur(0); } }, `${t} `, h("span", { class: "num" }, num(sums[i]))))),
        cards.length ? h("button", { class: "btn", onclick: () => markAll(blur.items.some((f) => !f.x)) }, blur.items.some((f) => !f.x) ? `Mark these ${num(cards.length)}` : `Unmark these ${num(cards.length)}`) : null)),
    h("div", { class: "scroll" }, h("div", { class: "sheet" }, cards), blur.more ? h("button", { class: "btn more", onclick: () => loadBlur(blur.items.length) }, "Show more") : null));
  if (keepScroll) $(".scroll").scrollTop = keepScroll;
}

// ---- viewer ----
function look(list, at, src, changed) {
  const d = $("#viewer");
  const draw = () => {
    const f = list[at];
    const img = h("img", { src: thumb(f.i, true), alt: f.n, onerror(e) { e.target.replaceWith(h("p", { class: "ash" }, "This picture can't be shown.")); } });
    const toggle = async () => { if (!f.l && f.x !== 2 && (await setMark([f.i], !f.x, src))) { f.x = f.x ? 0 : 1; if (changed) list === blur.items ? syncFrame(at) : changed(); draw(); } };
    d.replaceChildren(h("div", { class: "stage" }, h("div", { class: "pic" }, img),
      list.length > 1 ? h("button", { class: "icon", "aria-label": "Previous", disabled: at === 0, onclick: () => step(-1) }, icon("prev")) : null,
      list.length > 1 ? h("button", { class: "icon", "aria-label": "Next", disabled: at === list.length - 1, onclick: () => step(1) }, icon("next")) : null),
      h("div", { class: "under" }, h("div", { class: "m" }, h("div", null, f.n), h("div", { class: "ash" }, `${size(f.s)}, ${day(f.m)}, ${f.p}`)),
        list.length > 1 ? h("span", { class: "ash num" }, `${at + 1} of ${list.length}`) : null, showBtn(f),
        src === "dups" ? null : h("button", { class: "btn" + (f.x ? "" : " go"), disabled: !!f.l || f.x === 2, onclick: toggle, title: "Or press M" }, f.x ? "Unmark" : "Mark for review"),
        h("button", { class: "btn", onclick: () => d.close() }, "Close")));
    d.onkeydown = (e) => {
      if (e.key === "ArrowRight") step(1); else if (e.key === "ArrowLeft") step(-1);
      else if (e.key.toLowerCase() === "m" && src !== "dups") toggle(); else return;
      e.preventDefault();
    };
  };
  const step = (n) => { if (list[at + n]) { at += n; draw(); d.focus(); } };
  draw(); d.tabIndex = -1; d.showModal(); d.focus();
}
function syncFrame(i) {
  const el = document.querySelectorAll(".frame")[i], f = blur.items[i]; if (!el) return;
  el.classList.toggle("marked", !!f.x); $(".mark", el)?.setAttribute("aria-checked", String(!!f.x));
}

// ---- review ----
let shownRun = 0, lastRun = null;
const rev = { items: [] };
async function drawReview() { await loadReview(0); }
async function loadReview(from) {
  const mine = ++turn, r = await api("review?from=" + from); if (r.error || mine !== turn) return;
  rev.items = from ? rev.items.concat(r.items) : r.items; st.marks = r.marks;
  const t = st.trash, n = r.marks.count, from2 = { space: "Disk map", dups: "Duplicate", blur: "Blurry photo" };
  const kids = [];
  const goBtn = h("button", { class: "btn go", disabled: !n || t.running, async onclick() {
    const warns = [];
    if (r.last) warns.push(`Every copy of ${many(r.last, "file")} is marked, so none would be left on this PC.`);
    if (r.sync) warns.push(`${r.sync === 1 ? "One is" : num(r.sync) + " are"} in a synced cloud folder and will disappear from your other devices too.`);
    if (!(await ask(`Move ${many(n, "item")} to the ${BIN()}?`, `${size(r.marks.size)} in total. You can put anything back from the ${BIN()} until you empty it.`, warns, `Move ${many(n, "item")}`))) return;
    const x = await api("trash", { count: n, size: r.marks.size });
    if (x.error) { toast(x.error); return loadReview(0); }
    st.trash.running = true; await poll(); drawReview(); } }, `Move to ${BIN()}`);
  kids.push(h("header", { class: "head" }, h("div", null, h("h1", null, n ? `${many(n, "item")}, ${size(r.marks.size)}` : "Nothing marked"),
    h("p", null, n ? `Everything you marked, biggest first. Take off anything you want to keep, then move the rest to the ${BIN()}.` : "Mark things in the disk map, duplicates or blurry photos, and they collect here for a last look.")),
    n ? h("div", { class: "acts" }, h("button", { class: "btn", disabled: t.running, async onclick() { if (await ask("Unmark everything?", "The list is cleared. No files are touched.", [], "Unmark all", "main")) { const x = await api("clear", {}); if (!x.error) loadReview(0); } } }, "Unmark all"), goBtn) : null));
  if (t.running) kids.push(h("div", { class: "note" }, h("div", null, h("strong", null, `Moving to the ${BIN()}`), h("div", { class: "wide" }, h("i", { id: "tb", style: `width:${(100 * t.done) / Math.max(1, t.total)}%` })))));
  else if (t.run) kids.push(h("div", { class: "note" }, h("div", null, h("strong", null, t.moved ? `Moved ${many(t.moved, "item")}, ${size(t.movedSize)}, to the ${BIN()}. ` : "Nothing was moved. "),
      t.moved ? h("span", { class: "ash" }, `The space comes back once you empty it.`) : null),
    t.moved ? h("button", { class: "btn", async onclick() { const x = await api("openbin", {}); if (x.error) toast(x.error); } }, `Open ${BIN()}`) : null,
    t.failedCount ? h("details", { open: t.failedCount < 6 }, h("summary", null, `${many(t.failedCount, "item")} left alone`), t.failed.map((f) => h("div", null, `${f.why}: ${f.path}`)), t.failedCount > t.failed.length ? h("div", null, `and ${num(t.failedCount - t.failed.length)} more`) : null) : null));
  kids.push(h("div", { class: "scroll" }, rev.items.map((f) => h("div", { class: "rev" }, shot(f, f.v ? () => look([f], 0, "dups", null) : null),
      h("div", { class: "m" }, h("div", null, f.n), h("div", { title: f.p }, f.p + (f.d ? `, ${many(f.f, "file")}` : ""))),
      f.last ? h("span", { class: "tag", title: "Every copy of this file is marked" }, "Last copy") : null, f.sync ? h("span", { class: "tag", title: "Deleting it here deletes it on your other devices too" }, "Synced") : null,
      h("span", { class: "why" }, from2[f.src]), h("span", { class: "z num" }, size(f.s)), showBtn(f),
      h("button", { class: "icon", title: "Take off the list", "aria-label": "Take " + f.n + " off the list", disabled: t.running, async onclick() { const y = $(".scroll").scrollTop; await setMark([f.i], false); await loadReview(0); $(".scroll").scrollTop = y; } }, icon("x")))),
    r.more ? h("button", { class: "btn more", onclick: () => loadReview(rev.items.length) }, "Show more") : null));
  shell("review", ...kids);
}

// ---- status loop ----
let timer, round = 0;
async function poll() {
  clearTimeout(timer);
  const mine = ++round;
  let wait = 400;
  try {
    const { scan } = await api("status"), was = st;
    if (mine !== round) return; // stopped or restarted meanwhile
    if (!scan) { st = null; return; }
    st = scan;
    if (!st.ready) { drawReading(); wait = 200; }
    else if (view === "reading" || view === "start") { if (!was || was.id !== st.id || !was.ready || view === "reading") { shownRun = 0; await openDir(0); } }
    else {
      drawSide();
      if (view === "dups" && was.dups.state < 2 && st.dups.state >= 2) drawDups();
      if (view === "blur" && was.blur.state < 2 && st.blur.state >= 2) drawBlur();
      if (view === "review") { if (st.trash.running) { const b = $("#tb"); b ? (b.style.width = (100 * st.trash.done) / Math.max(1, st.trash.total) + "%") : drawReview(); } else if (st.trash.run !== shownRun) { shownRun = st.trash.run; drawReview(); } }
    }
    if (st.ready && st.dups.state >= 2 && st.blur.state >= 2 && !st.trash.running) wait = 2000;
  } catch { app.replaceChildren(h("main", { class: "reading" }, h("p", { class: "big", style: "font-size:24px" }, "PC X-Ray has closed"), h("p", { class: "ash" }, "Start it again to carry on."))); return; }
  if (mine === round) timer = setTimeout(poll, wait);
}
async function connect() {
  const ticket = new URLSearchParams(location.search).get("t");
  KEY = ticket ? "" : sessionStorage.getItem("key") || ""; // still there after a reload
  if (!KEY) {
    const r = await fetch("/api/open", { method: "POST", headers: { "X-Ticket": ticket || "" } });
    if (!r.ok) throw 0;
    KEY = (await r.json()).key; sessionStorage.setItem("key", KEY); history.replaceState(null, "", "/");
  }
  fetch("/api/alive", { headers: { "X-Key": KEY } }).then(async (r) => { const rd = r.body.getReader(); while (!(await rd.read()).done); }).catch(() => {});
}
(async () => {
  try { await connect(); } catch { app.replaceChildren(h("main", { class: "reading" }, h("p", { class: "big", style: "font-size:24px" }, "Open PC X-Ray from its icon"), h("p", { class: "ash" }, "This page only works in the window the app opens."))); return; }
  env = await api("start"); const { scan } = await api("status"); if (scan) { st = null; view = "reading"; poll(); } else drawStart(false); })();
