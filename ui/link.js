"use strict";
/* How the page talks to deck-core: through Tauri or, to work on the page in
   a browser, through the server of `go run -tags dev . -demo`. */
const T = window.__TAURI__;
const call = T
  ? (method, params = {}) => T.core.invoke("call", { method, params }).catch(e => { throw new Error(e); })
  : async (method, params = {}) => {
      const r = await (await fetch("/call", { method: "POST", body: JSON.stringify({ id: 1, method, params }) })).json();
      if (r.error) throw new Error(r.error);
      return r.result ?? null;
    };
const quitApp = () => T && T.core.invoke("quit");
const onCore = async f => {
  if (T) await T.event.listen("core", e => f(e.payload.event, e.payload.data));
  else new EventSource("/events").onmessage = e => { const m = JSON.parse(e.data); f(m.event, m.data); };
};
