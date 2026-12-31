"use strict";
/* The sound devices and how loud each program is. */
const A = { view: null, error: "", shape: "", live: [], busy: false };
const moved = {}; // when the user last moved a slider, by its name
const soundShape = v => JSON.stringify([A.error, v && [v.out, v.in, v.apps].map(l => l.map(x => [x.id, x.name, x.used]))]);

/* Sends the newest value alone while the ones before are still on their way. */
const sending = {};
async function send(key, fn) {
  if (sending[key]) { sending[key].next = fn; return; }
  const s = sending[key] = { next: fn };
  try { while (s.next) { const f = s.next; s.next = null; await f(); } }
  catch (e) { say("err", "没有成功", e.message); }
  finally { delete sending[key]; }
}

/* loudness is a slider and a mute button for what get finds in the view.
   It goes up to most. */
function loudness(key, name, get, volume, mute, most = 100) {
  const out = el("output"), range = el("input", { type: "range", min: 0, max: most, ariaLabel: `${name}的音量`,
    oninput: e => { const v = +e.target.value; moved[key] = Date.now(); out.textContent = `${v}%`; send(key, () => call(volume, { id: get().id, value: v })); } });
  const b = el("button", { className: "btn mute", onclick: () => {
    const x = get(), on = !x.muted;
    x.muted = on; show();
    send(key + "mute", () => call(mute, { id: x.id, on }));
    moved[key + "mute"] = Date.now();
  } });
  const show = () => {
    const x = get();
    if (!x) return;
    if (Date.now() - (moved[key] ?? 0) > 1500) { range.value = x.volume; setText(out, `${x.volume}%`); }
    setText(b, x.muted ? "取消静音" : "静音");
    b.setAttribute("aria-label", `${name}：${b.textContent}`);
    b.setAttribute("aria-pressed", String(x.muted));
    range.classList.toggle("off", x.muted);
  };
  A.live.push(show); show();
  return [range, out, b];
}

function devices(title, list, none) {
  const l = A.view[list], used = l.find(d => d.used);
  return panel(title, !l.length && note(none),
    l.length > 0 && el("div", { className: "devices", role: "radiogroup", ariaLabel: title }, l.map(d => el("label", { className: "device" },
      el("input", { type: "radio", name: list, checked: d.used, "data-act": "", disabled: busy.has("sound"),
        onchange: () => doing("sound", "", async () => { try { await call("useDevice", { id: d.id }); } finally { A.shape = ""; await readSound(); } })() }), el("span", {}, d.name)))),
    used && el("div", { className: "loud" }, loudness(list + used.id, used.name, () => A.view[list].find(d => d.id === used.id), "setVolume", "setMuted")),
    !used && l.length > 0 && note("还没有选用的设备，请在上面选一个。"));
}

page.sound = {
  sub: () => { const d = A.view?.out.find(d => d.used); return !d ? "" : d.muted ? "已静音" : `音量 ${d.volume}%`; },
  make() {
    A.live = []; A.shape = soundShape(A.view);
    const top = [el("h1", {}, "音频"), A.error && el("div", { className: "warn bad" }, `读取失败：${A.error}`)];
    if (!A.view) return [...top, !A.error && note("正在读取声音设备…")];
    return [...top,
      el("div", { className: "two even" }, devices("输出", "out", "没有找到能播放声音的设备。"), devices("输入", "in", "没有找到麦克风。")),
      panel("各程序的音量", A.view.apps.length ? note("程序开始播放声音后会出现在这里。超过 100% 的程序始终最响，其他程序和新打开的程序会按比例压低；同时只能有一个超过 100%。") : note("现在没有程序在使用声音。"),
        A.view.apps.map(a => {
          const get = () => A.view.apps.find(x => x.id === a.id), now = el("small");
          const state = () => {
            const x = get(), l = A.view.level;
            if (x) setText(now, [x.playing && "正在播放", l > 100 && x.volume <= 100 && `实际 ${Math.round(x.volume * 100 / l)}%`].filter(Boolean).join(" · "));
          };
          A.live.push(state); state();
          return el("div", { className: "loud app" }, el("div", { className: "name" }, el("b", { title: a.name }, a.name), now), loudness("app" + a.id, a.name, get, "setAppVolume", "setAppMuted", 120));
        }))];
  },
};

async function readSound() {
  let v = A.view, error = "";
  try { v = await call("sound"); } catch (e) { error = e.message; }
  // What the user has just muted counts, not an answer from before.
  for (const [pre, l] of v ? [["out", v.out], ["in", v.in], ["app", v.apps]] : []) for (const x of l) {
    if (Date.now() - (moved[pre + x.id + "mute"] ?? 0) > 1500) continue;
    const was = A.view?.[pre === "app" ? "apps" : pre].find(o => o.id === x.id);
    if (was) x.muted = was.muted;
  }
  A.view = v; A.error = error;
  if (S.page !== "sound") return rail();
  // A page drawn anew would drop the slider being moved.
  if (soundShape(v) !== A.shape && !document.querySelector("#view input[type=range]:active")) return draw();
  A.live.forEach(f => f()); rail();
}
async function watchSound() {
  if (!document.hidden && !busy.has("sound")) await readSound();
  setTimeout(watchSound, S.page === "sound" ? 1000 : 4000);
}
