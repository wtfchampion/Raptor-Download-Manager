"use strict";

const extension = globalThis.browser || chrome;
const supported = anchor => /^https?:\/\//i.test(anchor.href);
const direct = /\.(zip|7z|rar|tar|gz|tgz|bz2|xz|zst|exe|msi|iso|img|dmg|apk|deb|rpm|bin|torrent|csv)(?:$)/i;
let action, replay = null;

function hideAction() {
  action?.remove();
  action = null;
}

function showSelection() {
  hideAction();
  const selection = window.getSelection();
  if (!selection || selection.isCollapsed) return;
  const urls = new Set();
  for (let index = 0; index < selection.rangeCount; index++) {
    const range = selection.getRangeAt(index);
    const root = range.commonAncestorContainer;
    const container = root.nodeType === Node.ELEMENT_NODE ? root : root.parentElement;
    const own = container?.closest("a[href]");
    if (own && supported(own)) urls.add(own.href);
    for (const anchor of (container?.querySelectorAll("a[href]") || [])) {
      if (urls.size >= 100) break;
      if (supported(anchor) && range.intersectsNode(anchor)) urls.add(anchor.href);
    }
  }
  if (urls.size < 2) return;
  const area = selection.getRangeAt(selection.rangeCount-1).getBoundingClientRect();
  action = document.createElement("div");
  action.style.cssText = "position:fixed;z-index:2147483647;left:" + Math.max(4,Math.min(area.right,innerWidth-195)) +
    "px;top:" + Math.max(4,Math.min(area.bottom+6,innerHeight-45)) + "px";
  const shadow = action.attachShadow({mode:"closed"});
  const button = document.createElement("button");
  button.type = "button";
  button.style.cssText = "background:#a4ed44;color:#141810;padding:8px 12px;border:1px solid #314324;border-radius:0;cursor:pointer;font:bold 13px system-ui";
  button.textContent = "Download " + urls.size + " links";
  button.addEventListener("pointerdown",event => event.preventDefault());
  button.addEventListener("click",async event => {
    if (!event.isTrusted) return;
    button.disabled = true;
    try {
      const result = await extension.runtime.sendMessage({type:"download",urls:[...urls]});
      if (result?.accepted) hideAction();
      else {
        button.textContent = result?.error ? "Raptor connection failed" : "Send to Raptor again";
        button.title = result?.error || "";
        button.disabled = false;
      }
    } catch {
      button.textContent = "Raptor unavailable";
      button.title = "Reload this tab after installing or updating the Raptor extension.";
      button.disabled = false;
    }
  });
  shadow.append(button);
  document.documentElement.append(action);
}

document.addEventListener("pointerup",event => {
  if (event.isTrusted && event.target !== action) showSelection();
},true);
document.addEventListener("keydown",event => { if (event.key === "Escape") hideAction(); },true);

document.addEventListener("click",async event => {
  const anchor = event.composedPath().find(node => node instanceof HTMLAnchorElement && node.hasAttribute("href"));
  if (!event.isTrusted || !anchor || anchor === replay || event.defaultPrevented || event.button !== 0 ||
      event.altKey || event.ctrlKey || event.metaKey || event.shiftKey || !supported(anchor) || !window.getSelection()?.isCollapsed) return;
  if (!anchor.hasAttribute("download") && !direct.test(new URL(anchor.href).pathname)) return;
  const url = anchor.href;
  event.preventDefault();
  event.stopImmediatePropagation();
  try {
    const result = await extension.runtime.sendMessage({type:"download",url,name:anchor.getAttribute("download") || ""});
    if (result?.accepted) return;
  } catch {}
  try { await extension.runtime.sendMessage({type:"keep",url}); } catch {}
  replay = anchor;
  try { anchor.click(); } finally { replay = null; }
},true);
