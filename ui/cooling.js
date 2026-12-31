"use strict";
const boosts = {}; // chosen, by fan
let shape = "", live = {}, more = false, trend = "temp"; // or "watts", "speed", "held"

const heat = (v, warm, hot) => v >= hot ? "var(--bad)" : v >= warm ? "#e08a1e" : "var(--go)";
const GMODE = 0xab, svg = (tag, a = {}) => {
  const n = document.createElementNS("http://www.w3.org/2000/svg", tag);
  for (const [k, v] of Object.entries(a)) n.setAttribute(k, v);
  return n;
};

function dial() {
  // An arc of 240 degrees, open at the bottom.
  const at = d => [80 + 66 * Math.cos(d * Math.PI / 180), 80 + 66 * Math.sin(d * Math.PI / 180)].map(x => x.toFixed(2)).join(" ");
  const path = `M ${at(150)} A 66 66 0 1 1 ${at(390)}`, s = svg("svg", { viewBox: "0 0 160 126", class: "dial", "aria-hidden": "true" });
  const back = svg("path", { d: path, stroke: "var(--wash)" }), arc = svg("path", { d: path, pathLength: 100, "stroke-dasharray": "0 200" });
  s.append(back, arc);
  return [s, p => { arc.setAttribute("stroke-dasharray", `${p <= 0 ? 0 : Math.min(p, 100)} 200`); arc.style.stroke = heat(p, 75, 92); arc.style.opacity = p > 0 ? 1 : 0; }];
}

function fanCard(f, i) {
  boosts[f.id] ??= f.boost;
  const [ring, turn] = dial(), rpm = el("b"), pct = el("span"), now = el("small"), name = f.kind ? `${f.kind} 风扇` : `风扇 ${f.id + 1}`;
  const out = el("output", {}, `${boosts[f.id]}%`);
  live.fans.push(v => { const x = v.fans[i]; turn(x.percent); setText(rpm, String(x.rpm)); setText(pct, `RPM · ${x.percent}%`); setText(now, `现为 ${x.boost}%`); });
  return el("div", { className: "fan" },
    el("div", { className: "ring" }, ring, el("div", {}, rpm, pct)),
    el("div", { className: "row" }, el("strong", {}, name), now, el("span", { className: "push" }, "增压 ", out)),
    el("input", { type: "range", min: 0, max: 100, value: boosts[f.id], ariaLabel: `${name}增压`,
      oninput: e => { boosts[f.id] = +e.target.value; out.textContent = `${boosts[f.id]}%`; } }));
}

// The moment picked in the charts: where the pointer is, or the time of the
// reading that was clicked. All the charts share it.
let hover = null, pinned = null;

// chart draws the CPU and the GPU over time, from low to high in steps. The
// readings of the picked moment show beside it, as text by say.
function chart(label, names, say, low, high, step) {
  const W = 800, H = 170, L = 34, y = v => 8 + (H - 16) * (1 - (Math.min(high, Math.max(low, v)) - low) / (high - low));
  const s = svg("svg", { viewBox: `0 0 ${W} ${H}`, class: "chart", role: "img", "aria-label": `最近几分钟的 ${names.join("与")} ${label}` });
  for (let v = low; v <= high; v += step) {
    const t = svg("text", { x: L - 8, y: y(v) + 4, "text-anchor": "end" });
    t.textContent = v;
    s.append(svg("line", { x1: L, x2: W, y1: y(v), y2: y(v) }), t);
  }
  const colors = ["var(--cpu)", "var(--gpu)"], gap = (W - L - 4) / 119;
  const lines = colors.map(c => svg("polyline", { stroke: c })), dots = colors.map(c => svg("circle", { r: 4, fill: c }));
  const mark = svg("line", { class: "mark-at", y1: 8, y2: H - 8 });
  s.append(...lines, mark, ...dots);
  const when = el("small"), vals = names.map(() => el("b")), hint = el("small");
  const tip = el("div", { className: "tip" }, when, names.map((n, k) => el("div", { className: "row" }, el("span", { className: "key", color: ["--cpu", "--gpu"][k] }, n), vals[k])), hint);
  const box = el("div", { className: "plot" }, s, tip);

  let h = [], times = [];
  const x = i => W - 4 - (h.length - 1 - i) * gap;
  const near = px => Math.min(h.length - 1, Math.max(0, h.length - 1 - Math.round((W - 4 - px) / gap)));
  const timeOf = i => times[i + times.length - h.length];
  const show = () => {
    if (pinned != null && times.length && pinned < times[0]) pinned = null; // it left the chart
    const i = !h.length ? -1 : pinned != null ? h.findIndex((_, i) => timeOf(i) === pinned) : hover != null ? near(hover) : -1;
    tip.hidden = i < 0;
    for (const n of [mark, ...dots]) n.style.display = i < 0 ? "none" : "";
    if (i < 0) return;
    mark.setAttribute("x1", x(i)); mark.setAttribute("x2", x(i));
    h[i].forEach((v, k) => {
      setText(vals[k], v < 0 ? "没有读数" : say(v));
      dots[k].setAttribute("cx", x(i));
      if (v < 0) dots[k].style.display = "none"; else dots[k].setAttribute("cy", y(v));
    });
    setText(when, timeOf(i) ? new Date(timeOf(i)).toLocaleTimeString("zh-CN", { hour12: false }) : "");
    setText(hint, pinned != null ? "再点一次取消固定" : "点击固定");
    const left = x(i) > W / 2; // the text goes where there is room
    tip.style.left = left ? "" : `calc(${x(i) / W * 100}% + 12px)`;
    tip.style.right = left ? `calc(${100 - x(i) / W * 100}% + 12px)` : "";
  };
  const at = e => { const r = s.getBoundingClientRect(); return (e.clientX - r.left) / r.width * W; };
  s.addEventListener("pointermove", e => { hover = at(e); show(); });
  s.addEventListener("pointerleave", () => { hover = null; show(); });
  s.addEventListener("click", e => {
    if (!h.length) return;
    hover = at(e);
    const i = near(hover), was = pinned == null ? -1 : h.findIndex((_, i) => timeOf(i) === pinned);
    pinned = was >= 0 && Math.abs(was - i) <= 2 ? null : timeOf(i) ?? null;
    show();
  });
  return [box, (readings, t) => {
    h = readings; times = t;
    lines.forEach((p, k) => p.setAttribute("points", h.map((v, i) => v[k] < 0 ? "" : `${x(i).toFixed(1)},${y(v[k]).toFixed(1)}`).filter(Boolean).join(" ")));
    show();
  }, show];
}

// trends is the panel with how things went over time.
function trends() {
  const charts = { temp: chart("温度", ["CPU", "GPU"], v => `${v}°C`, 20, 100, 20), watts: chart("功率", ["CPU", "GPU"], v => `${v} W`, 0, 200, 50),
    speed: chart("频率", ["CPU", "GPU"], v => `${v.toFixed(2)} GHz`, 0, 6, 2), held: chart("占用", ["内存", "显存"], v => `${v}%`, 0, 100, 25) }, tabs = {};
  const keys = [el("span", { className: "push key", color: "--cpu" }), el("span", { className: "key", color: "--gpu" })];
  const pick = k => { trend = k; (k === "held" ? ["内存", "显存"] : ["CPU", "GPU"]).forEach((t, i) => keys[i].textContent = t); for (const [n, b] of Object.entries(tabs)) { b.setAttribute("aria-pressed", String(n === k)); charts[n][0].style.display = n === k ? "" : "none"; } charts[k][2](); };
  for (const [k, name] of [["temp", "温度"], ["watts", "功率"], ["speed", "频率"], ["held", "占用"]]) tabs[k] = el("button", { className: "btn mode small", onclick: () => pick(k) }, name);
  live.chart = v => {
    const t = v.times ?? [];
    charts.temp[1](v.history ?? [], t); charts.watts[1](v.drawn ?? [], t); charts.held[1](v.held ?? [], t);
    charts.speed[1]((v.speeds ?? []).map(p => p.map(x => x < 0 ? x : x / 1000)), t);
  };
  pick(trend);
  return panel("", el("div", { className: "row" }, el("h2", {}, "走势"), tabs.temp, tabs.watts, tabs.speed, tabs.held, keys), Object.values(charts).map(c => c[0]));
}

// watts is the power of the CPU or the GPU, k being 0 or 1.
function watts(name, k) {
  const val = el("b"), bar = el("i"), sub = el("small");
  live.temps.push(v => {
    const w = v.watts ?? {}, x = [w.cpu, w.gpu][k], full = k ? Math.max(140, w.gpuLimit) : 200, peak = v.peak?.[k];
    setText(val, x != null ? `${x < 10 ? x.toFixed(1) : Math.round(x)} W` : k && w.gpuAsleep ? "休眠中" : "读不到");
    bar.style.width = `${Math.min(100, (x ?? 0) / full * 100)}%`;
    bar.style.background = k ? "var(--gpu)" : "var(--cpu)";
    setText(sub, [peak > 0 && `最高 ${Math.round(peak)} W`, k && w.gpuLimit > 0 && `上限 ${Math.round(w.gpuLimit)} W`].filter(Boolean).join(" · "));
  });
  return el("div", { className: "temp" }, el("span", {}, name), val, el("div", { className: "bar" }, bar), sub);
}

// speed is the frequency of the CPU or the GPU, k being 0 or 1.
const ghz = x => `${(x / 1000).toFixed(2)} GHz`;
function speed(name, k) {
  const val = el("b"), bar = el("i"), sub = el("small");
  live.temps.push(v => {
    const w = v.watts ?? {}, x = k ? w.gpuMHz : w.cpuMHz;
    setText(val, x > 0 ? ghz(x) : k && w.gpuAsleep ? "休眠中" : "读不到");
    bar.style.width = `${Math.min(100, (x || 0) / (k ? w.gpuTop || 3000 : 5400) * 100)}%`;
    bar.style.background = k ? "var(--gpu)" : "var(--cpu)";
    setText(sub, k ? (w.gpuTop > 0 ? `最高可到 ${ghz(w.gpuTop)}` : "") : w.smallMHz > 0 ? `最快的性能核；最快的能效核 ${ghz(w.smallMHz)}` : "最快的核心");
  });
  return el("div", { className: "temp" }, el("span", {}, name), val, el("div", { className: "bar" }, bar), sub);
}

// held is how much memory is in use, k being 1 for the graphics card.
function held(name, k) {
  const val = el("b"), bar = el("i"), sub = el("small"), gb = x => (x / 1024).toFixed(1);
  live.temps.push(v => {
    const w = v.watts ?? {}, x = k ? w.vram : w.ram, all = k ? w.vramTotal : w.ramTotal, pct = all > 0 ? x / all * 100 : 0;
    setText(val, all > 0 ? `${Math.round(pct)}%` : k && w.gpuAsleep ? "休眠中" : "读不到");
    bar.style.width = `${pct}%`; bar.style.background = k ? "var(--gpu)" : "var(--cpu)";
    setText(sub, all > 0 ? `已用 ${gb(x)} GB · 共 ${gb(all)} GB` : "");
  });
  return el("div", { className: "temp" }, el("span", {}, name), val, el("div", { className: "bar" }, bar), sub);
}

// limiter is where the user limits the power of the CPU.
let limitTo = 0; // chosen, in watts
function limiter() {
  limitTo ||= S.fans.limit.watts || 45;
  const out = el("output", {}, `${limitTo} W`), now = el("small"), off = act("取消限制", doing("cooling", "已取消 CPU 功率限制", () => call("setLimit", { value: 0 })));
  live.temps.push(v => {
    const l = v.limit; off.style.display = l.watts ? "" : "none";
    setText(now, l.error ? `没能限制：${l.error}` : !l.watts ? "未限制" : `限制在 ${l.watts} W · ${l.mhz ? `最高频率现为 ${(l.mhz / 1000).toFixed(1)} GHz` : "还没到上限，频率不受限"}`);
  });
  return el("div", { className: "limit" },
    el("div", { className: "row" }, el("strong", {}, "限制 CPU 功率"), el("span", { className: "push" }, out)),
    el("input", { type: "range", min: 20, max: 150, step: 5, value: limitTo, ariaLabel: "CPU 功率上限", oninput: e => { limitTo = +e.target.value; out.textContent = `${limitTo} W`; } }),
    now, el("div", { className: "row" }, el("span", { className: "push" }), off,
      act("应用限制", doing("cooling", () => `CPU 功率限制在 ${limitTo} W`, () => call("setLimit", { value: limitTo })), { className: "go" })));
}

const shapeOf = v => v && JSON.stringify([v.ready, v.error, v.rivals, v.fans?.map(f => f.id), v.first?.map(t => t.name), v.rest?.map(t => t.name), v.modes, v.hasGMode, v.limit?.can]);

page.cooling = {
  sub: () => S.fans?.ready ? `${S.fans.power.name} · ${S.fans.first?.[0]?.value ?? "–"}°C` : S.info.canFan ? "正在读取" : "需要管理员权限",
  make() {
    const v = S.fans;
    shape = shapeOf(v); live = { fans: [], temps: [], modes: [] };
    const top = [el("h1", {}, "散热与性能")];
    if (!S.info.canFan) return [...top, panel("读取风扇和温度需要管理员权限",
      note("风扇和温度由 BIOS 控制，Windows 只允许管理员读写。灯光和 U 盘不需要。"),
      el("div", { className: "row" }, act("以管理员身份重新启动", elevate, { className: "go" })))];
    if (v?.rivals?.length) top.push(el("div", { className: "warn" }, `${v.rivals.join("、")} 正在运行，它会按自己的配置改写这里的设置。要由这里控制，请先退出它。`));
    if (v?.error) top.push(el("div", { className: "warn bad" }, `读取失败：${v.error}`));
    if (!v?.ready) return [...top, !v?.error && note("正在读取硬件…")];

    const mode = (code, name, click) => {
      let off; // G-mode was on, and its button ended it
      const b = act(name, doing("cooling", () => off ? "G 模式已关闭，回到均衡" : `已切换到${code === GMODE ? " " : ""}${name}`,
        () => { off = code === GMODE && S.fans.gmode; return click(); }), { className: "btn mode" });
      live.modes.push(p => b.setAttribute("aria-pressed", String(p === code)));
      return b;
    };
    const cur = el("span", { className: "meta push" });
    live.power = p => setText(cur, `当前：${p.name}`);
    const temp = (t, get) => {
      const val = el("b"), bar = el("i");
      live.temps.push(v => { const x = get(v); if (!x) return; setText(val, `${x.value}°C`); bar.style.width = `${Math.min(100, Math.max(0, x.value))}%`; bar.style.background = heat(x.value, 80, 92); });
      return el("div", { className: "temp" }, el("span", {}, t.name), val, el("div", { className: "bar" }, bar));
    };
    const small = (t, i) => {
      const val = el("b");
      live.temps.push(v => { if (v.rest?.[i]) setText(val, `${v.rest[i].value}°C`); });
      return el("div", { className: "temp" }, el("span", {}, t.name), val);
    };
    const view = [...top,
      panel("", el("div", { className: "row" }, el("h2", {}, "电源模式"), cur),
        el("div", { className: "row" }, (v.modes ?? []).map(m => mode(m.code, m.name, () => call("setMode", { code: m.code }))),
          v.hasGMode && mode(GMODE, "G 模式", () => call("setGMode", { on: !S.fans.gmode })))),
      el("div", { className: "two" },
        el("div", { className: "stack" }, panel("风扇", el("div", { className: "fans" }, v.fans.map(fanCard)),
          el("div", { className: "row" }, el("span", { className: "note grow" }, "应用增压会切换到手动模式，此后由你负责散热。"),
            act("恢复均衡", doing("cooling", "已切换到均衡", () => call("setMode", { code: 0xa0 }))),
            act("应用增压", doing("cooling", "手动增压已应用", () => call("setBoosts", { boosts: S.fans.fans.map(f => boosts[f.id]) })), { className: "go" }))),
          panel("频率", speed("CPU（处理器）", 0), speed("GPU（显卡）", 1))),
        el("div", { className: "stack" }, panel("温度", (v.first ?? []).map((t, i) => temp(t, v => v.first?.[i])),
          v.rest?.length > 0 && el("details", { open: more, ontoggle: e => more = e.target.open }, el("summary", {}, "其他传感器"), v.rest.map(small),
            v.rest.some(t => t.name.startsWith("主板传感器")) && note("主板传感器只有读数，系统没有说明各自的位置。"))),
          panel("", el("div", { className: "row" }, el("h2", {}, "功率"), el("button", { className: "link push", onclick: () => call("resetPeak") }, "最高值清零")),
            watts("CPU（处理器）", 0), watts("GPU（显卡）", 1), v.limit?.can && limiter()))),
      panel("占用", el("div", { className: "fans" }, held("内存", 0), held("显存", 1))),
      trends()];
    this.update(v);
    return view;
  },
  update(v) {
    live.fans.forEach(f => f(v)); live.temps.forEach(f => f(v)); live.modes.forEach(f => f(v.power.code));
    live.power?.(v.power); live.chart?.(v);
  },
};
function gotFans(v) {
  S.fans = v;
  if (S.page !== "cooling" && S.page !== "settings") return rail();
  if (S.page === "cooling" && shapeOf(v) === shape && v.ready) { page.cooling.update(v); return rail(); }
  if (S.page === "cooling") draw(); else { page.settings.update(v); rail(); }
}
