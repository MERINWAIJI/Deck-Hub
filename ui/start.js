"use strict";
onCore((event, data) => {
  if (event === "fans") gotFans(data);
  else if (event === "lights") gotLights(data);
  else if (event === "gone") say("err", "后台组件停止了", "请右键右下角的图标退出，再重新打开。");
}).then(async () => {
  try {
    S.info = await call("info");
    applyNight(S.info.night);
    draw();
    const [fans, lights, login] = await Promise.all([call("fans"), call("lights"), call("login")]);
    G.login = login;
    if (fans?.ready && !S.fans) gotFans(fans);
    if (!S.lights && (lights.devices.length || lights.error)) gotLights(lights);
    draw();
    await call("away", { on: false });
  } catch (e) { say("err", "没能连上后台组件", e.message); }
  watchUSB(); watchSound();
});
document.addEventListener("contextmenu", e => e.preventDefault());
