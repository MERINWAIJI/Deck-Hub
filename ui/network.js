"use strict";
const netUI = { data:null, period:"session", points:[], source:false, seq:0, query:"" };
function netBytes(v) {
  let u=0;
  while(v>=1024 && u<4){ v/=1024; u++; }
  return v.toFixed(u && v<100 ? 1 : 0)+" "+["B","KiB","MiB","GiB","TiB"][u];
}
const netSpeed = v => netBytes(v)+"/s";
const netSum = obj => Object.values(obj).reduce(([d,u],a)=>[d+a[0],u+a[1]],[0,0]);
const netLabel = id => id.replace(/^@image:/,"").split("\\").pop() || "未识别";
// Keep the full executable path as the rule key. These labels are display hints.
function netName(id){
  const file=netLabel(id);
  const core=netUI.data?.cores?.[id];
  if(core)return core+" · 代理核心";
  if(netUI.data?.relayTotals?.[id]||netUI.data?.relayRates?.[id])return "代理出口 · "+file.slice(0,24);
  const parts=id.split("\\");
  if (/^[a-f0-9]{32,128}\.exe$/i.test(file)) {
    const folder=parts.slice(0,-1).reverse().find(x=>x&&!/^[a-f0-9-]{24,}$/i.test(x)&&!x.endsWith(":"));
    if(folder)return (/^apexhelpercorecache-v1$/i.test(folder)?"ApexHelper 缓存":folder)+" · "+file.slice(0,8)+"…";
  }
  if(parts.some(x=>x.toLowerCase()==="baidunetdisk")&&/^baidunetdisk(host|unite)?\.exe$/i.test(file))return "百度网盘 · "+file;
  return file;
}
const netCollator=new Intl.Collator("zh-CN",{numeric:true,sensitivity:"base"});
const netOrder={key:"auto",dir:-1};
try{
  const saved=JSON.parse(localStorage.getItem("netOrder"));
  if(["name","down","up","total"].includes(saved?.key)&&[1,-1].includes(saved.dir))Object.assign(netOrder,{key:saved.key,dir:saved.dir});
}catch{}
function netHead(){

  const labels=["应用","实时下载","实时上传",netUI.period==="session"?"本次用量":netUI.period==="month"?"本月流量":netUI.period||"今日流量"];
  const columns=["name","down","up","total"];

  const head=el("div",{className:"netRow meta netHead"});
  function refresh(){
    columns.forEach((key,i)=>{
      const b=head.children[i], selected=netOrder.key===key;
      b.setAttribute("aria-pressed",String(selected));
      b.title=selected?(netOrder.dir===1?"升序，点击改为降序":"降序，点击改为升序"):"点击排序";
      b.setAttribute("aria-label",labels[i]+(selected?(netOrder.dir===1?"，升序":"，降序"):""));
      b.lastChild.textContent=selected?(netOrder.dir===1?"↑":"↓"):"↕";
    });
  }
  columns.forEach((key,i)=>head.append(el("button",{type:"button",onclick:()=>{
    netOrder.dir=netOrder.key===key?-netOrder.dir:key==="name"?1:-1;
    netOrder.key=key;
    try{localStorage.setItem("netOrder",JSON.stringify(netOrder));}catch{}
    refresh();netRows(true);
  }},labels[i],el("span",{ariaHidden:"true"}))));
  head.append(el("span",{},netUI.source?"来源":"操作"));refresh();
  return head;
}
const netState = r => r?.block ? "已断网" : r ? [r.down && "↓ "+netSpeed(r.down*1024),r.up && "↑ "+netSpeed(r.up*1024)].filter(Boolean).join("  ") : "";
async function netChange(method,params) {
  await work("network",async()=>{
    hush();
    try {
      await call(method,params);
      if(method==="enableNetwork") netUI.points=[];
      if(method==="networkHistory") netUI.period="session";
      await netRead(false);
    } catch(e){if(S.page==="network")draw();say("err","操作没有成功",e.message);}
  });
}
async function netEnable(on){
  if(!await ask({title:on?"开启网络监控？":"停止网络监控？",body:on?
    [note("将加载 WinDivert 驱动，下次以管理员身份启动时也会自动监控。部分游戏反作弊软件可能与它不兼容。"),
    note("关闭窗口后继续监控。只有打开“保存流量历史”才会将流量写入磁盘。")]:
    [note("立即解除所有限速和断网，历史记录保留。")],ok:on?"开启监控":"停止并解除"}))return;
  await netChange("enableNetwork",{on});
}
async function netEdit(id){
  const r=netUI.data.rules[id]||{};
  const fields=["down","up"].map((key,i)=>el("input",{type:"number",min:0,max:1048576,step:1,value:r[key]||0,ariaLabel:i?"上传上限":"下载上限"}));
  const ok=await ask({title:"限速 · "+netName(id),body:[note(id),
    ...fields.map((f,i)=>el("label",{className:"netField"},i?"上传":"下载",f,"KiB/s")),
    note("0 表示不限速。1 MiB/s = 1024 KiB/s。设置后替换原规则，退出 Deck Hub 时解除。")],ok:"应用"});
  if(!ok)return;
  if(fields.some(f=>!f.value||!f.validity.valid)){say("err","请输入 0 至 1048576 之间的整数");return;}
  await netChange("netRule",{id,rule:{down:+fields[0].value,up:+fields[1].value}});
}
async function netBlock(id){
  if(await ask({title:"暂停 "+netName(id)+" 联网？",body:[note(id),note("同一路径下的所有进程都会受影响，原限速将被替换。可随时恢复联网。")],ok:"断网",bad:true}))
    await netChange("netRule",{id,rule:{block:true}});
}
function netRows(force=false){
  const data=netUI.data, list=$("netRows"), src=netUI.source;
  const v=src?{...data,rates:data.appRates,totals:data.appTotals,rules:{}}:data;
  if(!list)return;
  const ids=[...new Set([...Object.keys(v.rules),...Object.keys(v.rates),...Object.keys(v.totals)])]
    .filter(id=>(netName(id)+" "+id).toLowerCase().includes(netUI.query.toLowerCase()));
  const {key,dir}=netOrder;
  const score=id=>{
    const [d,u]=(key==="total"?v.totals:v.rates)[id]||[0,0];
    return key==="down"?d:key==="up"?u:d+u;
  };
  const byName=(a,b)=>netCollator.compare(netName(a),netName(b))||netCollator.compare(a,b);
  ids.sort((a,b)=>{
    if(key==="name")return dir*byName(a,b);
    if(key==="auto"&&!!v.rules[a]!==!!v.rules[b])return v.rules[a]?-1:1;
    return dir*(score(a)-score(b))||byName(a,b);
  });
  // Keep rows stationary while the user is choosing an action.
  const old=new Map([...list.children].map(n=>[n.dataset.id,n]));
  const stable=!force&&(list.matches(":hover")||list.contains(document.activeElement));
  for(const id of ids){
    const r=v.rules[id], [d,u]=v.rates[id]||[0,0], [a,b]=v.totals[id]||[0,0];
    let row=old.get(id);old.delete(id);
    const shared=!!(v.cores?.[id]||v.relayRates[id]||v.relayTotals[id]);
    const local=v.localTotals[id]||[0,0], direct=local[0]+local[1], tunnel=Math.max(0,a+b-direct);
    const route=direct&&tunnel?"本机代理 + 隧道":direct?"本机代理":tunnel?"虚拟网卡":v.localRates[id]?"本机代理":"虚拟网卡";
    const state=src?route:shared?"共享代理 · 已保护":netState(r);
    const editable=!src&&!shared&&!!id&&!id.startsWith("@")&&v.on&&(!netUI.period||netUI.period==="session"||!!r||!!v.rates[id]);
    if(!row || row.dataset.state!==state || row.dataset.edit!==String(editable)){
      const actions=el("div",{className:"netActions"});
      if(src)actions.append(el("span",{className:"netVia"},route));
      else if(shared)actions.append(r?act("解除",()=>netChange("netRule",{id,rule:{}})):el("span",{className:"netVia",title:"限制代理会影响多个应用"},"已保护"));
      else if(editable){
        if(r)actions.append(act(r.block?"恢复联网":"解除",()=>netChange("netRule",{id,rule:{}})));
        if(!r?.block)actions.append(act("限速",()=>netEdit(id)),act("断网",()=>netBlock(id),{className:"btn bad"}));
      }
      const fresh=el("div",{className:"netRow"},el("div",{title:id.startsWith("@image:")?netLabel(id)+"（路径不可读）":id},el("b",{},netName(id)),el("small",{},src?"":shared?netLabel(id):state)),el("span"),el("span"),el("span"),actions);
      fresh.dataset.id=id;fresh.dataset.state=state;fresh.dataset.edit=String(editable);
      if(row)row.replaceWith(fresh);else list.append(fresh);
      row=fresh;
    }
    setText(row.querySelector("b"),netName(id));
    setText(row.children[1],netSpeed(d));setText(row.children[2],netSpeed(u));
    setText(row.children[3],netBytes(a+b));row.children[3].title="下载 "+netBytes(a)+" · 上传 "+netBytes(b)+(src?" · 本机代理 "+netBytes(direct)+" · 隧道 "+netBytes(tunnel):"");
    if(!stable)list.append(row);
  }
  for(const row of old.values())row.remove();
  $("netEmpty").hidden=ids.length>0;
}
function netTab(source,label){
  return el("button",{className:"btn mode small","aria-pressed":String(netUI.source===source),onclick:()=>{
    if(netUI.source===source)return;
    netUI.source=source;netUI.query="";draw();
  }},label);
}
function netPaint(){
  const v=netUI.data;
  if(!$("netRows"))return;
  const speed=netSum(v.rates),total=netSum(v.totals);
  setText($("netCombined"),(netUI.period==="session"?"本次用量 ":"合计 ")+netBytes(total[0]+total[1]));
  const max=Math.max(1024,...netUI.points.flat());
  for(let i=0;i<2;i++){
    setText($("netSpeed"+i),netSpeed(speed[i]));
    setText($("netUsage"+i),netBytes(total[i]));
    $("netLine"+i).setAttribute("points",netUI.points.map((a,j)=>[(60-netUI.points.length+j)*12,70-a[i]*66/max].join(",")).join(" "));
  }
  netRows();
}
function netGraph(){
  const g=svg("svg",{viewBox:"0 0 708 76",class:"chart netGraph","aria-hidden":"true",preserveAspectRatio:"none"});
  for(let y=4;y<=70;y+=22)g.append(svg("line",{x1:0,x2:708,y1:y,y2:y}));
  for(let i=0;i<2;i++)g.append(svg("polyline",{id:"netLine"+i,stroke:i?"var(--cpu)":"var(--go)"}));
  return g;
}
page.network={
 sub:()=>netUI.data?.on?(S.page==="network"?"↓ "+netSpeed(netSum(netUI.data.rates)[0]):"监控中"):"",
 make(){
  const v=netUI.data;
  const head=el("div",{className:"row"},el("h1",{},"网络"),el("span",{className:"push"}),
    v&&el("label",{className:"switch netSave",title:"关闭后仍在内存中统计本次用量，原有历史保留。"},"保存流量历史",
      el("input",{type:"checkbox",role:"switch","data-act":"",checked:v.history,onchange:e=>netChange("networkHistory",{on:e.target.checked})})),
    v&&S.info.canFan&&act(v.on?"停止监控":"开启监控",()=>netEnable(!v.on),{className:v.on?"btn":"go"}));
  if(!v){queueMicrotask(()=>netRead(false));return [head,note("正在读取网络监控…")];}
  const days=["session","","month",...v.dates.filter(x=>x!==v.today).sort().reverse()];
  const period=el("select",{ariaLabel:"流量日期",onchange:e=>{netUI.period=e.target.value;netRead(false);}},
    days.map(id=>el("option",{value:id,selected:netUI.period===id},id==="session"?"本次运行":id==="month"?"本月":id||"今日")));
  queueMicrotask(netPaint);
  return [head,v.warning&&el("div",{className:"warn bad"},v.warning),
   !S.info.canFan&&el("div",{className:"warn"},"监控和管理网络需要管理员权限。",act("以管理员身份重新启动",elevate)),
   !v.on&&note("开启后显示实时网速，最小化到托盘后继续监控。"),
   panel(null,el("div",{className:"row"},el("h2",{},"出口网速"),el("span",{className:"meta"},"最近 60 次采样"),el("span",{className:"push"}),el("b",{id:"netCombined",title:"下载与上传合计。本次用量只统计 Deck Hub 启动后开启监控的时间，退出清零。"}),v.history?period:note("仅内存 · 退出清零")),
     el("div",{className:"netMetrics"},["↓ 下载","↑ 上传"].map((label,i)=>el("div",{},el("b",{},label),el("strong",{id:"netSpeed"+i}),el("span",{id:"netUsage"+i})))),netGraph()),
   panel(null,el("div",{className:"row"},netTab(false,"网络出口"),netTab(true,"代理来源"),el("span",{className:"push"}),el("input",{className:"netSearch",type:"search",placeholder:"搜索应用",ariaLabel:"搜索应用",value:netUI.query,oninput:e=>{netUI.query=e.target.value;netRows();}})),
    netUI.source?note((v.proxy||"未检测到活动的本机代理或隧道")+"。以下为应用侧估算，不重复计入出口总量。"):
      v.proxy&&el("div",{className:"netProxy"},el("b",{},"代理已识别"),el("span",{},v.proxy)),
    el("div",{className:v.history?"netHistory":"netLive"},netHead(),el("div",{id:"netRows"})),el("p",{className:"note",id:"netEmpty"},"暂无匹配的网络活动。"),
    note(netUI.source?"只读统计。系统代理按本机 TCP 连接识别，隧道按虚拟网卡识别。加密、压缩和短连接可能使两侧流量不同。":"仅对直连流量执行限速和断网，退出程序时解除。共享代理受保护，可在「代理来源」查看使用它的应用。"))];
 }
};
async function netRead(sample){
 const seq=++netUI.seq;
 try{
  const v=await call("network",{id:netUI.period});
  if(seq!==netUI.seq)return;
  const prev=netUI.data;netUI.data=v;
  if(sample&&v.on){netUI.points.push(netSum(v.rates));if(netUI.points.length>60)netUI.points.shift();}
  if(S.page!=="network")return;
  if(!prev||prev.proxy!==v.proxy||prev.history!==v.history||prev.on!==v.on||prev.warning!==v.warning||prev.today!==v.today||prev.dates.length!==v.dates.length||!sample&&!busy.has("network"))draw();
  else{netPaint();rail();}
 }catch(e){if(S.page==="network")say("err","无法读取网络监控",e.message);}
}
setInterval(()=>{if(S.page==="network"&&!document.hidden&&!busy.has("network"))netRead(true);},1000);



