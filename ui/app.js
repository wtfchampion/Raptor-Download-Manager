"use strict";

const by = id => document.getElementById(id);
const symbol = id => '<svg aria-hidden="true"><use href="#i-' + id + '"></use></svg>';
const escapeHTML = value => String(value ?? "").replace(/[&<>"']/g, char => ({ "&":"&amp;", "<":"&lt;", ">":"&gt;", '"':"&quot;", "'":"&#39;" }[char]));
const safe = escapeHTML;
const native = typeof window.raptorNative === "function";
const systemDark = matchMedia("(prefers-color-scheme: dark)");
const activityView = "activity";
const reducedMotion = matchMedia("(prefers-reduced-motion: reduce)");
const selected = new Set();
const busy = job => ["downloading", "pausing"].includes(job.state);
const stateLabels = {queued:"Queued",downloading:"Downloading",paused:"Paused",pausing:"Pausing",completed:"Completed",failed:"Failed"};
let snapshot, view = "", filter = "all", renderedRows = "", renderedQueues = "", renderedAdapters = "", shown = [];
let submitHandler, dialogKind = "", toastTimer, inFlight = false, dragDepth = 0, forceRefresh = false;
let adapterDraft = [], networkLayout = "";
let ruleDraft = [];
let routeAdapterLayout = "";
let inspected = "";
let renderedActivity = "";
let browserPrompt = "";
let selectionAnchor = "";
const pendingJob = job => job.state === "queued" || job.state === "paused";
const finishedJob = job => job.state === "completed" || job.state === "failed";
const dialog = by("dialog");
let dialogCloseTimer, panelCloseTimer;
let queueDeleteTimer, queueDeleteStarted = 0;

function closeDialog() {
  if (!dialog.open || dialog.classList.contains("is-closing")) return;
  if (dialogKind === "browser" && browserPrompt) {
    void rpc("browser:decide",{id:browserPrompt,name:"cancel"}).catch(() => {});
    browserPrompt = "";
  }
  if (reducedMotion.matches) { dialog.close(); return; }
  dialog.classList.add("is-closing");
  dialogCloseTimer = setTimeout(() => {
    dialog.close();
    dialog.classList.remove("is-closing");
  }, 180);
}

function showTransferPanel(visible) {
  const panel = by("transferPanel");
  if (visible) {
    if (!panel.hidden && !panel.classList.contains("is-closing")) return;
    clearTimeout(panelCloseTimer);
    panel.classList.remove("is-closing");
    panel.hidden = false;
  } else if (!panel.hidden && !panel.classList.contains("is-closing")) {
    if (reducedMotion.matches) { panel.hidden = true; return; }
    panel.classList.add("is-closing");
    panelCloseTimer = setTimeout(() => {
      panel.hidden = true;
      panel.classList.remove("is-closing");
    }, 180);
  }
}

async function rpc(action, fields = {}) {
  const payload = {action, ...fields};
  if (native) return await window.raptorNative(payload);
  const reply = await fetch("api", {method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(payload)});
  const result = await reply.json();
  if (!reply.ok) throw new Error(result.error || "The application could not complete this action.");
  return result;
}

function notify(message, error = false) {
  clearTimeout(toastTimer);
  const element = by("toast");
  element.textContent = message;
  element.classList.toggle("error", error);
  element.hidden = false;
  toastTimer = setTimeout(() => element.hidden = true, 4800);
}

async function refresh() {
  if (inFlight) { forceRefresh = true; return; }
  inFlight = true;
  try {
    snapshot = await rpc("state");
    snapshot.jobs ||= []; snapshot.queues ||= []; snapshot.network ||= [];
    snapshot.settings.presets ||= []; snapshot.settings.adapters ||= [];
    if (view && view !== activityView && !snapshot.queues.some(queue => queue.id === view)) view = "";
    const found = new Set(snapshot.jobs.map(job => job.id));
    for (const id of selected) if (!found.has(id)) selected.delete(id);
    render();
    if (snapshot.browser && !dialog.open) browserDialog(snapshot.browser);
  } catch (error) {
    const warning = by("warning");
    warning.textContent = String(error.message || error);
    warning.hidden = false;
  } finally {
    inFlight = false;
    if (forceRefresh) { forceRefresh = false; void refresh(); }
  }
}

async function act(action, fields = {}, message = "") {
  const result = await rpc(action, fields);
  await refresh();
  if (message) notify(message);
  return result;
}

function eventAction(callback) {
  return async event => {
    try { await callback(event); }
    catch (error) { notify(error.message || String(error), true); }
  };
}

function pickView(id) {
  view = id;
  inspected = "";
  filter = "all";
  by("search").value = "";
  selected.clear();
  selectionAnchor = "";
  by("tableScroll").scrollTop = 0;
  render();
}

function bytes(amount) {
  if (amount < 0) return "—";
  let unit = 0;
  while (amount >= 1000 && unit < 4) { amount /= 1000; unit++; }
  return amount.toLocaleString("en-US", {maximumFractionDigits:unit ? 3 : 0}) + " " + ["B","KB","MB","GB","TB"][unit];
}

function mb(amount) { return amount ? amount.toLocaleString("en-US",{maximumFractionDigits:4}) + " MB/s" : "Unlimited"; }
function host(url) { try { return new URL(url).hostname; } catch { return ""; } }

function theme(settings) {
  const root = document.documentElement;
  root.dataset.theme = settings.theme === "system" ? (systemDark.matches ? "dark" : "light") : settings.theme;
  root.dataset.density = settings.density;
  root.style.setProperty("--accent", settings.accent);
  const components = [1,3,5].map(offset => parseInt(settings.accent.slice(offset, offset + 2), 16) / 255);
  const light = components.map(value => value <= .04045 ? value/12.92 : Math.pow((value+.055)/1.055,2.4));
  const brightness = light[0]*.2126 + light[1]*.7152 + light[2]*.0722;
  root.style.setProperty("--accent-text", brightness >= .18 ? "#09151e" : "#ffffff");
}
systemDark.addEventListener("change", () => { if (snapshot) theme(snapshot.settings); });

function render() {
  if (!snapshot) return;
  theme(snapshot.settings);
  const queues = snapshot.queues;
  const queue = queues.find(item => item.id === view);
  const activity = view === activityView;
  const running = id => snapshot.queueStatus?.[id]?.running;
  const counts = new Map();
  for (const job of snapshot.jobs) counts.set(job.queue, (counts.get(job.queue) || 0) + 1);
  by("allCount").textContent = snapshot.jobs.length;
  by("library").classList.toggle("active", !queue && !activity);
  by("activityButton").classList.toggle("active", activity);
  if (activity) by("activityButton").setAttribute("aria-current","page");
  else by("activityButton").removeAttribute("aria-current");
  by("downloadPage").hidden = activity;
  by("activityPage").hidden = !activity;
  const queueMarkup = queues.map(item =>
    '<button class="nav ' + (item.id === view ? "active" : "") + '" data-queue="' + safe(item.id) + '" title="' + safe(item.name) + '">' +
    symbol("queue") + '<span>' + safe(item.name) + '</span>' +
    (running(item.id) ? '<i class="dot queue-live" title="Queue running"></i>' :
      item.schedule && !item.schedulePaused ? '<i class="dot queue-waiting" title="Waiting for schedule"></i>' : "") +
    '<span class="count">' + (counts.get(item.id) || 0) + '</span></button>').join("");
  if (queueMarkup !== renderedQueues) { by("queueList").innerHTML = queueMarkup; renderedQueues = queueMarkup; }
  by("version").textContent = "Version " + snapshot.version;
  by("speedLimit").textContent = mb(snapshot.settings.limit);
  by("liveSpeed").textContent = bytes(snapshot.speed) + "/s";
  const activitySpeed = by("activityCombinedSpeed");
  if (activitySpeed) activitySpeed.textContent = bytes(snapshot.aggregateSpeed || 0) + "/s";
  by("diskStatus").textContent = snapshot.diskTotal > 0 ? "Disk " + Math.round(snapshot.diskUsed/snapshot.diskTotal*100) + "%" : "";
  const networkMarkup = adapterStrip();
  if (networkMarkup !== renderedAdapters) { by("adapters").innerHTML = networkMarkup; renderedAdapters = networkMarkup; }
  if (dialog.open && dialogKind === "network") renderNetworkOptions();
  if (activity) { renderActivity(); return; }
  by("heading").textContent = queue?.name || "All downloads";
  by("description").textContent = queue ? (queue.running ? "This queue is running." : "Start this queue when you’re ready to download.") : "Manage your links, organize queues, and monitor every connection.";
  by("queueActions").hidden = !queue;
  const jobs = queue ? snapshot.jobs.filter(job => job.queue === queue.id) : snapshot.jobs;
  if (queue) {
    const status = snapshot.queueStatus?.[queue.id];
    const active = running(queue.id);
    by("startQueue").innerHTML = (active ? symbol("pause") : symbol("play")) +
      (active ? " Pause queue" : " Start queue");
    const label = queue.schedule ?
      (queue.running ? "Started manually" : queue.schedulePaused ? "Schedule paused" : active ? "Scheduled window open" : "Waiting for schedule") +
        " · Daily " + queue.schedule.start + "–" + queue.schedule.end :
      running(queue.id) ? "Queue running" : "Queue paused";
    const activeCount = status?.active || 0;
    const cap = Math.min(queue.concurrent || Infinity,snapshot.settings.simultaneous,jobs.filter(job => job.state !== "completed").length);
    by("description").textContent = label + " · " + activeCount + "/" + Math.max(activeCount,cap) + " active";
    by("deleteQueue").hidden = queue.id === "inbox";
  }
  by("statActive").textContent = jobs.filter(busy).length;
  by("statQueued").textContent = jobs.filter(job => job.state === "queued").length;
  by("statDone").textContent = jobs.filter(job => job.state === "completed").length;
  const needle = by("search").value.trim().toLowerCase();
  shown = jobs.filter(job =>
    (filter === "all" || (filter === "active" ? busy(job) : filter === "pending" ? pendingJob(job) : job.state === filter)) &&
    (!needle || [job.name, job.url].some(value => value.toLowerCase().includes(needle)))).slice().reverse();
  document.querySelectorAll("[data-filter]").forEach(button => button.classList.toggle("chosen", button.dataset.filter === filter));
  const nextRows = shown.map(row).join("");
  if (nextRows !== renderedRows) {
    updateRows(nextRows);
    renderedRows = nextRows;
  }
  const rowsSelected = shown.filter(job => selected.has(job.id));
  const chosen = jobs.filter(job => selected.has(job.id));
  const available = {
    pause:chosen.some(job => job.state === "queued" || job.state === "downloading"),
    resume:chosen.some(job => !busy(job) && job.state !== "completed"),
    move:chosen.some(job => queues.some(queue => queue.id !== job.queue)),
    adapter:chosen.some(job => job.state !== "completed"),
    openFolder:chosen.length === 1,
    remove:chosen.length > 0 && chosen.every(job => !busy(job)),
    raise:chosen.length > 0,
    lower:chosen.length > 0
  };
  document.querySelectorAll("[data-job-action]").forEach(button => button.disabled = !available[button.dataset.jobAction]);
  by("clearFinished").disabled = !jobs.some(finishedJob);
  by("selectedCount").textContent = selected.size + " selected";
  by("selectAll").checked = shown.length > 0 && rowsSelected.length === shown.length;
  by("selectAll").indeterminate = rowsSelected.length > 0 && rowsSelected.length < shown.length;
  by("selectAll").disabled = shown.length === 0;
  by("empty").hidden = shown.length > 0;
  by("emptyTitle").textContent = jobs.length ? "No matching downloads" : "Drop links to get started";
  by("emptyText").textContent = jobs.length ? "Try another search or filter." : "Paste links, drag them here, or add a whole batch.";
  by("emptyAdd").hidden = jobs.length > 0;
  by("warning").hidden = !snapshot.warning;
  by("warning").textContent = snapshot.warning || "";
  renderTransfer();
}

function updateRows(markup) {
  const body = by("rows");
  const fresh = document.createElement("tbody");
  fresh.innerHTML = markup;
  const existing = new Map(Array.from(body.rows, entry => [entry.dataset.entry, entry]));
  let cursor = body.firstElementChild;
  for (const item of Array.from(fresh.rows)) {
    const current = existing.get(item.dataset.entry);
    if (!current) { body.insertBefore(item, cursor); continue; }
    existing.delete(item.dataset.entry);
    current.className = item.className;
    Array.from(item.cells).forEach((cell, index) => {
      if (index === 0) current.cells[0].firstElementChild.checked = cell.firstElementChild.checked;
      else if (current.cells[index].innerHTML !== cell.innerHTML) current.cells[index].innerHTML = cell.innerHTML;
    });
    if (current !== cursor) body.insertBefore(current, cursor);
    cursor = current.nextElementSibling;
  }
  for (const old of existing.values()) old.remove();
}

function percentOf(job) {
  if (job.state === "completed") return 100;
  return job.total > 0 ? Math.max(0, Math.min(100, job.done/job.total*100)) : 0;
}

function progressBar(job, transfer, large = false) {
  const unknown = busy(job) && job.total < 0;
  const title = job.total >= 0 || job.state === "completed" ? Math.floor(percentOf(job)) + "%" : "Unknown total";
  if (transfer && job.total > 0) {
    const offset = value => value/job.total*100;
    const span = (entry, kind, received) => '<span class="' + kind + '" style="left:' + offset(entry.start) +
      '%;width:' + offset(received) + '%"></span>';
    const ranges = (transfer.complete || []).map(entry => span(entry,"finished",entry.end-entry.start)).join("");
    const active = transfer.active.map(entry => span(entry,"receiving",entry.end-entry.start) +
      (entry.received ? span(entry,"received",entry.received) : "")).join("");
    return '<div class="progress segments' + (large ? " large" : "") + '" title="' + title +
      ' · file segments" aria-label="' + title + ' · file segments">' + ranges + active +
      (transfer.parts > 1 && transfer.parts <= (large ? 96 : 48) ?
        '<i class="segment-marks" style="--step:' + offset(transfer.chunk) + '%"></i>' : "") + '</div>';
  }
  return '<div class="progress' + (unknown ? " unknown" : "") + (large ? " large" : "") +
    '" title="' + title + '"><span style="width:' + (unknown ? 29 : percentOf(job)) + '%"></span></div>';
}

function eta(seconds) {
  const rounded = Math.max(1, Math.ceil(seconds));
  const days = Math.floor(rounded/86400);
  const hours = Math.floor(rounded/3600)%24;
  const minutes = Math.floor(rounded/60)%60;
  const remainder = rounded%60;
  if (days) return days + "d " + hours + "h";
  if (hours) return hours + "h " + minutes + "m";
  return minutes ? minutes + "m " + remainder + "s" : remainder + "s";
}

function inspect(id) {
  inspected = id;
  render();
}

function renderTransfer() {
  const job = snapshot.jobs.find(entry => entry.id === inspected);
  showTransferPanel(!!job);
  if (!job) { inspected = ""; return; }
  by("transferMove").disabled = snapshot.queues.length < 2;
  const transfer = snapshot.transfers?.[job.id];
  const remaining = Math.max(0, job.total-job.done);
  by("transferName").textContent = job.name;
  by("transferName").title = job.name;
  by("transferState").textContent = stateLabels[job.state] || job.state;
  by("transferState").className = "transfer-status state-" + job.state;
  by("transferTotal").textContent = job.total >= 0 ? bytes(job.total) : "Unknown";
  by("transferDone").textContent = bytes(job.done);
  by("transferSpeed").textContent = job.speed > 0 ? bytes(job.speed) + "/s" : "—";
  by("transferETA").textContent = job.state === "completed" ? "Done" :
    job.state === "downloading" && job.total >= 0 ? (remaining === 0 ? "Finishing…" : job.averageSpeed > 0 ? eta(remaining/job.averageSpeed) : "Estimating…") : "—";
  by("transferPercent").textContent = job.total >= 0 ? percentOf(job).toFixed(1) + "%" : "";
  by("transferMap").innerHTML = progressBar(job,transfer,true);
  by("transferMode").textContent = transfer ? transfer.parts + (transfer.parts === 1 ? " segment" : " segments") +
    " · " + transfer.active.length + " active · " + transfer.parallel + " max in parallel" : job.detail || " ";
  by("transferDomain").textContent = host(job.source || job.url);
  by("transferDomain").title = job.source || job.url;
  const routes = snapshot.jobRoutes?.[job.id];
  const routeText = Object.hasOwn(snapshot.jobRoutes || {},job.id) ?
    (routes?.length ? routes.map(adapterName).join(" + ") : "Windows default") :
    (job.adapter ? adapterName(job.adapter) : "Follows connection rules");
  by("transferRoute").textContent = "Adapter: " + routeText;
  by("transferAdapter").disabled = job.state === "completed";
  const url = by("transferURL");
  if (url.value !== job.url) { url.value = job.url; url.title = job.url; }
}

function row(job) {
  const checked = selected.has(job.id);
  const percent = Math.floor(percentOf(job));
  const progress = job.total > 0 || busy(job) || job.state === "completed";
  const label = stateLabels[job.state] || job.state;
  const primary = busy(job) ? "pause" : job.state === "completed" ? "openFolder" : "resume";
  const primaryIcon = busy(job) ? "pause" : job.state === "completed" ? "folder" : "play";
  const primaryLabel = busy(job) ? "Pause download" : job.state === "completed" ? "Open download folder" : "Start or resume";
  return '<tr data-entry="' + safe(job.id) + '" class="' + (checked ? "selected " : "") + (job.id === inspected ? "inspected" : "") +
    '"><td class="select-col"><input type="checkbox" data-job="' + safe(job.id) + '"' +
    (checked ? " checked" : "") + ' aria-label="Select ' + safe(job.name) + '"></td><td><div class="file-entry"><span class="file-icon">' + symbol("file") +
    '</span><div><button type="button" class="file-name" aria-label="Details for ' + safe(job.name) + '" title="' + safe(job.name) + '">' + safe(job.name) + '</button><div class="file-meta" title="' + safe(job.url) + '">' +
    safe(host(job.url)) + '</div></div></div></td><td><div class="state-line state-' + safe(job.state) + '"><span>' + safe(label) + '</span>' +
    ((progress && (job.total > 0 || job.state === "completed")) ? "<span>" + percent + "%</span>" : "") + '</div>' +
    (progress ? progressBar(job,snapshot.transfers?.[job.id]) : "") +
    (job.detail ? '<div class="detail" title="' + safe(job.detail) + '">' + safe(job.detail) + '</div>' : "") +
    '</td><td>' + bytes(job.total >= 0 ? job.total : job.done || -1) + '</td><td data-job-speed>' + (job.speed ? bytes(job.speed) + "/s" : "—") +
    '</td><td class="row-control"><button class="icon subtle" data-job="' + safe(job.id) + '" data-row-action="' + primary + '" title="' + primaryLabel +
    '" aria-label="' + primaryLabel + '"' + (job.state === "pausing" ? " disabled" : "") + '>' + symbol(primaryIcon) + '</button></td></tr>';
}

function adapterStrip() {
  const adapters = snapshot.settings.adapters;
  const rule = snapshot.currentRule;
  const defaultChip = rule && (rule.adapter === "@windows" || snapshot.network.some(net => net.id === rule.adapter)) ?
    '<button class="adapter-chip selected" data-adapter="true" title="Current daily adapter rule"><i class="dot"></i><strong>' +
    safe(rule.start + "–" + rule.end + " · " + adapterName(rule.adapter)) + '</strong></button>' :
    (rule || !snapshot.network.some(net => adapters.includes(net.id))) ? '<span class="adapter-chip selected"><i class="dot"></i><strong>Windows default</strong></span>' : "";
  return defaultChip + snapshot.network.map(net => '<button class="adapter-chip ' +
    (adapters.includes(net.id) ? "selected " : "") + (net.internet === "Internet verified" || net.gateway ? "online" : "") +
    '" data-adapter="true" title="' + safe(net.isp || net.internet || (net.gateway ? "Gateway configured" : "Local connection")) +
    ' · ' + safe(net.addresses.join(", ")) + '"><i class="dot"></i><strong>' + safe(net.name) + '</strong>' +
    '<span data-net-rate="' + safe(net.id) + '"' + (net.speed ? '>' + bytes(net.speed) + '/s' : ' hidden>') + '</span>' +
    '<small class="adapter-traffic">' + bytes(net.traffic || 0) + '</small></button>').join("");
    // traffic is rendered in the adapter title for compact footer layout
}

function showDialog(kind, title, kicker, markup, label, submit) {
  clearTimeout(dialogCloseTimer);
  dialog.classList.remove("is-closing");
  dialogKind = kind;
  submitHandler = submit;
  by("dialogTitle").textContent = title;
  by("dialogKicker").textContent = kicker;
  by("dialogBody").innerHTML = markup;
  by("dialogError").hidden = true;
  by("dialogSubmit").textContent = label || "Save";
  by("dialogSubmit").hidden = !submit;
  by("dialogCancel").textContent = submit ? "Cancel" : "Close";
  if (!dialog.open) dialog.showModal();
  by("dialogBody").querySelector("[data-focus]")?.focus();
}

function dialogError(error) {
  by("dialogError").textContent = error.message || String(error);
  by("dialogError").hidden = false;
}

async function clipboard() {
  try { return (await (native ? rpc("clipboard") : navigator.clipboard.readText())).trim(); } catch { return ""; }
}

const looksLikeLinks = value => /https?:\/\/[^\s<>"`]+/i.test(value);
const targetQueue = () => view && view !== activityView ? view : "inbox";
function adapterName(id) {
  if (id === "@windows") return "Windows default";
  const adapter = snapshot.network.find(item => item.id === id);
  return adapter ? adapter.name : id.split("|")[0] + " (disconnected)";
}
function adapterOptions(selected, inherited) {
  const available = snapshot.network.map(item => [item.id,item.name + (item.isp ? " · " + item.isp : "")]);
  if (selected && selected !== "@windows" && !available.some(([id]) => id === selected)) {
    available.push([selected,adapterName(selected)]);
  }
  const rows = inherited ? [["","Follow connection rules"],["@windows","Windows default"],...available] :
    [["@windows","Windows default"],...available];
  return rows.map(([id,label]) => '<option value="' + safe(id) + '"' + (id === selected ? " selected" : "") + '>' + safe(label) + '</option>').join("");
}
function queueOptions(current, excluded = "") {
  return snapshot.queues.filter(queue => queue.id !== excluded).map(queue => '<option value="' + safe(queue.id) + '"' + (queue.id === current ? " selected" : "") + '>' + safe(queue.name) + '</option>').join("");
}

async function addLinks(input, queue, adapter = "", batch = false, name = "") {
  const outcome = await act("add",{input,queue,adapter,batch,name});
  notify(outcome.added + (outcome.added === 1 ? " link added" : " links added") + (outcome.skipped ? " · " + outcome.skipped + " skipped" : ""));
  return outcome;
}

async function reviewLinks(input, queue, adapter = "", forceBatch = false) {
  const links = await rpc("preview",{input});
  if (links.length === 1 && !forceBatch) return addLinks(links[0].url,queue,adapter);
  showDialog("batch","Review download links","DOWNLOADS",
    '<p>Select the links to add. Raptor keeps files from each site together in a folder named after that site.</p>' +
    '<div class="field-row"><label class="field">Add to queue<select id="batchQueue">' + queueOptions(queue) + '<option value="">Create new queue…</option></select></label>' +
    '<label class="field">Adapter<select id="batchAdapter">' + adapterOptions(adapter,true) + '</select></label></div>' +
    '<label class="field" id="batchNameField" hidden>Queue name<input id="batchQueueName" disabled required maxlength="45" placeholder="e.g. Games"></label>' +
    '<label><input id="selectBatch" type="checkbox" checked> Select all <span id="batchCount"></span></label>' +
    '<div class="batch-links" id="batchLinks" aria-label="Links to add">' + links.map((link,index) =>
      '<label class="batch-link"><input type="checkbox" value="' + index + '" checked><span><small>' +
      safe(link.site) + '</small><span title="' + safe(link.url) + '">' + safe(link.url) + '</span></span></label>').join("") +
    '</div>',"Add selected links",async () => {
      const checked = by("batchLinks").querySelectorAll("input:checked");
      if (!checked.length) throw new Error("Select at least one link.");
      const queue = by("batchQueue").value;
      const name = queue ? "" : by("batchQueueName").value.trim();
      if (!queue && !name) throw new Error("Enter a name for the new queue.");
      await addLinks(Array.from(checked,input => links[Number(input.value)].url).join("\n"),queue,by("batchAdapter").value,true,name);
    });
  const queueSelect = by("batchQueue");
  const queueName = by("batchQueueName");
  queueSelect.onchange = () => {
    const creating = queueSelect.value === "";
    by("batchNameField").hidden = queueName.disabled = !creating;
    if (creating) queueName.focus();
  };
  const all = by("selectBatch");
  const items = by("batchLinks");
  const showCount = () => {
    const count = items.querySelectorAll("input:checked").length;
    by("batchCount").textContent = "(" + count + " of " + links.length + ")";
    all.checked = count === links.length;
    all.indeterminate = count > 0 && count < links.length;
  };
  all.onchange = () => { items.querySelectorAll("input").forEach(input => input.checked = all.checked); showCount(); };
  items.onchange = showCount;
  showCount();
  return false;
}

function addDialog(bulk, initial = "", read = false) {
  if (!snapshot) return;
  showDialog("add", bulk ? "Paste multiple links" : "Add a download", "DOWNLOADS",
    '<p>' + (bulk ? "Paste a list of HTTP or HTTPS links. Raptor can extract them from copied text." : "Paste a direct HTTP or HTTPS download link.") + '</p>' +
    '<label class="field">Download ' + (bulk ? 'links<textarea id="linkText" data-focus required spellcheck="false" placeholder="One link per line"></textarea>' :
    'link<input id="linkText" data-focus required spellcheck="false" placeholder="https://example.com/file.zip">') + '</label>' +
    '<button type="button" id="readClipboard" class="btn small">' + symbol("link") + 'Paste from clipboard</button>' +
    '<div class="field-row"><label class="field">Add to queue<select id="linkQueue">' + queueOptions(targetQueue()) + '</select></label>' +
    '<label class="field">Adapter<select id="linkAdapter">' + adapterOptions("",true) + '</select></label></div>', bulk ? "Review links" : "Add to queue", () =>
      reviewLinks(by("linkText").value, by("linkQueue").value, by("linkAdapter").value, bulk));
  by("linkText").value = initial;
  const field = by("linkText");
  by("readClipboard").onclick = async () => {
    const value = await clipboard();
    if (!field.isConnected) return;
    if (!looksLikeLinks(value)) { dialogError("No links found in the clipboard. Press Ctrl+V to paste manually."); return; }
    if (!bulk && (/\s/.test(value) || (value.match(/https?:\/\//gi) || []).length > 1)) { addDialog(true,value); return; }
    field.value = value;
    by("dialogError").hidden = true;
    field.focus();
  };
  if (read) void clipboard().then(value => {
    if (!field.isConnected || field.value || !looksLikeLinks(value)) return;
    if (!bulk && (/\s/.test(value) || (value.match(/https?:\/\//gi) || []).length > 1)) addDialog(true,value);
    else field.value = value;
  });
}

function proxyModes(current, inherit = false) {
  const modes = [["system","Windows proxy"],["direct","No proxy"],["socks5","Custom SOCKS5"]];
  if (inherit) modes.unshift(["","Follow global settings"]);
  return modes.map(([mode,label]) => '<option value="' + mode + '"' + (current === mode ? " selected" : "") + '>' + label + '</option>').join("");
}

function proxyDialog() {
  if (!snapshot) return;
  const proxy = snapshot.settings.proxy || {};
  const fallback = snapshot.settings.proxyFallback || {};
  showDialog("proxy","Proxy settings","CONNECTIONS",
    '<label class="field">Proxy mode<select id="proxyMode">' + proxyModes(proxy.mode || "system") + '</select></label>' +
    '<div id="proxySocks" class="proxy-fields"><label class="field">SOCKS5 server<input id="proxyAddress" type="password" autocomplete="off" spellcheck="false" value="' +
    safe(proxy.address) + '" placeholder="host:port"></label>' +
    '<p>Select queues that should use SOCKS5. If none are selected, all queues use it. Other queues connect directly unless overridden in Queue settings.</p>' +
    '<div id="proxyQueues" class="batch-links">' + snapshot.queues.map(queue => '<label class="batch-link"><input type="checkbox" value="' + safe(queue.id) + '"' +
      (proxy.queues?.includes(queue.id) ? " checked" : "") + '> ' + safe(queue.name) + '</label>').join("") + '</div></div>' +
    '<label class="field">Fallback after connection failures<select id="fallbackMode">' +
    [["","Off"],["system","Windows proxy"],["socks5","Custom SOCKS5"]].map(([value,label]) =>
      '<option value="' + value + '"' + (value === (fallback.mode || "") ? " selected" : "") + '>' + label + '</option>').join("") + '</select></label>' +
    '<label class="field" id="fallbackCount">Failed attempts before switching<input id="fallbackAfter" type="number" min="1" max="30" value="' +
    (snapshot.settings.proxyAfter || 10) + '"></label>' +
    '<label class="field" id="fallbackServer">Fallback SOCKS5 server<input id="fallbackAddress" type="password" autocomplete="off" spellcheck="false" placeholder="host:port" value="' +
    safe(fallback.address) + '"></label>',
    "Save proxy",async () => {
      await updateSettings({proxy:{mode:by("proxyMode").value,address:by("proxyAddress").value.trim(),
        queues:Array.from(by("proxyQueues").querySelectorAll("input:checked"),input => input.value)},
        proxyFallback:{mode:by("fallbackMode").value,address:by("fallbackMode").value === "socks5" ? by("fallbackAddress").value.trim() : ""},
        proxyAfter:Number(by("fallbackAfter").value)},"Proxy saved");
    });
  const toggle = () => {
    by("proxySocks").hidden = by("proxyMode").value !== "socks5";
    by("fallbackCount").hidden = by("fallbackAfter").disabled = !by("fallbackMode").value;
    by("fallbackServer").hidden = by("fallbackAddress").disabled = by("fallbackMode").value !== "socks5";
  };
  by("proxyMode").onchange = toggle;
  by("fallbackMode").onchange = toggle;
  toggle();
}

function renderActivity() {
  if (!snapshot) return;
  const range = by("activityRange");
  const history = snapshot.history || {};
  const key = [range.value,new Date().toDateString(),JSON.stringify(history),snapshot.aggregateSpeed || 0].join("|");
  if (key === renderedActivity) return;
  renderedActivity = key;
  const days = [];
  for (let offset = Number(range.value) - 1; offset >= 0; offset--) {
    const date = new Date();
    date.setDate(date.getDate() - offset);
    const key = [date.getFullYear(),String(date.getMonth()+1).padStart(2,"0"),String(date.getDate()).padStart(2,"0")].join("-");
    const stats = history[key];
    days.push({label:date.toLocaleDateString("en-US",{month:"short",day:"numeric"}),key,volume:stats?.bytes || 0,
      rate:stats?.seconds ? stats.bytes/stats.seconds : 0});
  }
  const chart = (field, name, format) => {
    const peak = days.reduce((best,day) => day[field] > best[field] ? day : best,days[0]);
    const left = 88, right = 470, top = 15, bottom = 99;
    const maximum = peak[field] ? Math.max(2,Math.ceil(peak[field])) : 0;
    const yPosition = value => bottom - (bottom-top)*value/(maximum || 1);
    const dots = days.map((day,index) => [left + (right-left)*index/(days.length-1),yPosition(day[field])]);
    const ticks = (maximum ? [maximum,maximum/2,0] : [0]).map(value => {
      const position = yPosition(value);
      return '<path class="chart-axis" d="M' + left + ' ' + position + 'H' + right + '"/>' +
        '<text x="' + (left-8) + '" y="' + position + '" text-anchor="end" dominant-baseline="middle">' + format(value) + '</text>';
    }).join("");
    const line = dots.reduce((path,[x,y],index) => {
      if (!index) return "M" + x + "," + y;
      const [previousX,previousY] = dots[index-1];
      const middle = (previousX+x)/2;
      return path + " C" + middle + "," + previousY + " " + middle + "," + y + " " + x + "," + y;
    },"");
    return '<section class="activity-chart"><strong>' + name + '</strong><span>' +
      (peak[field] ? 'Peak: ' + format(peak[field]) + ' on ' + peak.label : 'No activity in this period') +
      '</span><svg viewBox="0 0 480 128" role="img" aria-label="' + name + ' by day">' +
      '<path class="chart-axis" d="M' + left + ' ' + top + 'V' + bottom + '"/>' + ticks +
      '<path class="chart-fill" d="' + line + ' L' + right + ',' + bottom + ' L' + left + ',' + bottom +
      ' Z"/><path class="chart-line" d="' + line + '"/>' +
      (days.length <= 30 ? dots.map(([x,y],index) => '<circle cx="' + x + '" cy="' + y + '" r="3"><title>' +
        days[index].label + ': ' + format(days[index][field]) + '</title></circle>').join("") : "") +
      '<text x="' + left + '" y="122">' + days[0].label + '</text><text x="' + right +
      '" y="122" text-anchor="end">' + days.at(-1).label + '</text></svg></section>';
  };
  const content = by("activityContent");
  const expanded = content.querySelector("details")?.open;
  content.innerHTML = '<p class="activity-total">Total downloaded: <strong>' + bytes(days.reduce((sum,day) => sum+day.volume,0)) + '</strong> <span class="activity-live">Combined adapter speed: <strong id="activityCombinedSpeed">' + bytes(snapshot.aggregateSpeed || 0) + '/s</strong></span></p>' +
    '<div class="activity-charts">' + chart("volume","Downloaded per day",bytes) + chart("rate","Average download speed",value => bytes(value) + "/s") + '</div>' +
    '<details class="activity-days"' + (expanded ? " open" : "") + '><summary>Daily values</summary><table><thead><tr><th>Date</th><th>Downloaded</th><th>Avg. speed</th></tr></thead><tbody>' +
    days.slice().reverse().map(day => '<tr><td>' + day.key + '</td><td>' + bytes(day.volume) + '</td><td>' +
      (day.rate > 0 ? bytes(day.rate) + '/s' : '—') + '</td></tr>').join("") + '</tbody></table></details>';
}

function settingsDialog() {
  if (!snapshot) return;
  const settings = snapshot.settings;
  const options = (values, current) => values.map(([value,label]) => '<option value="' + value + '"' + (value === current ? " selected" : "") + '>' + label + '</option>').join("");
  showDialog("settings","Settings","PREFERENCES",
    '<div class="presets" aria-label="Settings pages"><button type="button" id="settingsGeneralTab" class="btn small" aria-pressed="true">General</button>' +
    '<button type="button" id="settingsExtensionsTab" class="btn small" aria-pressed="false">Extensions</button></div>' +
    '<div id="settingsGeneral" class="dialog-body settings-page"><label class="field">Default download folder<span class="inline-field"><input required id="settingFolder" value="' + safe(settings.folder) + '">' +
    (native ? '<button id="chooseFolder" type="button" class="btn">' + symbol("folder") + 'Browse</button>' : "") +
    '</span><span class="hint">Applies to new downloads.</span></label>' +
    '<label class="field">Temporary download folder<span class="inline-field"><input id="settingTempFolder" spellcheck="false" placeholder="Default profile folder" value="' + safe(settings.tempFolder) + '">' +
    (native ? '<button id="chooseTempFolder" type="button" class="btn">' + symbol("folder") + 'Browse</button>' : "") +
    '</span><span class="hint">Leave blank to use the default. Downloads with saved progress keep their existing folder.</span></label>' +
    '<div class="field-row"><label class="field">Theme<select id="settingTheme">' + options([["dark","Dark"],["light","Light"],["system","Windows theme"]],settings.theme) +
    '</select></label><label class="field">Accent color<input id="settingAccent" type="color" value="' + safe(settings.accent) + '"></label></div>' +
    '<div class="field-row"><label class="field">List density<select id="settingDensity">' + options([["comfortable","Comfortable"],["compact","Compact"]],settings.density) +
    '</select></label><label class="field">Simultaneous downloads<input id="settingCount" type="number" min="1" max="8" required value="' + settings.simultaneous + '"></label></div>' +
    '<div class="field-row"><label class="field">After all downloads finish<select id="settingShutdown">' +
    options([[0,"Do nothing"],[-1,"Shut down immediately"],[1,"Shut down after 1 minute"],[60,"Shut down after 1 hour"],[120,"Shut down after 2 hours"]],settings.shutdownAfter || 0) +
    '</select></label><label class="field">Completion notifications<select id="settingNotify">' +
    options([[0,"Off"],[15,"Every 15 minutes"],[60,"Every hour"]],settings.notifyMinutes || 0) +
    '</select></label></div>' +
    '<label class="check"><input id="settingStartup" type="checkbox"' + (settings.startWithWindows ? " checked" : "") + '> Start Raptor with Windows</label>' +
    '<button type="button" id="checkUpdates" class="btn small">Check for updates on GitHub</button>' +
    '<label class="field">Connections per download<select id="settingConnections">' +
    options([[4,"4"],[8,"8"],[16,"16 (default)"],[32,"32 (maximum)"]],settings.connections || 16) +
    '</select><span class="hint">Applies live to downloads that support segments.</span></label>' +
    '<button type="button" id="openProxy" class="btn small">Proxy settings</button></div>' +
    '<div id="settingsExtensions" class="dialog-body settings-page" hidden>' +
    '<p>Send direct downloads to Raptor, or select multiple links on a web page and click <b>Download links</b>. Pick a queue, then start now or add for later.</p>' +
    '<div class="presets"><button type="button" class="btn small" data-install-extension="chrome">Set up Chrome</button>' +
    '<button type="button" class="btn small" data-install-extension="firefox">Set up Firefox</button></div>' +
    '<p>Setup opens the browser’s extension page and copies the path to paste into the file picker.</p>' +
    '<div id="extensionSetup" class="settings-page dialog-body" hidden><p id="extensionSteps" role="status"></p>' +
    '<label class="field">Path to paste<input id="extensionPath" readonly spellcheck="false"></label></div>' +
    '<p>Run setup again if you move the EXE. For files that require a browser session, use the browser to download.</p></div>',
    "Save settings",async () => {
      await updateSettings({
        folder:by("settingFolder").value,theme:by("settingTheme").value,accent:by("settingAccent").value,
        tempFolder:by("settingTempFolder").value,
        density:by("settingDensity").value,simultaneous:Number(by("settingCount").value),connections:Number(by("settingConnections").value),
        shutdownAfter:Number(by("settingShutdown").value),notifyMinutes:Number(by("settingNotify").value),startWithWindows:by("settingStartup").checked
      },"Settings saved");
    });
  if (native) for (const [button, field] of [["chooseFolder","settingFolder"],["chooseTempFolder","settingTempFolder"]]) by(button).onclick = async () => {
    try {
      const folder = await rpc("chooseFolder");
      if (folder && by(field)) by(field).value = folder;
    } catch (error) { dialogError(error); }
  };
  by("openProxy").onclick = proxyDialog;
  by("checkUpdates").onclick = eventAction(async () => {
    const result = await rpc("checkUpdates");
    if (result.version === snapshot.version) notify("Raptor is up to date.");
    else notify("New version " + result.version + " is available.");
    if (result.url) window.open(result.url,"_blank");
  });
  const showExtensions = active => {
    by("settingsGeneral").hidden = active;
    by("settingsExtensions").hidden = !active;
    by("dialogSubmit").hidden = active;
    by("settingsGeneralTab").setAttribute("aria-pressed",!active);
    by("settingsExtensionsTab").setAttribute("aria-pressed",active);
    by("dialogError").hidden = true;
  };
  by("settingsGeneralTab").onclick = () => showExtensions(false);
  by("settingsExtensionsTab").onclick = () => showExtensions(true);
  by("extensionPath").onfocus = event => event.target.select();
  const setupButtons = by("settingsExtensions").querySelectorAll("[data-install-extension]");
  setupButtons.forEach(button => button.onclick = async () => {
    const browser = button.dataset.installExtension;
    const setup = by("extensionSetup");
    setupButtons.forEach(item => item.disabled = true);
    by("dialogError").hidden = true;
    setup.hidden = true;
    try {
      const result = await rpc("extensions:setup",{name:browser});
      if (!setup.isConnected) return;
      const page = browser === "chrome" ? "chrome://extensions" : "about:debugging#/runtime/this-firefox";
      const steps = browser === "chrome"
        ? "In Developer mode, click Reload if Raptor is already loaded from this folder. Otherwise remove the old copy, then click Load unpacked and paste the folder path."
        : "Click Reload for the existing add-on from this folder, or load the manifest as a temporary add-on. Load it again after restarting Firefox.";
      by("extensionSteps").textContent = "Raptor extension " + result.version + " is ready. " +
        (result.opened ? "" : "Open " + page + " in your browser. ") +
        (result.copied ? "Path copied. " : "Copy the path below. ") + steps;
      by("extensionPath").value = result.path;
      setup.hidden = false;
      if (!result.copied) by("extensionPath").focus();
    } catch (error) {
      if (setup.isConnected) dialogError(error);
    } finally { setupButtons.forEach(item => item.disabled = false); }
  });
}

function browserDialog(link) {
  browserPrompt = link.id;
  const choose = async name => {
    await rpc("browser:decide",{id:link.id,queue:by("browserQueue").value,name});
    browserPrompt = "";
    void refresh();
  };
  const urls = link.urls || [link.url];
  const summary = urls.length > 1
    ? '<p><strong>' + urls.length + ' selected links</strong></p><div class="batch-links">' +
      urls.map(url => '<div class="batch-link"><span title="' + safe(url) + '">' + safe(url) + '</span></div>').join("") + '</div>'
    : '<p><strong>' + safe(link.name) + '</strong><br><span class="detail" title="' + safe(link.url) + '">' + safe(host(link.url)) + '</span></p>';
  showDialog("browser","Browser download","DOWNLOADS",summary +
    '<label class="field">Add to queue<select id="browserQueue" data-focus>' + queueOptions(targetQueue()) + '</select></label>' +
    '<button type="button" class="btn small" id="browserLater">Add for later</button>',"Start now",() => choose("now"));
  by("dialogCancel").textContent = urls.length > 1 ? "Cancel" : "Keep in browser";
  by("browserLater").onclick = async () => {
    if (by("dialogSubmit").disabled) return;
    by("dialogSubmit").disabled = true;
    try { await choose("later"); closeDialog(); }
    catch (error) { dialogError(error); }
    finally { by("dialogSubmit").disabled = false; }
  };
}

async function updateSettings(change, message = "") {
  return await act("settings",{settings:{...snapshot.settings,...change}},message);
}

function speedDialog() {
  if (!snapshot) return;
  const settings = snapshot.settings;
  const defaults = [0,1,2,5];
  const button = (value, custom) => '<span class="preset-chip"><button type="button" class="btn small preset ' + (settings.limit === value ? "active" : "") +
    '" data-limit="' + value + '">' + mb(value) + '</button>' +
    (custom ? '<button type="button" class="icon subtle" data-forget="' + value + '" aria-label="Remove preset ' + mb(value) + '">' + symbol("close") + '</button>' : "") + '</span>';
  showDialog("speed","Download speed limit","BANDWIDTH",
    '<p>Set a single limit shared by all active downloads and connections.</p><div class="presets">' +
    defaults.map(value => button(value,false)).join("") + settings.presets.filter(value => !defaults.includes(value)).map(value => button(value,true)).join("") +
    '</div><label class="field">Custom limit (MB/s)<input id="customLimit" type="number" step="any" min="0.01" max="100000" placeholder="e.g. 3.5" required></label>' +
    '<label><input id="savePreset" type="checkbox" checked> Save as a preset</label>',"Apply custom limit",async () => {
      const limit = Number(by("customLimit").value);
      let presets = snapshot.settings.presets;
      if (by("savePreset").checked && !defaults.includes(limit) && !presets.includes(limit)) presets = [...presets,limit];
      await updateSettings({limit,presets},"Speed limit: " + mb(limit));
    });
  by("dialogBody").querySelectorAll("[data-limit]").forEach(element => element.onclick = async () => {
    try { const limit = Number(element.dataset.limit); await updateSettings({limit},"Speed limit: " + mb(limit)); closeDialog(); }
    catch (error) { dialogError(error); }
  });
  by("dialogBody").querySelectorAll("[data-forget]").forEach(element => element.onclick = async () => {
    try {
      const value = Number(element.dataset.forget);
      await updateSettings({presets:snapshot.settings.presets.filter(item => item !== value)},"Preset removed");
      speedDialog();
    } catch (error) { dialogError(error); }
  });
}

function networkDialog() {
  if (!snapshot) return;
  adapterDraft = [...snapshot.settings.adapters];
  ruleDraft = (snapshot.settings.routeRules || []).map(rule => ({...rule}));
  networkLayout = "";
  routeAdapterLayout = "";
  showDialog("network","Network connections","MULTI-CONNECTION",
    '<p>Choose preferred adapters for transfers. Raptor uses the Windows default route when none of the preferred adapters are available.</p>' +
    '<div class="presets"><button type="button" class="btn small" id="networkDefault">Use Windows default</button>' +
    '<button type="button" class="btn small" id="checkInternet">Check internet</button>' +
    '<button type="button" class="btn small" id="identifyISPs">Identify ISPs</button></div>' +
    '<div class="adapter-list" id="adapterOptions"></div><p>Identify ISPs uses Cloudflare and RIPEstat to look up each adapter’s public IP and network provider.</p>' +
    '<div class="rule-heading"><strong>Daily adapter rules</strong><button type="button" class="btn small" id="addRule">' + symbol("add") + 'Add rule</button></div>' +
    '<div id="routeRules" class="route-rules"></div>' +
    '<p>Times use the Windows clock. Rules cannot overlap. An adapter set on a download takes priority. Outside these windows, Raptor uses your default selection above.</p>',
    "Save connections", async () => {
      await updateSettings({adapters:adapterDraft,routeRules:ruleDraft},"Connection settings saved");
    });
  renderNetworkOptions();
  renderRouteRules();
  by("addRule").onclick = () => {
    ruleDraft.push({start:"02:00",end:"08:00",adapter:"@windows"});
    renderRouteRules();
    by("routeRules").querySelector("fieldset:last-child input")?.focus();
  };
  by("networkDefault").onclick = () => { adapterDraft = []; networkLayout = ""; renderNetworkOptions(); };
  by("checkInternet").onclick = async () => {
    try { await act("checkInternet"); } catch (error) { dialogError(error); }
  };
  by("identifyISPs").onclick = async () => {
    try { await act("identifyISPs"); } catch (error) { dialogError(error); }
  };
}

function renderRouteRules() {
  const rules = by("routeRules");
  rules.innerHTML = ruleDraft.map((rule,index) => '<fieldset class="route-rule"><legend class="sr">Rule ' + (index+1) +
    '</legend><label class="field">From<input type="time" required data-rule="start" value="' + safe(rule.start) + '"></label>' +
    '<label class="field">Until<input type="time" required data-rule="end" value="' + safe(rule.end) + '"></label>' +
    '<label class="field">Adapter<select data-rule="adapter">' + adapterOptions(rule.adapter,false) + '</select></label>' +
    '<button type="button" class="btn icon" data-remove-rule aria-label="Remove rule ' + (index+1) + '">' + symbol("trash") + '</button></fieldset>').join("");
  Array.from(rules.children).forEach((entry,index) => {
    entry.querySelectorAll("[data-rule]").forEach(input => input.oninput = () => { ruleDraft[index][input.dataset.rule] = input.value; });
    entry.querySelector("[data-remove-rule]").onclick = () => { ruleDraft.splice(index,1); renderRouteRules(); };
  });
  by("addRule").disabled = ruleDraft.length >= 24;
}

function renderNetworkOptions() {
  const options = by("adapterOptions");
  const actual = snapshot.network.map(adapter => ({...adapter}));
  for (const id of adapterDraft) if (!actual.some(adapter => adapter.id === id)) {
    actual.push({id,name:id.split("|")[0],addresses:[],internet:"Disconnected",gateway:false,offline:true});
  }
  const key = JSON.stringify(actual.map(net => [net.id,net.name,net.addresses,net.offline]));
  if (key !== networkLayout) {
    options.innerHTML = actual.length ? actual.map((net,index) =>
      '<label class="adapter-row"><input type="checkbox" data-network-index="' + index + '" ' + (adapterDraft.includes(net.id) ? "checked" : "") +
      '><span><strong>' + safe(net.name) + '</strong><small>' + safe(net.addresses.join(", ") || "No address available") + '</small><small class="adapter-isp"></small></span>' +
      '<span class="adapter-health"></span></label>').join("") : '<p>No active network adapters were found.</p>';
    options.querySelectorAll("input").forEach(input => input.onchange = () => {
      const id = actual[Number(input.dataset.networkIndex)].id;
      adapterDraft = input.checked ? [...new Set([...adapterDraft,id])] : adapterDraft.filter(item => item !== id);
      renderNetworkOptions();
    });
    networkLayout = key;
  }
  options.querySelectorAll(".adapter-health").forEach((node,index) => {
    const net = actual[index];
    node.textContent = (net.internet || (net.gateway ? "Gateway configured" : "Local / no gateway")) + (net.speed ? " · " + bytes(net.speed) + "/s" : "");
  });
  options.querySelectorAll(".adapter-isp").forEach((node,index) => {
    const net = actual[index];
    const summary = [net.publicIP,net.isp || net.ispStatus].filter(Boolean).join(" · ");
    node.textContent = summary;
    node.hidden = !summary;
  });
  by("networkDefault").classList.toggle("preset", adapterDraft.length === 0);
  by("checkInternet").disabled = actual.some(net => net.internet === "Checking…") || !snapshot.network.length;
  by("identifyISPs").disabled = actual.some(net => net.ispStatus === "Looking up…") || !snapshot.network.length;
  const routeLayout = JSON.stringify(snapshot.network.map(net => [net.id,net.name,net.isp]));
  if (routeLayout !== routeAdapterLayout) {
    by("routeRules").querySelectorAll('[data-rule="adapter"]').forEach((select,index) => {
      select.innerHTML = adapterOptions(ruleDraft[index].adapter,false);
    });
    routeAdapterLayout = routeLayout;
  }
}

function aboutDialog() {
  showDialog("about","About Raptor","CHAMP STUDIO",
    '<div class="brand"><span class="brand-icon" aria-hidden="true"></span><span><strong>Raptor Download Manager</strong><small>Version ' +
    safe(snapshot?.version || "") + '</small></span></div><p>Created by <strong>Champ Studio</strong><br>Developers: <strong>wtfchampion</strong>, <strong>Netrois</strong></p>' +
    '<div class="about-github-row"><button type="button" id="aboutGitHub" class="btn about-github"><span>wtfchampion on GitHub</span>' + symbol("arrow") + '</button>' +
    '<button type="button" id="aboutGitHubNetrois" class="btn about-github"><span>Netrois on GitHub</span>' + symbol("arrow") + '</button></div>' +
    '<div><button type="button" id="aboutTelegram" class="btn">Telegram ' + symbol("arrow") + '</button></div>',null,null);
  by("aboutTelegram").onclick = eventAction(() => act("about:telegram"));
  by("aboutGitHub").onclick = eventAction(() => act("about:github"));
  by("aboutGitHubNetrois").onclick = eventAction(() => act("about:github:netrois"));
}

function queueDialog(existing) {
  showDialog("queue",existing ? "Rename queue" : "New download queue","QUEUES",
    '<label class="field">Queue name<input id="queueName" data-focus required maxlength="45" placeholder="e.g. Games" value="' + safe(existing?.name) + '"></label>',
    existing ? "Rename queue" : "Create queue",async () => {
      const name = by("queueName").value.trim();
      await act(existing ? "queue:rename" : "queue:create",{id:existing?.id || "",name},existing ? "Queue renamed" : "Queue created");
      if (!existing) {
        const queue = snapshot.queues.find(item => item.name === name);
        if (queue) pickView(queue.id);
      }
    });
}

function queueSettingsDialog(queue) {
  const current = queue.schedule || {start:"02:00",end:"08:00"};
  showDialog("queue-options","Queue settings","DOWNLOAD QUEUES",
    '<p>' + safe(queue.name) + '</p><label class="field">Save downloads to<span class="inline-field"><input id="queueFolder" value="' +
    safe(queue.folder) + '" placeholder="' + safe(snapshot.settings.folder) + '">' +
    (native ? '<button type="button" id="browseQueueFolder" class="btn">' + symbol("folder") + 'Browse</button>' : "") +
    '</span><span class="hint">Leave blank to use the default folder. Downloads already started keep their destination.</span></label>' +
    '<label class="field">Simultaneous downloads in this queue<input type="number" min="0" max="8" step="1" required id="queueConcurrent" value="' +
    (queue.concurrent || 0) + '"><span class="hint">Enter 0 to inherit the global limit (' + snapshot.settings.simultaneous + '). The global limit still applies across all queues.</span></label>' +
    '<label class="field">Proxy policy<select id="queueProxy">' + proxyModes(queue.proxy || "",true) + '</select></label>' +
    '<label><input type="checkbox" id="queueShutdown"' + (queue.shutdownOnCompletion ? " checked" : "") + '> Shut down Windows when this queue finishes' +
    '<span class="hint">Windows may stop downloads in other queues.</span></label>' +
    '<label><input type="checkbox" id="queueScheduled"' + (queue.schedule ? " checked" : "") + '> Run on a daily schedule</label>' +
    '<div id="queueTimes" class="field-row"><label class="field">Start time<input type="time" required id="queueStartTime" value="' +
    safe(current.start) + '"></label><label class="field">Stop time<input type="time" required id="queueStopTime" value="' + safe(current.end) + '"></label></div>' +
    '<p>Raptor uses the Windows clock. An end time earlier than the start time runs past midnight. Leave Raptor running for scheduled downloads.</p>',
    "Save queue settings",async () => {
      const schedule = by("queueScheduled").checked ? {start:by("queueStartTime").value,end:by("queueStopTime").value} : null;
      const options = {folder:by("queueFolder").value,concurrent:Number(by("queueConcurrent").value),schedule,proxy:by("queueProxy").value,
        shutdownOnCompletion:by("queueShutdown").checked};
      await act("queue:options",{id:queue.id,options},"Queue settings saved");
    });
  const toggle = () => {
    const enabled = by("queueScheduled").checked;
    by("queueTimes").hidden = !enabled;
    by("queueStartTime").disabled = by("queueStopTime").disabled = !enabled;
  };
  by("queueScheduled").onchange = toggle;
  toggle();
  if (native) by("browseQueueFolder").onclick = async () => {
    try {
      const path = await rpc("chooseFolder");
      if (path && by("queueFolder")) by("queueFolder").value = path;
    } catch (error) { dialogError(error); }
  };
}

function confirmRemove(queue, ids) {
  const removingQueue = Boolean(queue);
  showDialog("remove",removingQueue ? "Remove queue?" : "Remove selected downloads?","MANAGE DOWNLOADS",
    '<p>' + (removingQueue ? 'Downloads from <strong>' + safe(queue.name) + '</strong> will move to General.' :
    'These entries and any partial files will be removed. Completed files stay on disk.') + '</p>',
    removingQueue ? "Remove queue" : "Remove",async () => {
      await (removingQueue ? act("queue:delete",{id:queue.id},"Queue removed") : act("job:remove",{ids},"Download list updated"));
      if (!removingQueue) render();
    });
}

async function jobAction(action, ids) {
  if (!ids.length) return;
  if (action === "openFolder") { await act(action,{id:ids[0]}); return; }
  if (action === "adapter") {
    const jobs = snapshot.jobs.filter(job => ids.includes(job.id) && job.state !== "completed");
    if (!jobs.length) { notify("Select an unfinished download.",true); return; }
    const current = jobs.every(job => job.adapter === jobs[0].adapter) ? jobs[0].adapter || "" : "";
    showDialog("job-adapter","Choose download adapter","CONNECTIONS",
      '<label class="field">Adapter<select id="jobAdapter">' + adapterOptions(current,true) + '</select></label>' +
      '<p>An explicit adapter overrides daily rules. Active downloads reconnect when their adapter changes; files that cannot resume may restart.</p>',
      "Save adapter",async () => {
        await act("job:adapter",{ids:jobs.map(job => job.id),adapter:by("jobAdapter").value},"Download adapter saved");
      });
    return;
  }
  if (action === "move") {
    if (snapshot.queues.length < 2) { notify("Create another queue first.",true); return; }
    const jobs = snapshot.jobs.filter(job => ids.includes(job.id));
    const current = jobs[0]?.queue;
    showDialog("move","Move downloads","QUEUES",'<label class="field">Destination<select id="moveQueue">' +
      queueOptions("",jobs.every(job => job.queue === current) ? current : "") + '</select></label>',"Move",async () => {
      await act("job:move",{ids,queue:by("moveQueue").value},"Download list updated");
      selected.clear(); render();
    });
    return;
  }
  if (action === "remove") { confirmRemove(null,ids); return; }
  await act("job:" + action,{ids});
}

function bind(id, action) { by(id).addEventListener("click",eventAction(action)); }

function bindResize(id, target, property, axis, direction = 1, pane = target) {
  const grip = by(id);
  const horizontal = axis === "x";
  const position = event => horizontal ? event.clientX : event.clientY;
  const size = () => horizontal ? pane.offsetWidth : pane.offsetHeight;
  const setSize = value => target.style.setProperty(property,Math.max(0,value) + "px");
  const reset = () => target.style.removeProperty(property);
  let drag;
  grip.onpointerdown = event => {
    if (event.button !== 0 || !event.isPrimary) return;
    drag = {pointer:event.pointerId, start:position(event), size:size()};
    grip.focus({preventScroll:true});
    grip.setPointerCapture(event.pointerId);
    document.body.dataset.resizing = axis;
    event.preventDefault();
  };
  grip.onpointermove = event => {
    if (drag?.pointer === event.pointerId) setSize(drag.size + direction * (position(event) - drag.start));
  };
  grip.onlostpointercapture = event => {
    if (drag?.pointer !== event.pointerId) return;
    drag = null;
    delete document.body.dataset.resizing;
  };
  grip.ondblclick = reset;
  grip.onkeydown = event => {
    const forward = horizontal ? "ArrowRight" : "ArrowDown";
    const backward = horizontal ? "ArrowLeft" : "ArrowUp";
    if (event.key === "Home") reset();
    else if (event.key === forward || event.key === backward) {
      setSize(size() + (event.key === forward ? 1 : -1) * direction * 16);
    } else return;
    event.preventDefault();
  };
}

bindResize("sidebarResize",document.querySelector(".shell"),"--sidebar-width","x",1,by("sidebar"));
bindResize("overviewResize",by("downloadOverview"),"--overview-height","y");
bindResize("transferHeightResize",by("transferPanel"),"--transfer-height","y",-1);
bindResize("transferWidthResize",by("transferPanel"),"--transfer-width","x");

if (native) {
  const animateFrameChange = async () => {
    const shell = document.querySelector(".shell");
    if (!shell) return rpc("frame",{name:"maximize"});
    shell.classList.remove("frame-changing");
    void shell.offsetWidth;
    shell.classList.add("frame-changing");
    try { await rpc("frame",{name:"maximize"}); }
    finally { setTimeout(() => shell.classList.remove("frame-changing"),260); }
  };
  by("windowBar").hidden = false;
  by("windowBar").parentElement.classList.add("custom-frame");
  const titleBar = by("windowDrag");
  let dragStart;
  titleBar.addEventListener("pointerdown",event => {
    if (event.button === 0 && event.pointerType === "mouse") {
      dragStart = {id:event.pointerId,x:event.clientX,y:event.clientY};
      titleBar.setPointerCapture(event.pointerId);
    }
  });
  titleBar.addEventListener("pointermove",eventAction(async event => {
    if (dragStart?.id !== event.pointerId || !(event.buttons & 1) ||
        Math.hypot(event.clientX - dragStart.x,event.clientY - dragStart.y) < 4) return;
    dragStart = null;
    await rpc("frame",{name:"drag"});
  }));
  titleBar.addEventListener("lostpointercapture",() => { dragStart = null; });
  titleBar.addEventListener("dblclick",eventAction(animateFrameChange));
  by("windowBar").querySelectorAll("[data-frame]").forEach(button =>
    button.onclick = eventAction(() => button.dataset.frame === "maximize" ? animateFrameChange() : rpc("frame",{name:button.dataset.frame})));
}
function closeMenu() { by("moreMenu").hidden = true; by("moreBtn").setAttribute("aria-expanded","false"); }
bind("moreBtn", () => {
  const menu = by("moreMenu");
  menu.hidden = !menu.hidden;
  by("moreBtn").setAttribute("aria-expanded",String(!menu.hidden));
});
document.addEventListener("click",event => { if (!event.target.closest(".menu-wrap")) closeMenu(); });
bind("bulkPaste", () => { closeMenu(); addDialog(true,"",true); });
bind("quickPaste", () => addDialog(false,"",true));
bind("emptyAdd", () => addDialog(false,"",true));
bind("topFolder", () => { closeMenu(); return act("openFolder",{queue:view === activityView ? "" : view}); });
bind("topSettings", () => { closeMenu(); settingsDialog(); });
bind("topQuit", () => { closeMenu(); return rpc("quit"); });
bind("sideSettings",settingsDialog);
bind("activityButton", () => pickView(activityView));
by("activityRange").onchange = renderActivity;
bind("topAbout", () => { closeMenu(); aboutDialog(); });
bind("sideAbout",aboutDialog);
bind("library", () => pickView(""));
bind("newQueue", () => { if (snapshot) queueDialog(null); });
bind("startQueue", () => {
  const queue = snapshot.queues.find(item => item.id === view);
  if (queue) {
    const active = snapshot.queueStatus?.[queue.id]?.running;
    return act(active ? "queue:stop" : "queue:start",{id:queue.id});
  }
});
bind("queueOptions", () => {
  const queue = snapshot.queues.find(item => item.id === view);
  if (queue) queueSettingsDialog(queue);
});
bind("renameQueue", () => {
  const queue = snapshot.queues.find(item => item.id === view);
  if (queue) queueDialog(queue);
});
const deleteQueueButton = by("deleteQueue");
const removeCurrentQueue = () => {
  const queue = snapshot.queues.find(item => item.id === view);
  if (queue) confirmRemove(queue);
};
deleteQueueButton.addEventListener("click", event => {
  if (event.ctrlKey || event.metaKey) removeCurrentQueue();
});
deleteQueueButton.addEventListener("pointerdown", event => {
  if (event.button !== 0 || event.ctrlKey || event.metaKey) return;
  queueDeleteStarted = Date.now();
  deleteQueueButton.style.setProperty("--hold-progress","0%");
  queueDeleteTimer = setInterval(() => {
    const progress = Math.min(100,(Date.now()-queueDeleteStarted)/30);
    deleteQueueButton.style.setProperty("--hold-progress",progress+"%");
    if (progress >= 100) {
      clearInterval(queueDeleteTimer);
      queueDeleteTimer = 0;
      removeCurrentQueue();
    }
  },50);
});
["pointerup","pointerleave","pointercancel"].forEach(type => deleteQueueButton.addEventListener(type, () => {
  if (queueDeleteTimer) clearInterval(queueDeleteTimer);
  queueDeleteTimer = 0;
  deleteQueueButton.style.setProperty("--hold-progress","0%");
}));
bind("clearFinished", () => showDialog("clear","Clear finished downloads?","MANAGE DOWNLOADS",
  '<p>Remove completed and failed entries from ' + (view ? "this queue" : "all queues") + '. Completed files stay on disk; partial files for failed downloads are removed.</p>',
  "Clear finished",() => act("job:clear",{queue:view},"Finished downloads cleared")));
bind("speedBtn",speedDialog);
bind("networkBtn",networkDialog);
by("adapters").addEventListener("click",event => { if (event.target.closest("[data-adapter]")) networkDialog(); });
by("queueList").addEventListener("click",event => {
  const button = event.target.closest("[data-queue]");
  if (button) pickView(button.dataset.queue);
});
by("search").addEventListener("input",render);
document.querySelectorAll("[data-filter]").forEach(button => button.onclick = () => { filter = button.dataset.filter; render(); });
by("selectAll").addEventListener("change",event => {
  for (const job of shown) if (event.target.checked) selected.add(job.id); else selected.delete(job.id);
  render();
});
by("rows").addEventListener("change",event => {
  if (event.target.matches("input[data-job]")) {
    if (event.target.checked) selected.add(event.target.dataset.job); else selected.delete(event.target.dataset.job);
    render();
  }
});
by("rows").addEventListener("click",eventAction(event => {
  const button = event.target.closest("[data-row-action]");
  if (button) return jobAction(button.dataset.rowAction,[button.dataset.job]);
  const entry = event.target.closest("tr[data-entry]");
  if (!entry || event.target.closest("input")) return;
  const id = entry.dataset.entry;
  const anchor = shown.findIndex(job => job.id === selectionAnchor);
  const end = shown.findIndex(job => job.id === id);
  const toggle = event.ctrlKey || event.metaKey;
  if (!toggle) selected.clear();
  if (event.shiftKey && anchor >= 0) {
    shown.slice(Math.min(anchor,end),Math.max(anchor,end)+1).forEach(job => selected.add(job.id));
  } else {
    if (toggle && selected.has(id)) selected.delete(id);
    else selected.add(id);
    selectionAnchor = id;
  }
  inspect(id);
}));
bind("closeTransfer", () => inspect(""));
bind("transferAdapter", () => jobAction("adapter",[inspected]));
bind("transferMove", () => jobAction("move",[inspected]));
document.querySelectorAll("[data-job-action]").forEach(button => button.onclick = eventAction(() => jobAction(button.dataset.jobAction,[...selected])));
by("dialogClose").onclick = closeDialog;
by("dialogCancel").onclick = closeDialog;
dialog.addEventListener("cancel", event => { event.preventDefault(); closeDialog(); });
by("dialogForm").onsubmit = async event => {
  event.preventDefault();
  if (!submitHandler || by("dialogSubmit").disabled) return;
  by("dialogSubmit").disabled = true;
  by("dialogError").hidden = true;
  try { if (await submitHandler() !== false) closeDialog(); }
  catch (error) { dialogError(error); }
  finally { by("dialogSubmit").disabled = false; }
};

document.addEventListener("keydown",event => {
  if (event.key === "Escape") closeMenu();
  if (event.ctrlKey && event.key.toLowerCase() === "l" && !dialog.open) {
    event.preventDefault();
    addDialog(event.shiftKey,"",true);
  }
});
document.addEventListener("paste",eventAction(async event => {
  if (!snapshot || dialog.open || event.target.closest?.("input,textarea,[contenteditable]")) return;
  const value = event.clipboardData.getData("text/plain");
  if (looksLikeLinks(value)) { event.preventDefault(); await reviewLinks(value,targetQueue()); }
}));
function isLinkDrag(event) { return Array.from(event.dataTransfer?.types || []).some(type => type === "text/plain" || type === "text/uri-list" || type === "text/x-moz-url"); }
document.addEventListener("dragenter",event => {
  if (dialog.open || !isLinkDrag(event)) return;
  event.preventDefault();
  dragDepth++;
  by("dragOverlay").hidden = false;
});
document.addEventListener("dragover",event => {
  if (dialog.open || !isLinkDrag(event)) return;
  event.preventDefault();
  event.dataTransfer.dropEffect = "copy";
});
document.addEventListener("dragleave",() => {
  if (dragDepth > 0) dragDepth--;
  if (!dragDepth) by("dragOverlay").hidden = true;
});
document.addEventListener("drop",eventAction(async event => {
  dragDepth = 0;
  by("dragOverlay").hidden = true;
  if (dialog.open && event.target.closest?.("input,textarea")) return;
  event.preventDefault();
  if (!snapshot || !isLinkDrag(event)) return;
  const value = event.dataTransfer.getData("text/uri-list") || event.dataTransfer.getData("text/plain") || event.dataTransfer.getData("text/x-moz-url");
  if (looksLikeLinks(value)) await reviewLinks(value,targetQueue());
  else notify("Drop an HTTP or HTTPS download link.",true);
}));

void refresh();
setInterval(() => void refresh(),950);
let readingRates = false;
setInterval(async () => {
  if (!snapshot || document.hidden || readingRates) return;
  readingRates = true;
  try {
    const rates = await rpc("rates");
    by("liveSpeed").textContent = bytes(rates.total || 0) + "/s";
    const activitySpeed = by("activityCombinedSpeed");
    if (activitySpeed) activitySpeed.textContent = bytes(rates.aggregate || 0) + "/s";
    for (const row of by("rows").rows) {
      const speed = rates["job:"+row.dataset.entry];
      const cell = row.querySelector("[data-job-speed]");
      if (cell) cell.textContent = speed ? bytes(speed) + "/s" : "—";
    }
    for (const chip of by("adapters").querySelectorAll("[data-net-rate]")) {
      const speed = rates["net:"+chip.dataset.netRate];
      chip.textContent = speed ? bytes(speed) + "/s" : "";
      chip.hidden = !speed;
    }
    if (inspected && !by("transferPanel").hidden) {
      const speed = rates["job:"+inspected];
      by("transferSpeed").textContent = speed ? bytes(speed) + "/s" : "—";
    }
  } catch {} finally { readingRates = false; }
},100);
