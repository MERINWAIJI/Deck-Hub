"use strict";
const $ = id => document.getElementById(id);
const S = { page: "cooling", info: { admin: false, demo: false, canFan: false }, fans: null, lights: null };
const PAGES = [["cooling", "散热", "--tomori"], ["sound", "音频", "#9c9cd0"], ["lights", "灯光", "--anon"], ["network", "网络", "#55c9ba"], ["usb", "U 盘", "--raana"], ["settings", "设置", "--soyo"]];
const page = {}; // each: { make, update?, sub? }

function el(tag, props = {}, ...kids) {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (k.startsWith("on")) n.addEventListener(k.slice(2), v);
    else if (k === "color") n.style.setProperty("--c", v.startsWith("--") ? `var(${v})` : v);
    else if (k in n && k !== "list") n[k] = v;
    else n.setAttribute(k, v);
  }
  n.append(...kids.flat(Infinity).filter(k => k != null && k !== false));
  return n;
}
const bangs = () => el("span", { className: "bangs", ariaHidden: "true" }, Array.from({ length: 5 }, () => el("i")));
const panel = (title, ...kids) => el("section", { className: "panel" }, title && el("h2", {}, title), ...kids);
const note = (...t) => el("p", { className: "note" }, ...t);
const setText = (n, t) => { if (n && n.textContent !== t) n.textContent = t; };

let hushTimer;
function say(kind, title, text) {
  const m = $("msg");
  clearTimeout(hushTimer);
  m.className = kind;
  m.replaceChildren(el("div", {}, el("b", {}, title), text || ""),
    el("button", { title: "关闭提示", ariaLabel: "关闭提示", onclick: hush }, "×"));
  m.hidden = false;
  if (kind === "ok") hushTimer = setTimeout(hush, 6000);
}
function hush() { $("msg").hidden = true; }

function ask({ title, body, ok, bad }) {
  return new Promise(resolve => {
    const d = $("dlg");
    d.replaceChildren(el("h2", { id: "dlgTitle" }, title), ...body,
      el("div", { className: "foot" },
        el("button", { className: "btn", autofocus: true, onclick: () => d.close("") }, "取消"),
        el("button", { className: "go" + (bad ? " bad" : ""), onclick: () => d.close("ok") }, ok)));
    d.returnValue = "";
    d.onclose = () => resolve(d.returnValue === "ok");
    d.showModal();
  });
}

/* One thing at a time for each page. While it lasts, its buttons rest. */
const busy = new Set();
async function work(where, fn) {
  if (busy.has(where)) return;
  busy.add(where); rest();
  try { await fn(); } finally { busy.delete(where); rest(); }
}
function rest() {
  document.body.classList.toggle("busy", busy.size > 0);
  $("view").inert = false;
  for (const b of document.querySelectorAll("[data-act]")) b.disabled = busy.has(S.page) || b.dataset.off === "1";
}
/* A button that has deck-core do something and says how it went. */
const act = (label, fn, props = {}) => el("button", { className: "btn", "data-act": "", "data-off": props.off ? "1" : "",
  ...props, disabled: !!props.off || busy.has(S.page), onclick: fn }, label);
const doing = (where, done, fn) => () => work(where, async () => {
  hush();
  try { await fn(); if (done) say("ok", typeof done === "function" ? done() : done); }
  catch (e) { say("err", "没有成功", e.message); }
});

const elevate = doing("elevate", "", async () => { await call("elevate"); quitApp(); });

/* The pages as the user ordered them. A page the order does not know, new
   in this version, comes after the one before it in PAGES. */
function inOrder(ids) {
  const l = (ids ?? []).map(id => PAGES.find(p => p[0] === id)).filter((p, i, all) => p && all.indexOf(p) === i);
  PAGES.forEach((p, i) => { if (!l.includes(p)) l.splice(i ? l.indexOf(PAGES[i - 1]) + 1 : 0, 0, p); });
  return l;
}
const railOrder = () => [...$("rail").children].map(t => t.dataset.page);
const keepOrder = () => call("setTabs", { tabs: railOrder() }).catch(e => say("err", "没能记住标签页的顺序", e.message));

/* swap puts the tab o on the other side of t, and has it glide there. */
function swap(t, o) {
  const from = o.offsetTop;
  if (o.offsetTop < t.offsetTop) t.after(o); else t.before(o);
  if (!matchMedia("(prefers-reduced-motion: reduce)").matches)
    o.animate([{ transform: `translateY(${from - o.offsetTop}px)` }, { transform: "none" }], { duration: 160, easing: "ease-out" });
}

/* sortable lets the user drag the tab t up and down, or move it by Alt and
   the arrow keys. */
function sortable(t) {
  let start = null, grip = 0, dragged = false, before = "";
  const place = y => {
    const rail = $("rail").getBoundingClientRect(), top = Math.min(rail.height - t.offsetHeight, Math.max(0, y - grip - rail.top));
    const home = () => t.offsetTop - $("rail").offsetTop;
    for (let o; (o = t.previousElementSibling) && top < home() - t.offsetHeight / 2;) swap(t, o);
    for (let o; (o = t.nextElementSibling) && top > home() + t.offsetHeight / 2;) swap(t, o);
    t.style.transform = `translateY(${top - home()}px)`;
  };
  t.addEventListener("pointerdown", e => {
    if (e.button !== 0) return;
    start = e.clientY; grip = start - t.getBoundingClientRect().top; dragged = false; before = railOrder().join();
    t.setPointerCapture(e.pointerId);
  });
  t.addEventListener("pointermove", e => {
    if (start == null) return;
    if (!dragged) {
      if (Math.abs(e.clientY - start) < 6) return;
      dragged = true; t.classList.add("dragged");
    }
    place(e.clientY);
  });
  const drop = () => {
    if (start == null) return;
    start = null;
    if (!dragged) return;
    t.classList.remove("dragged"); t.style.transform = "";
    if (railOrder().join() !== before) keepOrder();
    setTimeout(() => dragged = false); // after the click that ends the drag
  };
  t.addEventListener("pointerup", drop);
  t.addEventListener("pointercancel", drop);
  t.addEventListener("lostpointercapture", drop);
  t.addEventListener("click", e => { if (dragged) e.stopImmediatePropagation(); }, true);
  t.addEventListener("keydown", e => {
    if (!e.altKey || e.key !== "ArrowUp" && e.key !== "ArrowDown") return;
    e.preventDefault();
    const o = e.key === "ArrowUp" ? t.previousElementSibling : t.nextElementSibling;
    if (o) { swap(t, o); keepOrder(); }
  });
  return t;
}

function rail() {
  if (!$("rail").children.length) {
    $("rail").append(...inOrder(S.info.tabs).map(([id, name, c]) => sortable(el("button", { className: "tab", color: c, "data-page": id, title: "拖动可以排序",
      ariaKeyShortcuts: "Alt+ArrowUp Alt+ArrowDown", onclick: () => go(id) }, el("b", {}, name), el("span", {})))));
  }
  for (const t of $("rail").children) {
    t.setAttribute("aria-current", t.dataset.page === S.page ? "page" : "false");
    setText(t.lastChild, page[t.dataset.page].sub?.() || "");
  }
  $("rights").textContent = S.info.demo ? "演示数据，不接触硬件" : S.info.admin ? "管理员权限" : "普通权限";
}
function go(id) {
  if (S.page === id) return;
  S.page = id;
  hush(); draw();
  $("stage").scrollTop = 0;
}
function draw() {
  $("view").replaceChildren(...[page[S.page].make()].flat().filter(Boolean));
  rail(); rest();
}
/* Something changed for the page `id`: it is drawn again if it shows. */
function changed(id) { if (S.page === id) draw(); else rail(); }
