"use strict";
const PERF = ["关闭", "开启", "激进", "高效", "高效激进"];
const G = { login: { on: false, admin: false }, ac: 2, dc: 3, tcc: null, had: false };
const toggle = (name, text, on, off, set) => el("label", { className: "switch" }, el("div", {}, el("strong", {}, name), note(text)),
  el("input", { type: "checkbox", role: "switch", checked: on, "data-act": "", "data-off": off ? "1" : "", disabled: off, onchange: e => set(e.target.checked) }));
const setLogin = want => work("settings", async () => {
  hush();
  try {
    G.login = await call("setLogin", { login: want });
    say("ok", !G.login.on ? "开机不再自动启动" : G.login.admin ? "开机会以管理员权限自动启动" : "开机会自动启动");
  } catch (e) { say("err", "没有成功", e.message); G.login = await call("login").catch(() => G.login); }
}).then(() => changed("settings"));
const pick = (k, name) => el("label", {}, name, " ", el("select", { onchange: e => G[k] = +e.target.value }, PERF.map((p, i) => el("option", { value: i, selected: i === G[k] }, p))));

function applyNight(on) {
  S.info.night = on;
  document.documentElement.classList.toggle("night", on);
}
const setNight = on => work("settings", async () => {
  applyNight(on);
  try { await call("setNight", { on }); }
  catch (e) {
    applyNight(!on);
    if (S.page === "settings") draw();
    say("err", "没能保存夜间模式", e.message);
  }
});

page.settings = {
  sub: () => G.login.on ? "开机自动启动" : "",
  update(v) { if (!!v?.hasTCC !== G.had) draw(); else if (v) setText($("tccNow"), `现为 ${v.tcc}°C`); },
  make() {
    const v = S.fans, on = G.login.on;
    G.had = !!v?.hasTCC;
    if (G.had) G.tcc ??= v.tcc;
    const deg = el("output", {}, `${G.tcc}°C`);
    return [el("h1", {}, "设置"),
      panel("外观", toggle("夜间模式", "使用深色背景，键盘灯光保持不变。", S.info.night, false, setNight)),
      panel("常驻与自动启动", note("关闭窗口后程序留在右下角，灯光继续。右键点那里的图标可以退出。"),
        toggle("开机自动启动", "登录 Windows 后直接待在右下角，并恢复上次的灯光。", on, false, x => setLogin({ on: x, admin: x && S.info.canFan })),
        toggle("开机时使用管理员权限", S.info.canFan ? "风扇、温度和电源模式需要它。打开后登录时不再弹出授权提示。" : "风扇、温度和电源模式需要它。先到“散热”以管理员身份重新启动，才能打开。",
          G.login.admin, !on || !S.info.canFan, x => setLogin({ on: true, admin: x }))),
      panel("功能键", note("静音键和麦克风键要快速按两下才会切换，单按不起作用。G 键（F9）按一下开关 G 模式。"),
        note("已静音、麦克风已关闭或 G 模式开着时，对应的键亮白色。"),
        !S.info.canFan && el("div", { className: "warn" }, "按键切换和 G 键指示灯需要管理员权限，请到“散热”以管理员身份重新启动。")),
      G.had && panel("CPU 温度上限（TCC）", note("CPU 到达这个温度就开始降频。调低更凉快，性能也更低。"),
        el("div", { className: "row" }, el("input", { type: "range", min: v.maxTCC - 15, max: v.maxTCC, value: G.tcc, ariaLabel: "CPU 温度上限", oninput: e => { G.tcc = +e.target.value; deg.textContent = `${G.tcc}°C`; } }),
          deg, el("span", { className: "meta", id: "tccNow" }, `现为 ${v.tcc}°C`),
          act("应用上限", doing("settings", () => `温度上限已设为 ${G.tcc}°C`, () => call("setTCC", { value: G.tcc }))))),
      S.info.canFan && panel("CPU 睿频策略", note("写入当前的 Windows 电源计划。这里显示的不是当前值，因为没有读取的办法。"),
        el("div", { className: "row" }, pick("ac", "插电"), pick("dc", "电池"), el("span", { className: "push" }),
          act("应用策略", doing("settings", "CPU 睿频策略已应用", () => call("setPerf", { ac: G.ac, dc: G.dc }))))),
      panel("关于", note("风扇和灯光由程序自带的 alien-tools 命令行工具控制，作者 T-Troll，MIT 许可：github.com/T-Troll/alien-tools"))];
  },
};
