"use strict";
const U = { drives: [], sel: null, scan: null, err: "", ready: false, print: null, stale: true };
const COLORS = ["--tomori", "--anon", "--raana", "--soyo", "--taki"];
function size(b) {
  if (!b) return "0 B";
  const i = Math.min(Math.floor(Math.log2(b) / 10), 4), v = b / 1024 ** i;
  return `${v.toFixed(v < 10 && i ? 1 : 0)} ${["B", "KB", "MB", "GB", "TB"][i]}`;
}
const vols = d => d.volumes ?? [];
const letters = d => vols(d).map(v => v.mount.replace(/\\$/, "")).filter(Boolean).join(" ");
const nick = d => letters(d) ? letters(d).replaceAll(":", "").replaceAll(" ", "、") + " 盘" : d.name;
const drive = () => U.drives.find(d => d.id === U.sel);
const inUSB = fn => work("usb", async () => { changed("usb"); await fn(); }).then(() => changed("usb"));

async function loadDrives() {
  U.drives = await call("drives");
  if (!drive()) U.sel = U.drives[0]?.id ?? null;
  U.ready = true;
}
async function loadScan() {
  U.scan = null; U.err = ""; U.stale = false;
  changed("usb");
  if (!drive()) return;
  try { U.scan = await call("scan", { drive: drive() }); } catch (e) { U.err = e.message; }
}
async function reloadUSB() {
  try { await loadDrives(); await loadScan(); } catch (e) { say("err", "读取设备失败", e.message); }
}

const onHolder = (h, method, done, question) => async () => {
  if (question && !await ask(question)) return;
  inUSB(async () => {
    hush();
    try { await call(method, { drive: drive(), holder: h }); say("ok", done); }
    catch (e) { say("err", `没能处理 ${h.name}`, e.message); }
    await loadScan();
  });
};
async function ejectNow(d, errs = []) {
  try {
    await call("eject", { drive: d });
    await loadDrives();
    say("ok", `${nick(d)} 已弹出，可以拔了`, "辛苦了，路上小心，别迷路。");
  } catch (e) { say("err", `为什么要占用 ${nick(d)}！`, `没能弹出：${[e.message, ...errs].join("；")}`); }
  await loadScan();
}
async function freeAndEject(d) {
  const all = U.scan.holders, cut = all.filter(h => h.canRelease && !h.loaded), end = all.filter(h => h.loaded && h.canKill);
  const list = hs => el("ul", {}, hs.map(h => el("li", {}, `${h.name}（PID ${h.pid}）`))), body = [];
  if (cut.length) body.push(el("p", {}, "断开这些程序正在使用的文件，程序会继续运行："), list(cut));
  if (end.length) body.push(el("p", {}, "这些程序是从 U 盘上运行的，会被强制结束："), list(end));
  if (body.length) {
    body.push(el("p", {}, "没保存的内容会丢失，正在进行的复制会中断。请先保存。"));
    if (!await ask({ title: `解除占用并弹出 ${nick(d)}？`, body, ok: "解除并弹出", bad: true })) return;
  }
  inUSB(async () => {
    hush();
    const errs = [];
    for (const h of [...cut, ...end]) try { await call(h.loaded ? "kill" : "release", { drive: d, holder: h }); } catch (e) { errs.push(e.message); }
    await ejectNow(d, errs);
  });
}

function holderRow(h) {
  const why = [h.handles && `占用 ${h.handles} 处`, h.loaded && "程序或组件从 U 盘运行"].filter(Boolean).join("，"), files = h.files ?? [];
  return el("div", { className: "hold" },
    el("div", { className: "row" },
      el("div", { className: "who" }, el("b", {}, h.name), el("span", {}, `PID ${h.pid}`), el("p", { title: h.path ?? "" }, why)),
      h.hasWindow && act("关闭程序", onHolder(h, "close", `${h.name} 已关闭`), { title: "相当于点窗口的关闭按钮，可以先保存" }),
      h.canRelease && act("断开占用", onHolder(h, "release", `已断开 ${h.name} 的占用`, { title: `断开 ${h.name} 的占用？`, ok: "断开占用",
        body: [el("p", {}, "程序会继续运行，但再也读写不了 U 盘上已打开的文件，没保存的内容会丢失。")] }), { title: "只断开它对 U 盘的占用，程序继续运行" }),
      h.canKill && act("强制结束", onHolder(h, "kill", `${h.name} 已结束`, { title: `强制结束 ${h.name}？`, ok: "强制结束", bad: true,
        body: [el("p", {}, "程序会立刻退出，没保存的内容会丢失。")] }), { className: "btn bad" }),
      !h.canRelease && !h.canKill && el("span", { className: "meta" }, "系统进程，不能处理")),
    el("details", {}, el("summary", {}, `查看文件（${files.length}${files.length >= 100 ? "+" : ""}）`), el("ul", {}, files.map(f => el("li", {}, f)))));
}
function occupancy() {
  if (U.err) return note(`扫描失败：${U.err}`);
  if (!U.scan) return note("正在看看是谁在占用…");
  const { holders, denied } = U.scan;
  return [holders.length ? holders.map(holderRow) : el("div", { className: "clear" }, "没有发现占用，可以弹出。"),
    denied > 0 && note(S.info.admin ? `有 ${denied} 个受系统保护的进程无法检查。` : `有 ${denied} 个进程因权限不足没有检查。弹不出来时，可以以管理员身份重启再看。`)];
}
function volume(v) {
  return el("div", { className: "vol" },
    el("strong", {}, [v.mount.replace(/\\$/, "") || "无盘符分区", v.label].filter(Boolean).join("  ")),
    el("small", {}, v.total ? `${v.fs} · 剩余 ${size(v.free)}，共 ${size(v.total)}` : "无法读取（未格式化、已加密或无介质）"),
    v.total > 0 && el("div", { className: "bar" }, el("i", { style: `width:${((v.total - v.free) / v.total * 100).toFixed(1)}%` })));
}

page.usb = {
  sub: () => !U.ready ? "" : U.drives.length ? U.drives.map(d => letters(d) || d.name).join(" ") : "没有插入",
  make() {
    const d = drive(), held = U.scan?.holders.length > 0, stuck = d && (d.isSystem || d.hasSelf);
    const top = el("div", { className: "row" }, el("h1", {}, "U 盘"), el("span", { className: "push" }),
      !S.info.admin && !S.info.demo && act("以管理员身份重启", elevate, { title: "普通权限看不到系统服务和管理员程序的占用" }),
      act("刷新", () => inUSB(async () => { hush(); await reloadUSB(); })));
    if (!d) return [top, el("div", { className: "empty" }, bangs(), el("h2", {}, U.ready ? "还没有 U 盘来集合" : "正在找 U 盘…"),
      U.ready && note("插上 U 盘或移动硬盘，会自动出现在这里。"))];
    const cards = U.drives.length > 1 && el("div", { className: "cards" }, U.drives.map((x, i) => el("button", {
      className: "tab", color: COLORS[i % 5], "aria-pressed": String(x === d), "data-act": "", disabled: busy.has("usb"),
      onclick: () => x !== d && inUSB(async () => { hush(); U.sel = x.id; await loadScan(); }) },
      el("b", {}, x.name), el("span", {}, [letters(x) || "无盘符", x.size && size(x.size)].filter(Boolean).join(" · ")))));
    const box = el("section", { className: "panel", color: COLORS[U.drives.indexOf(d) % 5] },
      el("div", { className: "row top" },
        el("div", { className: "who" }, el("h2", {}, d.name), el("div", { className: "meta" }, d.size ? `USB 设备 · ${size(d.size)}` : "USB 设备 · 无介质")),
        el("div", { className: "acts" },
          act(held ? "解除占用并弹出" : "安全弹出", () => held ? freeAndEject(d) : inUSB(async () => { hush(); await ejectNow(d); }), { className: "go big", off: stuck }),
          held && !stuck && act("不解除，直接尝试弹出", () => inUSB(async () => { hush(); await ejectNow(d); }), { className: "link" }))),
      d.isSystem && note("Windows 正运行在这个设备上，不能弹出。"),
      d.hasSelf && note("本程序就在这个设备上运行，无法弹出。"),
      vols(d).map(volume));
    return [top, cards, box, panel("", el("div", { className: "row" }, el("h2", {}, held ? `${U.scan.holders.length} 个程序正在占用` : "占用情况"), el("span", { className: "push" }),
      act("重新扫描", () => inUSB(loadScan), { className: "link" })), occupancy())];
  },
};

/* Drives come and go. What uses one is looked up only while its page shows. */
async function watchUSB() {
  if (!document.hidden && !busy.has("usb") && !$("dlg").open) {
    try {
      const now = await call("fingerprint");
      if (now !== U.print && !busy.has("usb")) { U.print = now; await work("usb", loadDrives); U.scan = null; U.stale = true; changed("usb"); }
      if (S.page === "usb" && U.stale) await inUSB(loadScan);
      if (S.page !== "usb" && U.scan) { U.scan = null; U.stale = true; }
    } catch { /* the next round tries again */ }
  }
  setTimeout(watchUSB, S.page === "usb" && U.stale ? 200 : 1500);
}
