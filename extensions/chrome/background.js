"use strict";

const api = globalThis.browser || chrome;
const bypass = new Map();
let hiding = 0;

async function chooseInRaptor(message) {
  const port = api.runtime.connectNative("studio.champ.raptor");
  return new Promise(resolve => {
    let settled = false;
    const finish = result => {
      if (settled) return;
      settled = true;
      clearTimeout(timeout);
      resolve(result);
      try { port.disconnect(); } catch {}
    };
    const timeout = setTimeout(() => finish({error:"Raptor did not reply in time."}), message.type === "ping" ? 5000 : 130000);
    port.onMessage.addListener(reply => {
      if (reply?.error) finish({error:reply.error});
      else finish({accepted:reply?.accepted === true, ready:reply?.ready === true});
    });
    port.onDisconnect.addListener(disconnected => {
      const error = api.runtime.lastError?.message || disconnected?.error?.message;
      finish({error:error || "Raptor disconnected before replying."});
    });
    try { port.postMessage(message); }
    catch { finish({error:"Could not send a message to Raptor."}); }
  });
}

api.action.onClicked.addListener(async () => {
  const result = await chooseInRaptor({type:"ping"}).catch(error => ({error:error.message}));
  const title = result.ready ? "Raptor is connected" :
    "Raptor: " + (result.error || "Update the Raptor application.") + " Run Settings → Extensions → Set up again.";
  await api.action.setTitle({title});
  await api.action.setBadgeBackgroundColor({color:result.ready ? "#238650" : "#b8303f"});
  await api.action.setBadgeText({text:result.ready ? "OK" : "!"});
});

api.runtime.onMessage.addListener((message, sender, respond) => {
  if (!sender.tab || sender.tab.incognito) { respond(false); return; }
  if (message?.type === "keep" && typeof message.url === "string") {
    const expires = Date.now() + 10000;
    bypass.set(message.url, expires);
    setTimeout(() => { if (bypass.get(message.url) === expires) bypass.delete(message.url); }, 10000);
    respond(true);
    return;
  }
  if (message?.type !== "download") return;
  chooseInRaptor({url:message.url, urls:message.urls, name:message.name}).then(respond,error => respond({error:error.message}));
  return true;
});

api.downloads.onCreated.addListener(async item => {
  if ((bypass.get(item.url) || 0) > Date.now()) { bypass.delete(item.url); return; }
  const url = item.finalUrl || item.url;
  if (!/^https?:\/\//i.test(url) || item.incognito || item.paused || item.state !== "in_progress" || (item.danger && item.danger !== "safe")) return;
  try { await api.downloads.pause(item.id); }
  catch { return; }
  if (++hiding === 1) {
    try { await api.downloads.setUiOptions?.({enabled:false}); } catch {}
  }
  let accepted = false;
  try { ({accepted} = await chooseInRaptor({url,name:(item.filename || "").split(/[\\/]/).pop()})); }
  catch {}
  try {
    if (accepted) {
      await api.downloads.cancel(item.id);
      await api.downloads.erase({id:item.id});
    } else await api.downloads.resume(item.id);
  } catch {} finally {
    if (--hiding === 0) {
      try { await api.downloads.setUiOptions?.({enabled:true}); } catch {}
    }
  }
});
