"use strict";
const SWATCHES = ["#ff3b30", "#ff9500", "#ffe600", "#34ff6a", "#00c8ff", "#2b4bff", "#c13bff", "#ffffff", "#000000"];
const L = { dev: 0, brush: SWATCHES[0], second: SWATCHES[4], effect: "彩虹流光", speed: 3, bright: 255, paint: {}, begun: false };
const CAPS = { BACKSPACE: "Back", CAPSLOCK: "Caps", GRAVE: "`", "ACUTE/CEDILLA": "'", "Left Windows": "Win", "Right Alt": "Alt", "Right Ctrl": "Ctrl",
  "Right Shift": "Shift", DELETE: "Del", "Vol Down": "Vol-", "Vol Up": "Vol+", LEFT: "←", RIGHT: "→", UP: "↑", DOWN: "↓", WinLock: "WinLk", ESC: "Esc",
  TAB: "Tab", ENTER: "Enter", SHIFT: "Shift", CTRL: "Ctrl", ALT: "Alt", HOME: "Home", END: "End" };
const bytes = c => [1, 3, 5].map(i => parseInt(c.slice(i, i + 2), 16));
const hexOf = b => "#" + b.map(x => Math.round(x).toString(16).padStart(2, "0")).join("");
const mixTo = (a, b, t) => hexOf(bytes(a).map((x, i) => x + (bytes(b)[i] - x) * t));
const rainbow = x => { const f = x * 6, i = Math.min(Math.floor(f), 5); return mixTo(SWATCHES[i], SWATCHES[i + 1], f - i); };
const inkOn = c => { const [r, g, b] = bytes(c); return 299 * r + 587 * g + 114 * b > 140000 ? "#000" : "#fff"; };
const device = () => S.lights?.devices[L.dev];

function gotLights(v) {
  S.lights = v;
  if (!v.devices[L.dev]) L.dev = 0;
  if (!L.begun && v.devices.length) { // the window starts from what the keyboard shows
    L.begun = true;
    const c = v.chosen;
    if (c) {
      const i = v.devices.findIndex(d => d.key === c.device);
      if (i >= 0) {
        Object.assign(L, { dev: i, speed: c.speed || 3, brush: hexOf(c.color), second: hexOf(c.second), bright: c.bright ?? 255 });
        if (c.effect) L.effect = c.effect;
        for (const [id, k] of Object.entries(c.keys ?? {})) L.paint[id] = hexOf(k);
      }
    }
  }
  changed("lights");
}

const lookNow = extra => ({ device: device().key, speed: L.speed, color: bytes(L.brush), second: bytes(L.second), ...extra });

function keyButton(d, l) {
  const b = el("button", { className: "cap", title: l.name, onclick: () => { L.paint[l.id] = L.brush; paintCap(b, l.id); written(); } }, CAPS[l.name] ?? l.name);
  paintCap(b, l.id);
  return b;
}
function paintCap(b, id) {
  const c = L.paint[id];
  b.style.background = c ?? ""; b.style.color = c ? inkOn(c) : "";
}
function written() {
  const w = $("write");
  if (w) { w.dataset.off = Object.keys(L.paint).length ? "" : "1"; rest(); }
}

function board(d) {
  if (!d.cols) return el("div", { className: "row" }, d.lights.map(l => keyButton(d, l)));
  const box = el("div", { className: "board", style: `grid-template-columns:repeat(${d.cols},1fr);grid-template-rows:repeat(${d.rows},40px)` });
  for (const l of d.lights) {
    if (!l.cells?.length) continue;
    const c = l.cells[0], b = keyButton(d, l);
    b.style.gridArea = `${Math.floor(c / d.cols) + 1} / ${c % d.cols + 1} / span 1 / span ${l.cells.length}`;
    box.append(b);
  }
  return box;
}

function fillAll(d, color) {
  d.lights.forEach((l, i) => {
    const x = d.cols > 1 && l.cells?.length ? l.cells[0] % d.cols / (d.cols - 1) : i / Math.max(1, d.lights.length - 1);
    L.paint[l.id] = color(x);
  });
  draw();
}

const well = (name, k) => el("label", { className: "well" }, name, el("input", { type: "color", value: L[k], onchange: e => { L[k] = e.target.value; draw(); } }));

function hint(e) {
  const c = ["", "使用上面的主色。", "使用上面的主色和副色。"][e.colors];
  return e.ours ? `${c}由本程序驱动，关闭窗口也会继续。退出程序后，键盘改放自带的${e.heir}。` : `${c}由键盘自己运行，退出程序也会继续。`;
}

page.lights = {
  sub: () => { const c = S.lights?.chosen; return !S.lights ? "正在检测" : S.lights.error ? "没有设备" : c && device()?.shown ? c.effect || "自选颜色" : "已连接"; },
  make() {
    const v = S.lights, d = device(), out = [el("h1", {}, "灯光")];
    if (!v) return [...out, note("正在检测灯光设备…")];
    if (v.error) out.push(el("div", { className: "warn" }, v.error, act("重新检测", doing("lights", "", () => call("findLights")))));
    if (!d) return out;
    if (v.devices.length > 1) out.push(el("select", { ariaLabel: "设备", onchange: e => { L.dev = +e.target.value; L.paint = {}; draw(); } },
      v.devices.map((x, i) => el("option", { value: i, selected: i === L.dev }, x.name))));
    const paintPanel = panel("", el("div", { className: "row" }, el("h2", {}, d.name), el("span", { className: "meta push" }, `APIv${d.api} · ${d.lights?.length ?? 0} 个灯`)));
    if (!d.lights?.length) paintPanel.append(note("没有这个设备的灯位表，只能使用动效。"));
    else paintPanel.append(note("点按键上色，未上色的键保持原样。"), board(d));
    paintPanel.append(el("div", { className: "row" }, well("主色", "brush"),
      SWATCHES.map(c => el("button", { className: "dot", color: c, ariaLabel: c, "aria-pressed": String(c === L.brush), onclick: () => { L.brush = c; draw(); } })),
      el("span", { className: "push" }), well("副色", "second")));
    if (d.lights?.length) paintPanel.append(el("div", { className: "row" },
      act("整块填色", () => fillAll(d, () => L.brush)), act("渐变到副色", () => fillAll(d, x => mixTo(L.brush, L.second, x))), act("彩虹", () => fillAll(d, rainbow)),
      act("清空选择", () => { L.paint = {}; draw(); }), el("span", { className: "push" }),
      act("写入设备", doing("lights", "颜色已写入", () => call("show", { look: lookNow({ keys: Object.fromEntries(Object.entries(L.paint).map(([k, c]) => [k, bytes(c)])) }) })),
        { className: "go", id: "write", off: !Object.keys(L.paint).length })));
    out.push(paintPanel);
    const e = d.effects.find(x => x.name === L.effect) ?? d.effects[0];
    const pct = el("output", {}, `${Math.round(L.bright / 2.55)}%`);
    out.push(el("div", { className: "two" },
      e && panel("动效",
        el("div", { className: "chips" }, d.effects.map(x => el("button", { className: "btn mode", "aria-pressed": String(x === e), onclick: () => { L.effect = x.name; draw(); } }, x.name))),
        el("label", { className: "row" }, "速度", el("input", { type: "range", min: 1, max: 5, value: L.speed, oninput: ev => L.speed = +ev.target.value })),
        el("div", { className: "row" }, el("span", { className: "note grow" }, hint(e)),
          act("启用动效", doing("lights", `已启用${e.name}`, () => call("show", { look: lookNow({ effect: e.name }) })), { className: "go" }))),
      panel("亮度", !d.shown && note("先写入颜色或启用动效，才能调亮度。"),
        el("input", { type: "range", min: 0, max: 255, value: L.bright, ariaLabel: "亮度", oninput: ev => { L.bright = +ev.target.value; pct.textContent = `${Math.round(L.bright / 2.55)}%`; } }),
        el("div", { className: "row" }, pct, el("span", { className: "push" }),
          act("应用亮度", doing("lights", "亮度已调整", () => call("setBright", { device: d.key, value: L.bright })), { off: !d.shown })))));
    return out;
  },
};
