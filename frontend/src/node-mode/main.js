const hostWindow = window.parent !== window && window.parent?.go ? window.parent : window;
const shellActionHost = new URLSearchParams(window.location.search).has("shellAction");
if (shellActionHost) document.documentElement.classList.add("shell-action-host");
let actionModalShown = false;
let actionCloseTimer = 0;
let lastModalVisible = null;
let nodeModalObserver = null;
function syncNodeModalState(force = false) {
  const count = [...document.querySelectorAll(".modal")].filter((item) => !item.classList.contains("hidden")).length;
  const visible = count > 0;
  const changed = visible !== lastModalVisible;
  if ((force || changed) && window.parent !== window) {
    window.parent.postMessage({ type: "node-modal-state", visible, count }, "*");
  }
  lastModalVisible = visible;
  if (!shellActionHost) return;
  if (visible) {
    actionModalShown = true;
    window.clearTimeout(actionCloseTimer);
  } else if (actionModalShown && changed) {
    window.clearTimeout(actionCloseTimer);
    actionCloseTimer = window.setTimeout(() => {
      const stillHidden = ![...document.querySelectorAll(".modal")].some((item) => !item.classList.contains("hidden"));
      if (stillHidden) window.parent.postMessage({ type: "node-action-close" }, "*");
    }, 180);
  }
}
function observeNodeModals() {
  syncNodeModalState(true);
  nodeModalObserver?.disconnect();
  nodeModalObserver = new MutationObserver(() => syncNodeModalState());
  document.querySelectorAll(".modal").forEach((modal) => {
    nodeModalObserver.observe(modal, { attributes: true, attributeFilter: ["class"] });
  });
}
window.syncNodeModalState = () => syncNodeModalState(true);
function notifyNodeDataChanged(alias, runtimeState = null) {
  if (window.parent === window) return;
  window.parent.postMessage({ type: "node-data-changed", alias: alias || "", runtimeState }, "*");
}
if (document.readyState === "loading") window.addEventListener("DOMContentLoaded", observeNodeModals, { once: true });
else observeNodeModals();
const backend = () => hostWindow.go?.nodemode?.App || window.go?.main?.App || {};
const shellBackend = () => hostWindow.go?.main?.App || window.go?.main?.App || {};
const applyShellTheme = () => {
  document.documentElement.dataset.shellTheme = "dark";
  document.documentElement.style.colorScheme = "dark";
};
window.applyShellTheme = applyShellTheme;
const syncShellTheme = () => {
  applyShellTheme();
};
syncShellTheme();
if (hostWindow !== window) new MutationObserver(syncShellTheme).observe(hostWindow.document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
const api = new Proxy({}, {
  get: (_, name) => (...args) => {
    const fn = backend()[name];
    if (typeof fn !== "function") throw new Error(`后端方法未就绪: ${String(name)}`);
    return fn(...args);
  },
});
const EventsOn = (...args) => (hostWindow.runtime || window.runtime)?.EventsOn?.(...args);
const EventsOff = (...args) => (hostWindow.runtime || window.runtime)?.EventsOff?.(...args);

const state = {
  overview: null,
  overviewReady: false,
  nodes: [],
  backups: [],
  records: [],
  deleted: [],
  health: [],
  connections: [],
  rules: [],
  editingRecord: null,
  trafficAlias: "",
  trafficLimit: 10,
  trafficMode: "realtime",
  trafficData: null,
  trafficRequest: 0,
  nodeSelected: new Set(),
  nodePage: 1,
  nodePageSize: 100,
  deletedSelected: new Set(),
  nodeOutboundResults: new Map(),
  nodeTargetAlias: "",
  deletedLatencyResults: new Map(),
  deletedPage: 1,
  deletedPageSize: 100,
  middleExcelFile: null,
  middleExcelExportFile: null,
  middleExcelExportPath: "",
  middleHasCachedExport: false,
  middleExcelExportPath: "",
  middleRunId: 0,
  proxyRunId: 0,
  proxyRawItems: [],
  proxyLocation: null,
  proxyFilter: "all",
  middleSettingsHistory: { current: {}, relayUrls: [], accounts: [], entryIds: [], middleDomains: [] },
  vpsIndex: new Map(),
  nodeIndex: new Map(),
  nodeSearchIndex: new Map(),
  outboundIpPeers: new Map(),
  exportingNodeDocs: new Set(),
  detailLogContent: "",
  detailLogFileName: "log.txt",
  detailEditorContext: null,
  startupStatusRefreshDone: false,
  awaitingHostKeyAliases: new Set(),
  nodesLoadedKey: "",
  nodesLoadId: 0,
  nodesLoadKey: "",
  nodesLoadPromise: null,
  nodeRowsHTML: "",
  nodeModeRefreshedAt: 0,
  nodeModeDirty: false,
  nodeModeRevision: 0,
  nodeModeRefreshPromise: null,
  deletedLoadId: 0,
  backupTargetAlias: "",
  backupLoadId: 0,
  backupActionId: 0,
  backupExpandedPath: "",
  backupExpandedContent: "",
  backupEditingPath: "",
};
const el = (id) => document.getElementById(id);
const empty = (v, fallback = "未设置") => v === undefined || v === null || v === "" ? fallback : v;
const setText = (id, value) => { const node = el(id); if (node) node.textContent = value; };
const on = (id, event, handler) => { const node = el(id); if (node) node.addEventListener(event, handler); };
const MIDDLE_SETTINGS_KEY = "vps-management-middle-settings";
const STATUS_CACHE_KEY = "vps-management-status-cache";
const OVERVIEW_CACHE_KEY = "vps-management-overview-cache";
const debounce = (fn, wait = 120) => {
  let timer = null;
  return (...args) => {
    clearTimeout(timer);
    timer = setTimeout(() => fn(...args), wait);
  };
};

window.addEventListener("error", (event) => {
  reportFrontendError(event.error || event.message, "前端脚本错误");
});

window.addEventListener("unhandledrejection", (event) => {
  event.preventDefault();
  reportFrontendError(event.reason, "前端异步操作失败");
});

function reportFrontendError(error, fallback) {
  console.error(error);
  const message = frontendErrorMessage(error, fallback);
  if (!state.overview) showVpsLoadError(message);
  showToast(message);
}

function frontendErrorMessage(error, fallback = "操作失败") {
  if (typeof error === "string" && error.trim()) return error.trim();
  if (error?.message) return String(error.message);
  if (error?.error) return String(error.error);
  try {
    const text = JSON.stringify(error);
    if (text && text !== "{}") return text;
  } catch {}
  return fallback;
}

async function waitForBackend(timeoutMs = 8000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (hostWindow.go?.nodemode?.App || window.go?.main?.App) return;
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  throw new Error("后端绑定未就绪，请重启软件");
}

function escapeHtml(value) {
  return String(value ?? "").replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;").replaceAll("'", "&#039;");
}

let toastConfirmAction = null;

function showToast(message, onConfirm = null) {
  const modal = el("toast");
  if (!modal) return;
  toastConfirmAction = typeof onConfirm === "function" ? onConfirm : null;
  const text = String(message ?? "操作完成");
  const kind = notificationKind(text);
  modal.dataset.kind = kind;
  setText("toastTitle", kind === "error" ? "操作未完成" : kind === "progress" ? "正在处理" : kind === "success" ? "操作完成" : "操作提示");
  setText("toastMessage", text);
  modal.classList.remove("hidden");
  if (typeof requestAnimationFrame === "function") requestAnimationFrame(() => el("toastOkBtn")?.focus());
}

function notificationKind(message) {
  if (/失败|错误|异常|无法|不存在|未找到|不能为空|为空|缺少|没有|暂无|请先|请输入|无效|取消/.test(message)) return "error";
  if (/正在|开始|处理中|检测中|生成中|发布中|加载中|准备/.test(message)) return "progress";
  if (/成功|完成|正常|已保存|已删除|已恢复|已创建|已导出|已复制|已启用|已停用|已读取|已清空|已备份/.test(message)) return "success";
  return "info";
}

function closeToast(runConfirmAction = false) {
  el("toast")?.classList.add("hidden");
  const action = toastConfirmAction;
  toastConfirmAction = null;
  if (runConfirmAction) action?.();
}

function finishAddNode(alias, count, multiIp = false) {
  showToast(`新增成功，已创建 ${count || 0} 个节点`, () => {
    if (multiIp) closeMultiIpNodeModal();
    else closeNodeModal();
    if (shellActionHost) window.parent.postMessage({ type: "node-action-complete", alias }, "*");
  });
}

function vpsByAlias(alias) {
  return state.vpsIndex.get(alias) || {};
}

function isPlainIPv4(value) {
  return /^(\d{1,3}\.){3}\d{1,3}$/.test(String(value || "").trim());
}

function extractGroupFromTag(tag = "", createdAt = "") {
  const text = String(tag || "").trim();
  if (!text) return "";
  if (isPlainIPv4(text)) {
    return createdAt ? String(createdAt).trim() : text;
  }
  // 1. Check IP suffix: prefix-IP or prefix_IP, e.g. qline.wg3-202.160.82.90 -> qline.wg3, 8G-212.114.47.46 -> 8G
  const ipMatch = text.match(/^(.*?)[-_](\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3})(:\d+)?$/);
  if (ipMatch && ipMatch[1] && ipMatch[1].trim()) {
    return ipMatch[1].trim();
  }
  // 2. Check number suffix: prefix--num, prefix-num, prefix_num, e.g. TC--1 -> TC, HK-01 -> HK, US_1 -> US
  const numMatch = text.match(/^(.*?)(?:--|[-_])\d+$/);
  if (numMatch && numMatch[1] && numMatch[1].trim()) {
    return numMatch[1].trim();
  }
  // 3. Plain IP with protocol, e.g. 1.2.3.4-vless
  const protoMatch = text.match(/^(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3})-[a-zA-Z0-9]+$/);
  if (protoMatch) {
    return createdAt ? String(createdAt).trim() : protoMatch[1];
  }
  return text;
}

function groupFromTag(tag) {
  return extractGroupFromTag(tag, "");
}

function groupFromNode(node) {
  if (!node) return "";
  const explicit = String(node.groupName || "").trim();
  if (explicit) return explicit;
  return extractGroupFromTag(node.tag, node.createdAt);
}

function formatSocks5Endpoint(ip, port, username, password) {
  const rawIp = String(ip || "").trim();
  if (!rawIp) return "";
  const host = rawIp.includes(":") && !rawIp.startsWith("[") ? `[${rawIp}]` : rawIp;
  const portText = port ? String(port).trim() : "";
  const userText = username != null ? String(username) : "";
  const passText = password != null ? String(password) : "";
  if (userText !== "" || passText !== "") {
    return [host, portText, userText, passText].join(":");
  }
  return portText ? `${host}:${portText}` : host;
}

function outboundFull(node) {
  return formatSocks5Endpoint(
    node?.outboundIp,
    node?.outboundPort,
    node?.outboundUsername,
    node?.outboundPassword,
  );
}

function nodeKey(node) {
  return `${node.vpsAlias}|||${node.fileName}`;
}

function rebuildVpsIndex() {
  state.vpsIndex = new Map();
  (state.overview?.vpsList || []).forEach((vps) => {
    const alias = vps.alias || vps.id;
    if (alias) state.vpsIndex.set(alias, vps);
  });
}

function splitHostPortSegments(text) {
  const raw = String(text || "").trim();
  if (!raw) return null;
  let host = "";
  let port = "";
  let rest;
  if (raw.startsWith("[")) {
    const m = raw.match(/^\[([^\]]+)\]:(\d+)(?::(.*))?$/);
    if (!m) return null;
    host = m[1];
    port = m[2];
    rest = m[3];
  } else {
    const m = raw.match(/^([^:\s]+):(\d+)(?::(.*))?$/);
    if (!m) return null;
    host = m[1];
    port = m[2];
    rest = m[3];
  }
  let hasUser = false;
  let user = "";
  let hasPass = false;
  let pass = "";
  if (rest !== undefined) {
    hasUser = true;
    const colonIdx = rest.indexOf(":");
    if (colonIdx >= 0) {
      user = rest.slice(0, colonIdx);
      hasPass = true;
      pass = rest.slice(colonIdx + 1);
    } else {
      user = rest;
    }
  }
  return { host, port, hasUser, user, hasPass, pass };
}

function parseSocks5FilterQuery(rawToken) {
  let token = String(rawToken || "").trim();
  if (!token) return null;
  token = token.replace(/^[\x22\x27\x60]+|[\x22\x27\x60]+$/g, "").trim();
  if (!token) return null;

  const rawLower = token.toLowerCase();
  let body = token.replace(/^socks(?:5h?|4a?)?:\/\//i, "").trim();
  body = body.replace(/\/.*$/, "");

  const atIdx = body.lastIndexOf("@");
  if (atIdx > 0) {
    const authPart = body.slice(0, atIdx);
    const hostPart = body.slice(atIdx + 1);
    const hp = splitHostPortSegments(hostPart);
    if (hp && hp.port) {
      const colonIdx = authPart.indexOf(":");
      let user = colonIdx >= 0 ? authPart.slice(0, colonIdx) : authPart;
      let pass = colonIdx >= 0 ? authPart.slice(colonIdx + 1) : "";
      try { user = decodeURIComponent(user); } catch {}
      try { pass = decodeURIComponent(pass); } catch {}
      return {
        raw: rawLower,
        display: token,
        structured: true,
        host: hp.host.toLowerCase(),
        port: hp.port,
        hasUser: true,
        user: user.toLowerCase(),
        hasPass: colonIdx >= 0,
        pass: pass.toLowerCase(),
      };
    }
  }

  const seg = splitHostPortSegments(body);
  if (seg && seg.port) {
    return {
      raw: rawLower,
      display: token,
      structured: true,
      host: seg.host.toLowerCase(),
      port: seg.port,
      hasUser: seg.hasUser,
      user: seg.user.toLowerCase(),
      hasPass: seg.hasPass,
      pass: seg.pass.toLowerCase(),
    };
  }

  const plain = body.replace(/^\[|\]$/g, "").toLowerCase();
  return {
    raw: rawLower,
    display: token,
    structured: false,
    plain,
    isFullIPv4: /^\d{1,3}(?:\.\d{1,3}){3}$/.test(plain),
  };
}

function parseOutboundFilterQueries(rawText) {
  const text = String(rawText || "").trim();
  if (!text) return [];
  const parts = text.split(/[\r\n,;，；\s]+/);
  const queries = [];
  const seen = new Set();
  for (const part of parts) {
    const q = parseSocks5FilterQuery(part);
    if (!q) continue;
    const dedupKey = q.structured
      ? `s|${q.host}|${q.port}|${q.hasUser ? q.user : "*"}|${q.hasPass ? q.pass : "*"}`
      : `p|${q.raw}`;
    if (seen.has(dedupKey)) continue;
    seen.add(dedupKey);
    queries.push(q);
  }
  return queries;
}

function endpointMatchesSocks5Query(endpoint, searchBlob, query, isBatch) {
  const outHost = String(endpoint.host || "").trim().replace(/^\[|\]$/g, "").toLowerCase();
  const outPort = endpoint.port ? String(endpoint.port).trim() : "";
  const outUser = String(endpoint.user || "").trim().toLowerCase();
  const outPass = String(endpoint.pass || "").trim().toLowerCase();

  if (query.structured) {
    if (!outHost || outHost !== query.host) return false;
    if (!isBatch && !query.hasUser) {
      if (!outPort.startsWith(query.port)) return false;
    } else if (outPort !== query.port) {
      return false;
    }
    if (query.hasUser && query.user !== "") {
      if (!isBatch && !query.hasPass) {
        if (!outUser.includes(query.user)) return false;
      } else if (outUser !== query.user) {
        return false;
      }
    }
    if (query.hasPass && query.pass !== "") {
      if (outPass !== query.pass) return false;
    }
    return true;
  }

  if (isBatch && query.isFullIPv4) {
    return outHost === query.plain || String(endpoint.tag || "").toLowerCase() === query.plain;
  }
  return searchBlob.includes(query.raw);
}

function matchesNodeOutboundFilter(node, searchBlob, queries) {
  if (!queries || !queries.length) return true;
  const isBatch = queries.length > 1;
  const endpoint = {
    host: node?.outboundIp,
    port: node?.outboundPort,
    user: node?.outboundUsername,
    pass: node?.outboundPassword,
    tag: node?.tag,
  };
  return queries.some((q) => endpointMatchesSocks5Query(endpoint, searchBlob, q, isBatch));
}

function normalizeOutboundDuplicateKey(node) {
  const ip = String(node?.outboundIp || "").trim().replace(/^\[|\]$/g, "").toLowerCase();
  if (!ip || ip === "无" || ip === "direct" || ip === "-") return "";
  return ip;
}

function formatOutboundCellTitle(fullOutbound, peers) {
  if (!fullOutbound) return "无落地代理";
  if (!Array.isArray(peers) || peers.length <= 1) return `点击复制：${fullOutbound}`;
  const locations = peers
    .slice(0, 6)
    .map((p) => `${p.vpsAlias || "-"}${p.listenPort ? `:${p.listenPort}` : ""}`)
    .join("、");
  const more = peers.length > 6 ? ` 等 ${peers.length} 个` : "";
  return `重复落地（共 ${peers.length} 个节点：${locations}${more}）｜点击复制：${fullOutbound}`;
}

function rebuildNodeIndex() {
  state.nodeIndex = new Map();
  state.nodeSearchIndex = new Map();
  state.outboundIpPeers = new Map();
  state.nodes.forEach((node) => {
    const key = nodeKey(node);
    const fullOutbound = outboundFull(node);
    const hostPort = node.outboundIp && node.outboundPort ? `${node.outboundIp}:${node.outboundPort}` : "";
    const dupKey = normalizeOutboundDuplicateKey(node);
    if (dupKey) {
      const list = state.outboundIpPeers.get(dupKey);
      if (list) list.push(node);
      else state.outboundIpPeers.set(dupKey, [node]);
    }
    state.nodeIndex.set(key, node);
    state.nodeSearchIndex.set(key, [
      fullOutbound,
      hostPort,
      node.outboundIp,
      node.outboundPort,
      node.outboundUsername,
      node.outboundPassword,
      node.serverName,
      node.tag,
      node.fileName,
      node.type,
      node.uuid,
    ].map((item) => String(item || "").toLowerCase()).filter(Boolean).join(" "));
  });
}

function nodeLink(node) {
  const vps = vpsByAlias(node.vpsAlias);
  const rawHost = String(node.host || "").trim();
  const host = (rawHost && rawHost !== "::" && rawHost !== "0.0.0.0" ? rawHost : "") || vps.domain || vps.address || "";
  const port = node.listenPort || "";
  const tag = encodeURIComponent(node.tag || node.fileName || "");
  if (!host || !port) return "";
  const protocol = (node.type || "vless").toLowerCase();
  if (protocol === "anytls") {
    const params = new URLSearchParams({ security: "tls", sni: node.serverName || "bing.com", insecure: "1", allowInsecure: "1" });
    return `anytls://${node.uuid || ""}@${host}:${port}?${params.toString()}#${tag}`;
  }
  if (protocol === "trojan") {
    const params = new URLSearchParams({ security: "tls", sni: node.serverName || host, insecure: "1", allowInsecure: "1" });
    return `trojan://${node.uuid || ""}@${host}:${port}?${params.toString()}#${tag}`;
  }
  if (protocol === "vmess") {
    const payload = {
      v: "2",
      ps: node.tag || node.fileName || "",
      add: host,
      port: String(port),
      id: node.uuid || "",
      aid: "0",
      net: "tcp",
      type: "none",
      host: "",
      path: "",
      tls: "",
    };
    return `vmess://${btoa(unescape(encodeURIComponent(JSON.stringify(payload))))}`;
  }
  if (protocol === "vless" && node.reality) {
    const params = new URLSearchParams({
      encryption: "none",
      security: "reality",
      sni: node.serverName || "stock.adobe.com",
      fp: node.fingerprint || "firefox",
      pbk: node.publicKey || "",
      sid: node.shortId || "",
      type: "tcp",
    });
    if (node.flow) params.set("flow", node.flow);
    return `vless://${node.uuid || ""}@${host}:${port}?${params.toString()}#${tag}`;
  }
  if (protocol === "vless") {
    const params = new URLSearchParams({ encryption: "none", security: "tls", sni: node.serverName || host, type: "tcp", insecure: "1", allowInsecure: "1" });
    return `vless://${node.uuid || ""}@${host}:${port}?${params.toString()}#${tag}`;
  }
  if (protocol === "socks") return [host, port, node.username || "", node.password || ""].join(":");
  return `vless://${node.uuid || ""}@${host}:${port}#${tag}`;
}

function nodeProtocolLabel(node) {
  const protocol = String(node.type || "unknown").toLowerCase();
  if (protocol === "vless" && node.reality) return "VLESS Reality";
  if (protocol === "vless") return "VLESS";
  if (protocol === "vmess") return "VMess";
  if (protocol === "trojan") return "Trojan";
  if (protocol === "anytls") return "AnyTLS";
  if (protocol === "socks") return "SOCKS5";
  return protocol;
}

function loadStatusCache() {
  try {
    return JSON.parse(localStorage.getItem(STATUS_CACHE_KEY) || "{}");
  } catch {
    localStorage.removeItem(STATUS_CACHE_KEY);
    return {};
  }
}

function saveStatusCache(cache) {
  localStorage.setItem(STATUS_CACHE_KEY, JSON.stringify(cache || {}));
}

function clearStatusCacheFor(alias) {
  const cache = loadStatusCache();
  delete cache[alias];
  saveStatusCache(cache);
}

function applyStatusCache(alias, status, nodeText) {
  const cache = loadStatusCache();
  cache[alias] = {
    singboxStatus: status,
    nodeText,
    checkedAt: new Date().toISOString(),
  };
  saveStatusCache(cache);
}

function loadOverviewCache() {
  try {
    const cached = JSON.parse(localStorage.getItem(OVERVIEW_CACHE_KEY) || "null");
    if (cached && Array.isArray(cached.vpsList) && cached.stats) {
      saveOverviewCache(cached);
      return loadOverviewCacheValue(cached);
    }
  } catch {
    localStorage.removeItem(OVERVIEW_CACHE_KEY);
  }
  return null;
}

function loadOverviewCacheValue(overview) {
  return {
    ...overview,
    vpsList: overview.vpsList.map((item) => {
      const clean = { ...item };
      ["password", "key_path", "proxy_password"].forEach((key) => delete clean[key]);
      return clean;
    }),
  };
}

function saveOverviewCache(overview) {
  if (!overview || !Array.isArray(overview.vpsList)) return;
  if (!overview.vpsList.length) {
    localStorage.removeItem(OVERVIEW_CACHE_KEY);
    localStorage.removeItem(STATUS_CACHE_KEY);
    return;
  }
  localStorage.setItem(OVERVIEW_CACHE_KEY, JSON.stringify(loadOverviewCacheValue(overview)));
}

function renderCachedOverview(overview) {
  state.overview = overview;
  state.overviewReady = false;
  rebuildVpsIndex();
  setText("versionText", `版本 ${overview.appInfo?.version || ""}`);
  setText("dataPath", `数据目录：${overview.appInfo?.dataDir || ""}`);
  setText("vpsCount", overview.stats?.vpsCount || 0);
  setText("nodeCount", overview.stats?.nodeCount || 0);
  setText("backupCount", overview.stats?.backupCount || 0);
  renderVPS();
  fillAliasFilters();
}

function scheduleStartupStatusRefresh() {
  if (hostWindow !== window || shellActionHost || state.startupStatusRefreshDone) return;
  state.startupStatusRefreshDone = true;
  setText("statusText", "已加载本地数据，稍后自动刷新状态");
  setTimeout(() => {
    refreshStartupStatus().catch((err) => {
      console.error(err);
      showToast(err.message || "启动自动刷新失败");
    });
  }, 1500);
}

async function refreshStartupStatus() {
  await refreshVpsCountriesInBackground();
  let trustedAliases;
  try {
    trustedAliases = await syncHostKeyTrust();
  } catch (error) {
    console.warn("读取 SSH 指纹信任状态失败，已跳过启动状态刷新", error);
    const list = state.overview?.vpsList || [];
    state.awaitingHostKeyAliases = new Set(list.map((item) => String(item.alias || item.id || "").trim()).filter(Boolean));
    renderVPS();
    setText("statusText", "未读取到 SSH 指纹信任状态，已跳过启动自动刷新");
    return;
  }
  const list = state.overview?.vpsList || [];
  const trustedList = list.filter((item) => trustedAliases.has(String(item.alias || item.id || "").trim()));
  if (trustedList.length) {
    await refreshAllStatus({ list: trustedList, silent: true, concurrency: 1, yieldUI: true, yieldDelayMs: 500 });
  }
  const pendingCount = state.awaitingHostKeyAliases.size;
  setText("statusText", pendingCount ? `启动自动刷新完成，${pendingCount} 台待首次连接确认指纹` : "启动自动刷新完成");
}

async function syncHostKeyTrust() {
  const list = state.overview?.vpsList || [];
  const getSettings = shellBackend().GetSettings;
  if (typeof getSettings !== "function") throw new Error("主机设置接口未就绪");
  const settings = await getSettings();
  const aliases = new Map(list.map((item) => {
    const alias = String(item.alias || item.id || "").trim();
    return [alias.toLowerCase(), alias];
  }));
  const trustedAliases = new Set();
  (settings?.hosts || []).forEach((host) => {
    if (host.deleted || String(host.protocol || "ssh").toLowerCase() !== "ssh" || !String(host.hostKey || "").trim()) return;
    const alias = aliases.get(String(host.vpsAlias || "").trim().toLowerCase());
    if (alias) trustedAliases.add(alias);
  });
  state.awaitingHostKeyAliases = new Set(list
    .map((item) => String(item.alias || item.id || "").trim())
    .filter((alias) => alias && !trustedAliases.has(alias)));
  renderVPS();
  return trustedAliases;
}

async function refreshVpsCountriesInBackground() {
  try {
    const list = await api.RefreshVPSCountries();
    if (!Array.isArray(list) || !state.overview?.vpsList) return;
    const countries = new Map(list.map((item) => [item.alias || item.id, item.countryCode || "--"]));
    state.overview.vpsList.forEach((item) => {
      const alias = item.alias || item.id;
      if (countries.has(alias)) item.countryCode = countries.get(alias);
    });
    saveOverviewCache(state.overview);
    renderVPS();
  } catch (err) {
    console.error(err);
  }
}

function singboxStatusClass(status) {
  if (status === "running") return "success";
  if (status && status !== "unknown") return "warning";
  return "";
}

function nodeStatusClass(text) {
  if (!text || text === "未检测") return "";
  if (text.includes("已同步") || /^\d+ 个节点$/.test(text)) return "success";
  if (text.includes("失败") || text.includes("异常")) return "warning";
  return "";
}

function runtimeNodeText(result = {}) {
  const count = Number(result.nodeCount || 0);
  return result.synced ? `已同步 ${count} 个节点` : count > 0 ? `${count} 个节点` : "无节点";
}

function applyRuntimeOverview(alias, result) {
  if (!alias || !result) return;
  const item = state.overview?.vpsList?.find((vps) => (vps.alias || vps.id) === alias);
  if (!item) return;
  item.nodeCount = Number(result.nodeCount || 0);
  item.startPort = Number(result.startPort || 0);
  item.singboxStatus = result.status || "unknown";
}

function showDetail(title, value) {
  state.detailLogContent = "";
  state.detailLogFileName = "log.txt";
  state.detailEditorContext = null;
  el("detailContent").removeAttribute("contenteditable");
  el("detailActions")?.classList.add("hidden");
  el("copyDetailJsonBtn")?.classList.add("hidden");
  el("editDetailJsonBtn")?.classList.add("hidden");
  el("saveDetailJsonBtn")?.classList.add("hidden");
  el("exportDetailLogBtn")?.classList.remove("hidden");
  setText("detailTitle", title);
  el("detailContent").textContent = typeof value === "string" ? value : JSON.stringify(value, null, 2);
  el("detailModal").classList.remove("hidden");
}

function showLogDetail(title, content, fileName = "log.txt", exportable = true) {
  resetDetailProgress();
  state.detailLogContent = String(content || "");
  state.detailLogFileName = fileName;
  state.detailEditorContext = null;
  el("detailContent").removeAttribute("contenteditable");
  setText("detailTitle", title);
  el("detailContent").textContent = state.detailLogContent || "没有日志内容";
  el("copyDetailJsonBtn")?.classList.add("hidden");
  el("editDetailJsonBtn")?.classList.add("hidden");
  el("saveDetailJsonBtn")?.classList.add("hidden");
  el("exportDetailLogBtn")?.classList.remove("hidden");
  el("detailActions")?.classList.toggle("hidden", !exportable);
  el("detailModal").classList.remove("hidden");
}

function setDetailProgress(percent, text = "") {
  const box = el("detailProgress");
  if (!box) return;
  const value = Math.max(0, Math.min(100, Number(percent) || 0));
  box.classList.remove("hidden");
  if (el("detailProgressBar")) el("detailProgressBar").style.width = `${value}%`;
  setText("detailProgressPercent", `${Math.round(value)}%`);
  if (text) setText("detailProgressText", text);
}

function resetDetailProgress() {
  el("detailProgress")?.classList.add("hidden");
  if (el("detailProgressBar")) el("detailProgressBar").style.width = "0%";
  setText("detailProgressPercent", "0%");
  setText("detailProgressText", "准备执行");
  setText("detailProgressResult", "正在保存并部署...");
}

function showEditableJson(title, content, context) {
  state.detailLogContent = "";
  state.detailLogFileName = "log.txt";
  state.detailEditorContext = { ...context, editing: false };
  resetDetailProgress();
  setText("detailTitle", title);
  el("detailContent").textContent = content;
  el("detailContent").removeAttribute("contenteditable");
  el("detailActions")?.classList.remove("hidden");
  el("copyDetailJsonBtn")?.classList.remove("hidden");
  el("formatDetailJsonBtn")?.classList.add("hidden");
  el("checkDetailJsonBtn")?.classList.add("hidden");
  el("editDetailJsonBtn")?.classList.remove("hidden");
  el("saveDetailJsonBtn")?.classList.add("hidden");
  el("exportDetailLogBtn")?.classList.add("hidden");
  el("detailModal").classList.remove("hidden");
}

function closeDetail() {
  const saveBtn = el("saveDetailJsonBtn");
  if (saveBtn?.disabled && saveBtn.textContent.includes("中...")) return;
  state.detailEditorContext = null;
  resetDetailProgress();
  el("detailContent").removeAttribute("contenteditable");
  el("detailModal").classList.add("hidden");
}

async function exportDetailLog() {
  if (!state.detailLogContent.trim()) return showToast("没有可导出的日志");
  try {
    const path = await api.SaveTextFile(state.detailLogFileName || "log.txt", state.detailLogContent);
    if (path) showToast(`日志已导出：${path}`);
  } catch (error) {
    const message = error?.message || String(error || "导出失败");
    showToast(message.includes("取消") ? "已取消导出" : `导出失败：${message}`);
  }
}

async function copyDetailJson() {
  await copyText(el("detailContent").textContent || "", "JSON 已复制");
}

function formatDetailJson() {
  const pre = el("detailContent");
  try {
    const parsed = JSON.parse(pre.textContent || "");
    pre.textContent = JSON.stringify(parsed, null, 2);
    showToast("JSON 语法正确，已格式化");
  } catch (err) {
    showToast(`JSON 语法错误：${err?.message || err}`);
  }
}

async function checkDetailJsonDryRun() {
  const ctx = state.detailEditorContext;
  if (!ctx?.alias) return showToast("没有可预检的 JSON");
  const text = el("detailContent").textContent || "";
  try {
    JSON.parse(text);
  } catch (err) {
    return showToast(`本地 JSON 语法错误：${err?.message || err}`);
  }
  const btn = el("checkDetailJsonBtn");
  if (btn) { btn.disabled = true; btn.textContent = "预检中..."; }
  try {
    const res = await api.CheckAllJSON(ctx.alias, text);
    showToast(res?.message || (res?.success ? "预检通过" : "预检失败"));
  } catch (err) {
    showToast(`预检失败：${err?.message || err}`);
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = "仅预检"; }
  }
}

function enableDetailJsonEdit() {
  if (!state.detailEditorContext) return showToast("没有可编辑的 JSON");
  state.detailEditorContext.editing = true;
  el("detailContent").setAttribute("contenteditable", "true");
  el("detailContent").focus();
  el("editDetailJsonBtn")?.classList.add("hidden");
  el("formatDetailJsonBtn")?.classList.remove("hidden");
  if (state.detailEditorContext.type === "all") {
    el("checkDetailJsonBtn")?.classList.remove("hidden");
  }
  el("saveDetailJsonBtn")?.classList.remove("hidden");
  showToast("已进入编辑模式");
}

async function saveDetailJson() {
  const ctx = state.detailEditorContext;
  if (!ctx?.alias) return showToast("没有可保存的 JSON");
  if (!ctx.editing) return showToast("请先点击编辑");
  const isAll = ctx.type === "all";
  const title = isAll ? "保存 all.json" : "保存节点 JSON";
  const target = isAll ? ctx.alias : `${ctx.alias} / ${ctx.filename}`;
  if (!await appConfirm(`确认保存 ${target} 的 JSON 并部署生效吗？\n如果配置检查失败，软件会自动回滚。`, title)) return;
  const saveBtn = el("saveDetailJsonBtn");
  const editBtn = el("editDetailJsonBtn");
  const closeBtn = el("closeDetailModalBtn");
  if (saveBtn?.disabled) return;
  try {
    if (saveBtn) {
      saveBtn.disabled = true;
      saveBtn.textContent = "保存部署中...";
    }
    if (editBtn) editBtn.disabled = true;
    if (closeBtn) closeBtn.disabled = true;
    setDetailProgress(15, "正在校验并解析 JSON 内容...");
    setText("detailProgressResult", `正在保存 ${target} 并部署生效...`);

    const content = el("detailContent").textContent || "";
    setDetailProgress(45, "正在写入本地配置并下发到 VPS (SSH)...");
    const result = isAll
      ? await api.SaveAllJSONAndDeploy(ctx.alias, content)
      : await api.SaveNodeJSONAndDeploy(ctx.alias, ctx.filename, content);
    if (!result.success) {
      setDetailProgress(100, result.message || "JSON 保存失败");
      setText("detailProgressResult", "保存失败，已自动回滚");
      showDetail("JSON 保存失败", result);
      return;
    }
    setDetailProgress(85, "正在验证远程 sing-box 服务状态...");
    await refreshStatusAfterVpsChange(ctx.alias);
    await loadNodes(true);
    setDetailProgress(100, "JSON 已保存并成功生效！");
    setText("detailProgressResult", result.message || (isAll ? "JSON 已保存并生效" : "节点 JSON 已保存并生效"));
    showToast(result.message || (isAll ? "JSON 已保存并生效" : "节点 JSON 已保存并生效"));
    await new Promise((r) => setTimeout(r, 600));
    closeDetail();
  } catch (err) {
    setDetailProgress(100, err?.message || "保存异常");
    showToast(`保存异常: ${err?.message || err}`);
  } finally {
    if (saveBtn) {
      saveBtn.disabled = false;
      saveBtn.textContent = "保存并部署";
    }
    if (editBtn) editBtn.disabled = false;
    if (closeBtn) closeBtn.disabled = false;
  }
}

let confirmResolver = null;
function showConfirmModal(message, options = {}) {
  const opts = typeof options === "string" ? { title: options } : (options || {});
  const title = opts.title || "确认操作";
  const okText = opts.okText || "确认";
  const cancelText = opts.cancelText || "取消";
  const okClass = String(opts.okClass || "").trim();
  return new Promise((resolve) => {
    if (confirmResolver) {
      const prev = confirmResolver;
      confirmResolver = null;
      prev(false);
    }
    confirmResolver = resolve;
    setText("confirmTitle", title);
    setText("confirmMessage", message);
    const input = el("confirmInput");
    if (input) {
      input.classList.add("hidden");
      input.value = "";
    }
    const okBtn = el("confirmOkBtn");
    if (okBtn) {
      okBtn.textContent = okText;
      okBtn.className = okClass ? `btn ${okClass}` : "btn primary";
    }
    const cancelBtn = el("confirmCancelBtn");
    if (cancelBtn) {
      cancelBtn.textContent = cancelText;
    }
    el("confirmModal")?.classList.remove("hidden");
  });
}

function appConfirm(message, title = "确认操作") {
  return showConfirmModal(message, { title });
}

function appPrompt(message, title = "确认操作", options = {}) {
  const opts = options || {};
  const okText = opts.okText || "确认";
  const cancelText = opts.cancelText || "取消";
  const okClass = String(opts.okClass || "danger").trim();
  return new Promise((resolve) => {
    if (confirmResolver) {
      const prev = confirmResolver;
      confirmResolver = null;
      prev(false);
    }
    confirmResolver = resolve;
    setText("confirmTitle", title);
    setText("confirmMessage", message);
    const input = el("confirmInput");
    if (input) {
      input.classList.remove("hidden");
      input.value = "";
    }
    const okBtn = el("confirmOkBtn");
    if (okBtn) {
      okBtn.textContent = okText;
      okBtn.className = okClass ? `btn ${okClass}` : "btn primary";
    }
    const cancelBtn = el("confirmCancelBtn");
    if (cancelBtn) {
      cancelBtn.textContent = cancelText;
    }
    el("confirmModal")?.classList.remove("hidden");
    setTimeout(() => input?.focus(), 30);
  });
}

function closeConfirmModal(value = false) {
  el("confirmModal")?.classList.add("hidden");
  const okBtn = el("confirmOkBtn");
  if (okBtn) {
    okBtn.textContent = "确认";
    okBtn.className = "btn primary";
  }
  const cancelBtn = el("confirmCancelBtn");
  if (cancelBtn) {
    cancelBtn.textContent = "取消";
  }
  if (confirmResolver) {
    const resolver = confirmResolver;
    confirmResolver = null;
    resolver(value);
  }
}

async function copyText(text, message = "已复制") {
  if (!text) return showToast("没有可复制的内容");
  const wailsClip = (hostWindow.runtime || window.runtime)?.ClipboardSetText;
  if (typeof wailsClip === "function") {
    await wailsClip(text);
  } else if (navigator.clipboard?.writeText) {
    await navigator.clipboard.writeText(text);
  } else {
    const input = document.createElement("textarea");
    input.value = text;
    document.body.appendChild(input);
    input.select();
    document.execCommand("copy");
    input.remove();
  }
  showToast(message);
}

function setPasswordEyeVisible(inputId, visible) {
  const input = el(inputId);
  if (!input) return;
  input.type = visible ? "text" : "password";
  document.querySelectorAll(`[data-eye-target="${inputId}"]`).forEach((btn) => {
    btn.classList.toggle("visible", visible);
    btn.setAttribute("aria-pressed", String(visible));
    btn.setAttribute("aria-label", visible ? "隐藏密码" : "查看密码");
    btn.title = visible ? "点击隐藏密码" : "点击查看完整密码";
  });
}

function setupPasswordEyeBoxes() {
  document.querySelectorAll("[data-eye-target]").forEach((btn) => {
    btn.addEventListener("click", () => {
      const targetId = btn.dataset.eyeTarget;
      const input = el(targetId);
      if (!input) return;
      const nextVisible = input.type === "password";
      setPasswordEyeVisible(targetId, nextVisible);
      input.focus({ preventScroll: true });
    });
  });
  document.querySelectorAll("[data-copy-target]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const input = el(btn.dataset.copyTarget);
      if (!input || !input.value) return showToast("当前密码为空");
      await copyText(input.value, "密码已复制");
    });
  });
}

function openMiddleLog(text = "准备执行...") {
  if (el("middleLogOutput")) el("middleLogOutput").textContent = text;
  el("middleLogModal")?.classList.remove("hidden");
}

function appendMiddleLog(text) {
  const node = el("middleLogOutput");
  if (!node) return;
  const lines = `${node.textContent || ""}\n${text}`.trim().split("\n");
  node.textContent = lines.slice(-500).join("\n");
  node.scrollTop = node.scrollHeight;
}

function closeMiddleLog() {
  el("middleLogModal")?.classList.add("hidden");
}

function readFileAsBase64(file) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const text = String(reader.result || "");
      resolve(text.includes(",") ? text.split(",").pop() : text);
    };
    reader.onerror = () => reject(reader.error || new Error("文件读取失败"));
    reader.readAsDataURL(file);
  });
}

function setMiddleSummary(message) {
  const text = String(message || "");
  setText("middleSummaryText", text);
  const summaryEl = el("middleSummaryText");
  if (summaryEl) summaryEl.title = text;
}

async function convertMiddleAcceleration() {
  const input = el("middleInputText")?.value || "";
  if (!input.trim() && !state.middleExcelFile) return showToast("请输入需要转换的内容或上传 Excel");
  const req = {
    relayUrl: el("middleRelayUrl")?.value.trim() || "",
    username: el("middleRelayUsername")?.value.trim() || "",
    password: el("middleRelayPassword")?.value || "",
    entryId: el("middleEntryId")?.value.trim() || "",
    middleDomain: el("middleDomain")?.value.trim() || "",
    inputText: input,
    maxRetry: 5,
    concurrency: 10,
    reuseExisting: el("middleReuseExisting") ? Boolean(el("middleReuseExisting").checked) : true,
  };
  if (!req.relayUrl) return showToast("请输入中转网址");
  if (!req.username) return showToast("请输入账号");
  if (!req.password) return showToast("请输入密码");
  if (!req.entryId) return showToast("请输入入口ID");
  if (!req.middleDomain) return showToast("请输入中转域名");
  openMiddleLog("开始生成中转规则...\n后端会登录中转后台、批量导入规则、查询端口和状态。");
  const runId = ++state.middleRunId;
  const button = el("convertMiddleBtn");
  const oldButtonText = button?.textContent || "生成";
  if (button) {
    button.disabled = true;
    button.textContent = "生成中...";
  }
  setMiddleSummary("正在生成...");
  EventsOff("middle:log");
  EventsOn("middle:log", (line) => appendMiddleLog(line));
  try {
    let result;
    if (state.middleExcelFile) {
      if (typeof backend().RunMiddleAccelerationExcelToFile === "function") {
        result = await api.RunMiddleAccelerationExcelToFile({
          ...req,
          fileName: state.middleExcelFile.name,
          filePath: state.middleExcelFile.filePath || "",
          fileBase64: state.middleExcelFile.base64 || "",
        });
        state.middleExcelExportFile = result.file?.base64 ? result.file : null;
        state.middleHasCachedExport = Boolean(result.hasCachedFile);
        state.middleExcelExportPath = result.filePath || "";
        if (state.middleExcelExportPath) showToast(`已导出：${state.middleExcelExportPath}`);
      } else {
        result = await api.RunMiddleAccelerationExcel({
          ...req,
          fileName: state.middleExcelFile.name,
          filePath: state.middleExcelFile.filePath || "",
          fileBase64: state.middleExcelFile.base64 || "",
        });
        state.middleExcelExportFile = result.file?.base64 ? result.file : null;
        state.middleHasCachedExport = false;
        state.middleExcelExportPath = "";
        if (state.middleExcelExportFile) await saveExportFile(state.middleExcelExportFile);
      }
    } else {
      state.middleExcelExportFile = null;
      state.middleHasCachedExport = false;
      state.middleExcelExportPath = "";
      result = await api.RunMiddleAcceleration(req);
    }
    if (runId !== state.middleRunId) return;
    el("middleOutputText").value = result.output || "";
    const logs = Array.isArray(result.logs) ? result.logs.join("\n") : "";
    el("middleLogOutput").textContent = logs || result.message || "无日志";
    setMiddleSummary(result.message || "已完成");
    showToast(result.success ? "中转生成完成" : "中转生成失败，请查看日志");
  } catch (error) {
    if (runId !== state.middleRunId) return;
    appendMiddleLog(`执行失败：${error?.message || error}`);
    setMiddleSummary("执行失败");
    showToast("中转生成失败");
  } finally {
    if (runId === state.middleRunId) {
      EventsOff("middle:log");
      if (button) {
        button.disabled = false;
        button.textContent = oldButtonText;
      }
    }
  }
}

function isMiddleTablePayload(fileName, bytes, text) {
  if (/\.xlsx$/i.test(String(fileName || ""))) return true;
  if (bytes && bytes.length >= 4) {
    if (bytes[0] === 0x50 && bytes[1] === 0x4b && bytes[2] === 0x03 && bytes[3] === 0x04) return true;
    if (bytes[0] === 0xd0 && bytes[1] === 0xcf && bytes[2] === 0x11 && bytes[3] === 0xe0) return true;
  }
  const sample = String(text || "");
  return /<table[\s>]/i.test(sample) && /<(tr|td|th)[\s>]/i.test(sample);
}

function decodeUploadedText(bytes) {
  if (!bytes || bytes.length === 0) return "";
  let encoding = "utf-8";
  if (bytes.length >= 2 && bytes[0] === 0xff && bytes[1] === 0xfe) {
    encoding = "utf-16le";
  } else if (bytes.length >= 2 && bytes[0] === 0xfe && bytes[1] === 0xff) {
    encoding = "utf-16be";
  }
  try {
    return new TextDecoder(encoding).decode(bytes);
  } catch {
    return new TextDecoder("utf-8").decode(bytes);
  }
}

async function pickMiddleInputFile() {
  const btn = el("uploadMiddleFileBtn");
  if (btn?.disabled) return;
  const oldText = btn?.textContent || "上传文件";
  if (btn) {
    btn.disabled = true;
    btn.textContent = "选择中...";
  }
  try {
    if (typeof backend().PickMiddleInputFile !== "function") {
      showToast("当前环境不支持原生文件选择，请直接将内容粘贴到输入框");
      return;
    }
    const preview = await api.PickMiddleInputFile();
    if (!preview || preview.cancelled) return;
    state.middleExcelExportFile = null;
    state.middleHasCachedExport = false;
    state.middleExcelExportPath = "";
    if (preview.isTable) {
      state.middleExcelFile = {
        name: preview.fileName || "表格文件",
        filePath: preview.filePath || "",
        base64: "",
      };
      if (el("middleInputText")) {
        el("middleInputText").value =
          preview.previewText ||
          `已上传表格：${preview.fileName}\n点击“生成”后会自动读取“普通直连节点 / 节点链接”列，生成“中转加速节点”与“中转加速二维码”并导出文件。`;
      }
      showToast(
        preview.linkCount > 0
          ? `已读取表格：${preview.fileName}（${preview.linkCount} 条节点）`
          : `已读取表格：${preview.fileName}`,
      );
      return;
    }
    state.middleExcelFile = null;
    if (el("middleInputText")) {
      el("middleInputText").value = preview.textContent || "";
    }
    showToast(`已读取：${preview.fileName}`);
  } catch (error) {
    showToast(frontendErrorMessage(error, "读取文件失败"));
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.textContent = oldText;
    }
  }
}

function clearMiddleAcceleration() {
  state.middleRunId += 1;
  EventsOff("middle:log");
  ["middleInputText", "middleOutputText"].forEach((id) => {
    if (el(id)) el(id).value = "";
  });
  state.middleExcelFile = null;
  state.middleExcelExportFile = null;
  state.middleHasCachedExport = false;
  state.middleExcelExportPath = "";
  const button = el("convertMiddleBtn");
  if (button) {
    button.disabled = false;
    button.textContent = "生成";
  }
  setMiddleSummary("未生成");
}

async function exportMiddleAcceleration() {
  if (state.middleHasCachedExport && typeof backend().SaveLastMiddleExport === "function") {
    try {
      const path = await api.SaveLastMiddleExport();
      if (path) {
        state.middleExcelExportPath = path;
        showToast(`已导出：${path}`);
      }
      return;
    } catch (error) {
      const message = error?.message || String(error || "导出失败");
      showToast(message.includes("取消") ? "已取消导出" : `导出失败：${message}`);
      return;
    }
  }
  if (state.middleExcelExportFile?.base64) {
    const path = await saveExportFile(state.middleExcelExportFile);
    if (path) state.middleExcelExportPath = path;
    return;
  }
  if (state.middleExcelExportPath) {
    showToast(`已导出：${state.middleExcelExportPath}`);
    return;
  }
  if (state.middleExcelFile) return showToast("请先点击生成，生成完成后再导出表格");
  const content = el("middleOutputText")?.value || "";
  if (!content.trim()) return showToast("没有可导出的结果");
  if (typeof api.SaveTextFile === "function") {
    try {
      const fileName = `middle_acceleration_${new Date().toISOString().slice(0, 10)}.txt`;
      const path = await api.SaveTextFile(fileName, content);
      if (path) showToast(`已导出：${path}`);
      return;
    } catch (error) {
      const message = error?.message || String(error || "导出失败");
      showToast(message.includes("取消") ? "已取消导出" : `导出失败：${message}`);
      return;
    }
  }
  const blob = new Blob([content], { type: "text/plain;charset=utf-8" });
  const link = document.createElement("a");
  link.href = URL.createObjectURL(blob);
  link.download = `middle_acceleration_${new Date().toISOString().slice(0, 10)}.txt`;
  link.click();
  URL.revokeObjectURL(link.href);
  showToast("结果已导出");
}

function middleSettingsForm() {
  return {
    relayUrl: el("middleRelayUrl")?.value.trim() || "",
    username: el("middleRelayUsername")?.value.trim() || "",
    password: el("middleRelayPassword")?.value || "",
    entryId: el("middleEntryId")?.value.trim() || "",
    middleDomain: el("middleDomain")?.value.trim() || "",
  };
}

function normalizeMiddleSettingsHistory(history = {}) {
  return {
    current: history.current || {},
    relayUrls: Array.isArray(history.relayUrls) ? history.relayUrls : [],
    accounts: Array.isArray(history.accounts) ? history.accounts.filter((item) => item?.username) : [],
    entryIds: Array.isArray(history.entryIds) ? history.entryIds : [],
    middleDomains: Array.isArray(history.middleDomains) ? history.middleDomains : [],
  };
}

function applyMiddleSettings(settings = {}) {
  if (el("middleRelayUrl")) el("middleRelayUrl").value = settings.relayUrl || "";
  if (el("middleRelayUsername")) el("middleRelayUsername").value = settings.username || "";
  if (el("middleRelayPassword")) el("middleRelayPassword").value = settings.password || "";
  if (el("middleEntryId")) el("middleEntryId").value = settings.entryId || "";
  if (el("middleDomain")) el("middleDomain").value = settings.middleDomain || "";
  const accountCombo = document.querySelector('[data-middle-history="accounts"]');
  if (accountCombo) accountCombo.dataset.accountUsername = settings.username || "";
}

function legacyMiddleSettings() {
  try {
    return JSON.parse(localStorage.getItem(MIDDLE_SETTINGS_KEY) || "{}");
  } catch {
    localStorage.removeItem(MIDDLE_SETTINGS_KEY);
    return {};
  }
}

function middleSettingsHasValue(settings = {}) {
  return [settings.relayUrl, settings.username, settings.password, settings.entryId, settings.middleDomain].some((value) => String(value || "").trim());
}

function middleHistoryValues(kind) {
  const history = state.middleSettingsHistory;
  if (kind === "accounts") return history.accounts.map((item) => item.username);
  return Array.isArray(history[kind]) ? history[kind] : [];
}

function renderMiddleHistoryCombo(combo, showAll = false) {
  const input = combo.querySelector("input");
  const menu = combo.querySelector(".filter-combo-menu");
  const query = showAll ? "" : input.value.trim().toLowerCase();
  const values = middleHistoryValues(combo.dataset.middleHistory)
    .filter((value) => !query || String(value).toLowerCase().includes(query))
    .slice(0, 20);
  menu.innerHTML = values.length
    ? values.map((value) => `<button type="button" class="filter-combo-option" data-value="${escapeHtml(value)}"><span>${escapeHtml(value)}</span></button>`).join("")
    : `<div class="filter-combo-empty">暂无历史记录</div>`;
  combo.classList.add("open");
  combo.dataset.showAll = showAll ? "true" : "false";
  menu.classList.remove("hidden");
}

function fillMiddleAccountPassword(username) {
  const account = state.middleSettingsHistory.accounts.find((item) => item.username === username);
  if (!account) return false;
  if (el("middleRelayPassword")) el("middleRelayPassword").value = account.password || "";
  const combo = document.querySelector('[data-middle-history="accounts"]');
  if (combo) combo.dataset.accountUsername = username;
  return true;
}

function setupMiddleHistoryCombos() {
  document.querySelectorAll("[data-middle-history]").forEach((combo) => {
    const input = combo.querySelector("input");
    const clear = combo.querySelector(".filter-combo-clear");
    const toggle = combo.querySelector(".filter-combo-toggle");
    const menu = combo.querySelector(".filter-combo-menu");
    const kind = combo.dataset.middleHistory;
    input.addEventListener("focus", () => renderMiddleHistoryCombo(combo, true));
    input.addEventListener("click", () => renderMiddleHistoryCombo(combo, true));
    input.addEventListener("input", () => {
      if (kind === "accounts" && input.value !== combo.dataset.accountUsername) {
        delete combo.dataset.accountUsername;
        if (el("middleRelayPassword")) el("middleRelayPassword").value = "";
      }
      renderMiddleHistoryCombo(combo);
    });
    input.addEventListener("change", () => {
      if (kind === "accounts") fillMiddleAccountPassword(input.value.trim());
    });
    input.addEventListener("keydown", (event) => {
      if (event.key === "Escape") closeFilterCombo(combo);
      if (event.key === "ArrowDown") {
        const option = menu.querySelector(".filter-combo-option");
        if (option) {
          event.preventDefault();
          option.focus();
        }
      }
    });
    toggle.addEventListener("click", (event) => {
      event.preventDefault();
      event.stopPropagation();
      if (combo.classList.contains("open") && combo.dataset.showAll === "true") return closeFilterCombo(combo);
      input.focus();
      renderMiddleHistoryCombo(combo, true);
    });
    clear.addEventListener("click", (event) => {
      event.preventDefault();
      event.stopPropagation();
      input.value = "";
      if (kind === "accounts") {
        delete combo.dataset.accountUsername;
        if (el("middleRelayPassword")) el("middleRelayPassword").value = "";
      }
      input.focus();
      renderMiddleHistoryCombo(combo, true);
    });
    menu.addEventListener("click", (event) => {
      const option = event.target.closest(".filter-combo-option");
      if (!option) return;
      input.value = option.dataset.value || "";
      if (kind === "accounts") fillMiddleAccountPassword(input.value);
      closeFilterCombo(combo);
    });
  });
}

function refreshMiddleHistoryCombos() {
  document.querySelectorAll(".middle-history-combo.open").forEach((combo) => renderMiddleHistoryCombo(combo, combo.dataset.showAll === "true"));
}

async function saveMiddleSettings() {
  try {
    state.middleSettingsHistory = normalizeMiddleSettingsHistory(await api.SaveMiddleSettings(middleSettingsForm()));
    localStorage.removeItem(MIDDLE_SETTINGS_KEY);
    refreshMiddleHistoryCombos();
    showToast("中转设置和历史记录已保存");
  } catch (error) {
    showToast(frontendErrorMessage(error, "中转设置保存失败"));
  }
}

async function loadMiddleSettings() {
  const legacy = legacyMiddleSettings();
  try {
    let history = normalizeMiddleSettingsHistory(await api.GetMiddleSettingsHistory());
    if (!middleSettingsHasValue(history.current) && middleSettingsHasValue(legacy)) {
      history = normalizeMiddleSettingsHistory(await api.SaveMiddleSettings(legacy));
    }
    state.middleSettingsHistory = history;
    applyMiddleSettings(history.current);
    localStorage.removeItem(MIDDLE_SETTINGS_KEY);
  } catch (error) {
    console.error("加载中转设置历史失败", error);
    applyMiddleSettings(legacy);
  }
}

async function loadOverview() {
  await loadMiddleSettings();
  const cached = loadOverviewCache();
  if (cached) renderCachedOverview(cached);
  state.overview = await api.GetOverview();
  state.overviewReady = true;
  saveOverviewCache(state.overview);
  rebuildVpsIndex();
  setText("versionText", `版本 ${state.overview.appInfo.version}`);
  setText("dataPath", `数据目录：${state.overview.appInfo.dataDir}`);
  setText("vpsCount", state.overview.stats.vpsCount);
  setText("nodeCount", state.overview.stats.nodeCount);
  setText("backupCount", state.overview.stats.backupCount);
  renderVPS();
  fillAliasFilters();
  scheduleStartupStatusRefresh();
}

function showVpsLoadError(message) {
  const table = el("vpsRows");
  if (table) table.innerHTML = `<tr><td colspan="11" class="status-fail center">${escapeHtml(message || "VPS 数据读取失败")}</td></tr>`;
}

function renderVPS() {
  const statusCache = loadStatusCache();
  const vpsList = state.overview?.vpsList || [];
  const countryCounts = new Map();
  vpsList.forEach((item) => {
    const code = String(item.countryCode || "--").trim().toUpperCase() || "--";
    countryCounts.set(code, (countryCounts.get(code) || 0) + 1);
  });
  const countryFilter = el("vpsCountryFilter");
  const selectedCountry = String(countryFilter?.value || "").toUpperCase();
  if (countryFilter) {
    const countries = Array.from(countryCounts.keys())
      .filter((code) => code !== "--")
      .sort((a, b) => a.localeCompare(b));
    if (countryCounts.has("--")) countries.push("--");
    countryFilter.innerHTML = `<option value="">全部国家（${vpsList.length}）</option>${countries
      .map((code) => `<option value="${escapeHtml(code)}">${code === "--" ? "未识别" : escapeHtml(code)}（${countryCounts.get(code)}）</option>`)
      .join("")}`;
    countryFilter.value = countryCounts.has(selectedCountry) ? selectedCountry : "";
  }
  const activeCountry = countryFilter?.value || "";
  const visibleVPS = activeCountry
    ? vpsList.filter((item) => (String(item.countryCode || "--").trim().toUpperCase() || "--") === activeCountry)
    : vpsList;
  const rows = visibleVPS.map((item) => {
    const alias = item.alias || item.id;
    const cached = statusCache[alias] || {};
    const status = cached.singboxStatus || item.singboxStatus || "unknown";
    const awaitingHostKey = state.awaitingHostKeyAliases.has(String(alias || "").trim());
    const statusText = awaitingHostKey ? "待首次连接确认指纹" : statusTextMap(status);
    const statusClass = awaitingHostKey ? "warning" : singboxStatusClass(status);
    const cachedNodeText = /^正常\s+\d+\/\d+$/.test(cached.nodeText || "") ? "" : cached.nodeText;
    const nodeText = cachedNodeText || (item.nodeCount ? `${item.nodeCount} 个节点` : "无节点");
    const nodeClass = nodeStatusClass(nodeText);
    return `<tr>
      <td><button class="link-btn" data-vps-action="nodes" data-alias="${escapeHtml(alias)}">${escapeHtml(alias)}</button></td>
      <td><span class="badge country">${escapeHtml(item.countryCode || "--")}</span></td>
      <td class="code">${escapeHtml(item.address)}</td>
      <td class="code">${escapeHtml(item.port || 22)}</td>
      <td>${item.startPort ? `<span class="code">${item.startPort}</span>` : '<span class="muted">未获取</span>'}</td>
      <td>${escapeHtml(item.username)}</td>
      <td class="${item.domain ? "" : "muted"}">${escapeHtml(empty(item.domain))}</td>
      <td class="${item.middle_domain ? "" : "muted"}">${escapeHtml(empty(item.middle_domain))}</td>
      <td><span class="badge ${statusClass}${awaitingHostKey ? " host-key-pending" : ""}" id="status-${escapeHtml(alias)}"${awaitingHostKey ? ' title="待首次连接确认指纹"' : ""}>${escapeHtml(statusText)}</span></td>
      <td><span class="badge ${nodeClass}" id="node-status-${escapeHtml(alias)}">${escapeHtml(nodeText)}</span></td>
      <td><div class="actions">
        <button class="btn small primary" data-vps-action="add-node" data-alias="${escapeHtml(alias)}">新增节点</button>
        <button class="btn small outline-success" data-vps-action="add-multi-ip" data-alias="${escapeHtml(alias)}">新增多IP节点</button>
        <button class="btn small slate" data-vps-action="deploy" data-alias="${escapeHtml(alias)}">部署</button>
        <button class="btn small primary" data-vps-action="restart" data-alias="${escapeHtml(alias)}">重启</button>
        <button class="btn small danger-soft" data-vps-action="reboot" data-alias="${escapeHtml(alias)}">重启VPS</button>
        <button class="btn small warning" data-vps-action="sync" data-alias="${escapeHtml(alias)}">同步配置</button>
        <button class="btn small outline-warning" data-vps-action="json" data-alias="${escapeHtml(alias)}">编辑JSON</button>
        <button class="btn small outline-warning" data-vps-action="debug" data-alias="${escapeHtml(alias)}">调试</button>
        <button class="btn small outline" data-vps-action="log" data-alias="${escapeHtml(alias)}">日志</button>
        <button class="btn small outline" data-vps-action="modify" data-alias="${escapeHtml(alias)}">修改落地</button>
        <button class="btn small outline-success" data-vps-action="traffic" data-alias="${escapeHtml(alias)}">流量</button>
        <button class="btn small outline-warning" data-vps-action="portlimit" data-alias="${escapeHtml(alias)}">端口限速</button>
        <button class="btn small slate" data-vps-action="backups" data-alias="${escapeHtml(alias)}">备份还原</button>
        <button class="btn small danger" data-vps-action="delete" data-alias="${escapeHtml(alias)}">删除</button>
      </div></td>
    </tr>`;
  }).join("");
  el("vpsRows").innerHTML = rows || `<tr><td colspan="11" class="muted center">${activeCountry ? "当前国家暂无 VPS" : "暂无 VPS"}</td></tr>`;
  wireVPSTable();
}

function wireVPSTable() {
  el("vpsRows").onclick = (event) => {
    const button = event.target.closest("button[data-vps-action]");
    if (!button || button.disabled) return;
    const alias = button.dataset.alias || "";
    const actions = {
      nodes: () => openNodes(alias),
      "add-node": () => openAddNode(alias),
      "add-multi-ip": () => openAddMultiIPNode(alias),
      deploy: () => deploySingbox(alias, button),
      restart: () => controlSingbox(alias, "restart", button),
      reboot: () => rebootVps(alias, button),
      sync: () => syncAllJson(alias, button),
      json: () => openVpsJSON(alias),
      debug: () => openDebug(alias),
      log: () => viewSingboxLog(alias),
      modify: () => openModifyOutbound(alias),
      traffic: () => trafficRank(alias),
      portlimit: () => openPortLimit(alias),
      backups: () => openBackups(alias),
      delete: () => deleteVPS(alias, button),
    };
    actions[button.dataset.vpsAction]?.();
  };
}

function statusTextMap(status) {
  const map = { running: "运行中", stopped: "已停止", not_installed: "未安装", ssh_failed: "SSH失败", failed: "服务失败", error: "检测失败", unknown: "未检测" };
  return map[status] || "未知";
}

function renderBackupAliasOptions(targetAlias = state.backupTargetAlias) {
  const vpsList = state.overview?.vpsList || [];
  const currentVal = el("backupAliasFilter")?.value;
  if (targetAlias) {
    const others = vpsList.filter((v) => (v.alias || v.id) && (v.alias || v.id) !== targetAlias);
    const options = [
      `<option value="${escapeHtml(targetAlias)}">本机备份 (${escapeHtml(targetAlias)})</option>`,
      `<option value="">全部机器备份</option>`,
    ].concat(others.map((v) => `<option value="${escapeHtml(v.alias || v.id)}">${escapeHtml(v.alias || v.id)} 的备份</option>`)).join("");
    el("backupAliasFilter").innerHTML = options;
    if (currentVal && Array.from(el("backupAliasFilter").options).some((o) => o.value === currentVal)) {
      el("backupAliasFilter").value = currentVal;
    } else {
      el("backupAliasFilter").value = targetAlias;
    }
  } else {
    const options = [`<option value="">全部 VPS 备份</option>`].concat(
      vpsList.map((v) => `<option value="${escapeHtml(v.alias || v.id)}">${escapeHtml(v.alias || v.id)}</option>`)
    ).join("");
    el("backupAliasFilter").innerHTML = options;
    if (currentVal && Array.from(el("backupAliasFilter").options).some((o) => o.value === currentVal)) {
      el("backupAliasFilter").value = currentVal;
    }
  }
}

function fillAliasFilters() {
  const vpsList = state.overview.vpsList || [];
  const previous = {
    node: el("nodeAliasFilter").value,
    debug: el("debugAlias").value,
    iperf: el("debugIperfCurrent")?.value || "",
    rule: el("ruleAlias").value,
  };
  const options = [`<option value="">全部 VPS</option>`].concat(vpsList.map((v) => `<option value="${escapeHtml(v.alias || v.id)}">${escapeHtml(v.alias || v.id)}</option>`)).join("");
  const vpsOptions = options.replace('<option value="">全部 VPS</option>', "");
  el("nodeAliasFilter").innerHTML = options;
  if (previous.node && Array.from(el("nodeAliasFilter").options).some((item) => item.value === previous.node)) {
    el("nodeAliasFilter").value = previous.node;
  }
  renderBackupAliasOptions(state.backupTargetAlias);
  refreshOpenFilterCombos();
  el("debugAlias").innerHTML = vpsOptions;
  if (previous.debug && Array.from(el("debugAlias").options).some((item) => item.value === previous.debug)) el("debugAlias").value = previous.debug;
  if (el("debugIperfCurrent")) {
    el("debugIperfCurrent").innerHTML = `<option value="__local_windows__">本地 Windows</option>${vpsOptions}`;
    if (previous.iperf && Array.from(el("debugIperfCurrent").options).some((item) => item.value === previous.iperf)) el("debugIperfCurrent").value = previous.iperf;
  }
  updateDebugIperfTargetOptions(el("debugIperfCurrent")?.value || "");
  el("ruleAlias").innerHTML = vpsOptions;
  if (previous.rule && Array.from(el("ruleAlias").options).some((item) => item.value === previous.rule)) el("ruleAlias").value = previous.rule;
  if (el("singboxLogAlias")) {
    const prevLog = el("singboxLogAlias").value;
    el("singboxLogAlias").innerHTML = vpsOptions;
    if (prevLog && Array.from(el("singboxLogAlias").options).some((item) => item.value === prevLog)) {
      el("singboxLogAlias").value = prevLog;
    }
  }
  if (state.backupTargetAlias && !vpsList.some((item) => (item.alias || item.id) === state.backupTargetAlias)) {
    state.backupTargetAlias = "";
    setText("backupModalTitle", "备份还原");
  }
  renderProxyTargets();
}

function updateDebugIperfTargetOptions(currentAlias = "") {
  const target = el("debugIperfTarget");
  if (!target || !state.overview?.vpsList) return;
  const oldValue = target.value;
  target.innerHTML = state.overview.vpsList
    .map((v) => v.alias || v.id)
    .filter((alias) => alias && alias !== currentAlias)
    .map((alias) => `<option value="${escapeHtml(alias)}">${escapeHtml(alias)}</option>`)
    .join("");
  if (oldValue && oldValue !== currentAlias && Array.from(target.options).some((item) => item.value === oldValue)) {
    target.value = oldValue;
  }
}

function filterComboItems(kind) {
  const vpsList = state.overview?.vpsList || [];
  if (kind === "alias") {
    return vpsList.map((v) => ({ value: v.alias || v.id || "", meta: v.address || "" })).filter((item) => item.value);
  }
  const seen = new Set();
  return vpsList
    .map((v) => ({ value: String(v.address || "").trim(), meta: v.alias || v.id || "" }))
    .filter((item) => {
      if (!item.value || seen.has(item.value)) return false;
      seen.add(item.value);
      return true;
    });
}

function renderFilterCombo(combo, showAll = false) {
  const input = combo.querySelector("input");
  const menu = combo.querySelector(".filter-combo-menu");
  const query = showAll ? "" : input.value.trim().toLowerCase();
  const items = filterComboItems(combo.dataset.filterCombo)
    .filter((item) => !query || item.value.toLowerCase().includes(query) || item.meta.toLowerCase().includes(query))
    .slice(0, 30);
  menu.innerHTML = items.length
    ? items.map((item) => `<button type="button" class="filter-combo-option" data-value="${escapeHtml(item.value)}"><span>${escapeHtml(item.value)}</span><span class="filter-combo-option-meta">${escapeHtml(item.meta)}</span></button>`).join("")
    : `<div class="filter-combo-empty">暂无匹配</div>`;
  combo.classList.add("open");
  combo.dataset.showAll = showAll ? "true" : "false";
  menu.classList.remove("hidden");
}

function closeFilterCombo(combo) {
  combo.classList.remove("open");
  delete combo.dataset.showAll;
  combo.querySelector(".filter-combo-menu")?.classList.add("hidden");
}

function refreshOpenFilterCombos() {
  document.querySelectorAll(".filter-combo.open").forEach((combo) => {
    renderFilterCombo(combo, combo.dataset.showAll === "true");
  });
}

function setupFilterCombos() {
  document.querySelectorAll("[data-filter-combo]").forEach((combo) => {
    const input = combo.querySelector("input");
    const clear = combo.querySelector(".filter-combo-clear");
    const toggle = combo.querySelector(".filter-combo-toggle");
    const menu = combo.querySelector(".filter-combo-menu");
    input.addEventListener("focus", () => renderFilterCombo(combo));
    input.addEventListener("click", () => renderFilterCombo(combo));
    input.addEventListener("input", () => renderFilterCombo(combo));
    input.addEventListener("keydown", (event) => {
      if (event.key === "Escape") closeFilterCombo(combo);
      if (event.key === "ArrowDown") {
        const option = menu.querySelector(".filter-combo-option");
        if (option) {
          event.preventDefault();
          option.focus();
        }
      }
    });
    toggle.addEventListener("click", (event) => {
      event.preventDefault();
      event.stopPropagation();
      if (combo.classList.contains("open") && combo.dataset.showAll === "true") return closeFilterCombo(combo);
      input.focus();
      renderFilterCombo(combo, true);
    });
    clear.addEventListener("click", (event) => {
      event.preventDefault();
      event.stopPropagation();
      input.value = "";
      input.focus();
      renderFilterCombo(combo, true);
      state.nodePage = 1;
      renderNodes();
    });
    menu.addEventListener("click", (event) => {
      const option = event.target.closest(".filter-combo-option");
      if (!option) return;
      input.value = option.dataset.value || "";
      closeFilterCombo(combo);
      state.nodePage = 1;
      renderNodes();
    });
    menu.addEventListener("keydown", (event) => {
      if (!event.target.classList.contains("filter-combo-option")) return;
      const options = Array.from(menu.querySelectorAll(".filter-combo-option"));
      const index = options.indexOf(event.target);
      if (event.key === "Escape") {
        closeFilterCombo(combo);
        input.focus();
      } else if (event.key === "ArrowDown" && index < options.length - 1) {
        event.preventDefault();
        options[index + 1].focus();
      } else if (event.key === "ArrowUp") {
        event.preventDefault();
        if (index > 0) options[index - 1].focus();
        else input.focus();
      }
    });
  });
  document.addEventListener("click", (event) => {
    document.querySelectorAll(".filter-combo.open").forEach((combo) => {
      if (!combo.contains(event.target)) closeFilterCombo(combo);
    });
  });
}

function renderProxyTargets() {
  const box = el("proxyTargetOptions");
  if (!box || !state.overview) return;
  const selected = box.querySelector('input[name="proxyTarget"]:checked')?.value || "local";
  const targets = [{ value: "local", label: "本地" }]
    .concat(state.overview.vpsList.map((v) => ({ value: v.alias || v.id, label: v.alias || v.id })));
  const current = targets.some((target) => target.value === selected) ? selected : "local";
  box.innerHTML = targets.map((target) => `<label class="target-option"><input type="radio" name="proxyTarget" value="${escapeHtml(target.value)}" ${target.value === current ? "checked" : ""}> ${escapeHtml(target.label)}</label>`).join("");
  syncProxyTargetSelection();
}

function syncProxyTargetSelection() {
  const box = el("proxyTargetOptions");
  box?.querySelectorAll(".target-option").forEach((label) => {
    label.classList.toggle("selected", Boolean(label.querySelector("input")?.checked));
  });
}

async function loadNodes(force = false) {
  const selectValue = el("nodeAliasFilter") ? el("nodeAliasFilter").value : "";
  const key = selectValue || "__all__";
  if (!force && state.nodesLoadedKey === key) {
    renderNodes();
    return;
  }
  if (state.nodesLoadPromise && state.nodesLoadKey === key) return state.nodesLoadPromise;
  const loadId = ++state.nodesLoadId;
  if (state.nodesLoadedKey !== key) state.nodePage = 1;
  if (state.nodesLoadedKey !== key) {
    el("nodeRows").innerHTML = `<tr><td colspan="11" class="muted center">正在读取节点...</td></tr>`;
    state.nodeRowsHTML = "";
  }
  const promise = (async () => {
    let nodes;
    try {
      nodes = await api.GetNodes(selectValue);
    } catch (error) {
      if (loadId !== state.nodesLoadId) return;
      state.nodesLoadedKey = "";
      state.nodeRowsHTML = "";
      el("nodeRows").innerHTML = `<tr><td colspan="11" class="status-fail center">${escapeHtml(frontendErrorMessage(error, "节点读取失败"))}</td></tr>`;
      return;
    }
    if (loadId !== state.nodesLoadId) return;
    state.nodes = Array.isArray(nodes) ? nodes : [];
    state.nodesLoadedKey = key;
    const currentKeys = new Set(state.nodes.map(nodeKey));
    for (const cachedKey of state.nodeOutboundResults.keys()) {
      if (!currentKeys.has(cachedKey)) state.nodeOutboundResults.delete(cachedKey);
    }
    for (const selectedKey of state.nodeSelected) {
      if (!currentKeys.has(selectedKey)) state.nodeSelected.delete(selectedKey);
    }
    rebuildNodeIndex();
    renderNodes();
  })();
  state.nodesLoadKey = key;
  state.nodesLoadPromise = promise;
  try {
    await promise;
  } finally {
    if (state.nodesLoadPromise === promise) {
      state.nodesLoadPromise = null;
      state.nodesLoadKey = "";
    }
  }
}

function renderNodes() {
  const aliasText = el("nodeAliasText")?.value.trim().toLowerCase() || "";
  const vpsIpText = el("nodeVpsIpSearch")?.value.trim().toLowerCase() || "";
  const groupText = el("nodeGroupSearch")?.value.trim().toLowerCase() || "";
  const outboundText = el("nodeSearch")?.value.trim() || "";
  const portText = el("nodePortSearch")?.value.trim() || "";
  const outboundQueries = parseOutboundFilterQueries(outboundText);
  syncNodeOutboundBatchUI(outboundQueries, false);
  const allNodes = filteredNodes(aliasText, vpsIpText, groupText, outboundText, portText, outboundQueries);
  const pages = Math.max(1, Math.ceil(allNodes.length / state.nodePageSize));
  if (state.nodePage > pages) state.nodePage = pages;
  const start = (state.nodePage - 1) * state.nodePageSize;
  const visibleNodes = allNodes.slice(start, start + state.nodePageSize);
  const rows = visibleNodes.map((node) => {
    const vps = vpsByAlias(node.vpsAlias);
    const key = nodeKey(node);
    const checked = state.nodeSelected.has(key) ? "checked" : "";
    const docBusy = state.exportingNodeDocs.has(key);
    const outboundResult = state.nodeOutboundResults.get(key);
    const outboundStatus = outboundResult ? (outboundResult.success ? outboundResult.outbound_ip : outboundResult.message) : "未查询";
    const fullOutbound = outboundFull(node);
    const dupKey = normalizeOutboundDuplicateKey(node);
    const dupPeers = dupKey ? (state.outboundIpPeers.get(dupKey) || []) : [];
    const isDuplicateOutbound = dupPeers.length > 1;
    const outboundCellClass = fullOutbound
      ? (isDuplicateOutbound ? "copy-cell duplicate-outbound" : "copy-cell")
      : "muted";
    const outboundCellTitle = formatOutboundCellTitle(fullOutbound, dupPeers);
    return `<tr>
      <td><input type="checkbox" class="node-select" data-key="${escapeHtml(key)}" ${checked}></td>
      <td title="${escapeHtml(node.vpsAlias)}">${escapeHtml(node.vpsAlias)}</td>
      <td class="code">${escapeHtml(vps.address || "")}</td>
      <td title="${escapeHtml(node.tag || node.fileName)}">${escapeHtml(node.tag || node.fileName)}</td>
      <td><span class="badge">${escapeHtml(nodeProtocolLabel(node))}</span></td>
      <td class="code">${escapeHtml(node.listenPort || "")}</td>
      <td>${escapeHtml(vps.domain || vps.address || "-")}</td>
      <td><button class="link-btn outbound-query" data-key="${escapeHtml(key)}">${escapeHtml(outboundStatus)}</button></td>
      <td class="${outboundCellClass}" data-copy="${escapeHtml(fullOutbound)}" title="${escapeHtml(outboundCellTitle)}">${escapeHtml(node.outboundIp || "无")}</td>
      <td><div class="actions node-actions">
        <button class="btn small secondary" data-action="detail" data-key="${escapeHtml(key)}">详情</button>
        <button class="btn small success" data-action="copy" data-key="${escapeHtml(key)}">复制</button>
        <button class="btn small danger" data-action="delete" data-key="${escapeHtml(key)}">删除</button>
        <button class="btn small warning" data-action="delete-group" data-key="${escapeHtml(key)}">删除同组</button>
        <button class="btn small slate" data-action="copy-group" data-key="${escapeHtml(key)}">复制同组</button>
        <button class="btn small primary" data-action="download-group" data-key="${escapeHtml(key)}">下载</button>
        <button class="btn small success" data-action="doc" data-key="${escapeHtml(key)}" ${docBusy ? "disabled" : ""}>${docBusy ? "导出中" : "文档"}</button>
      </div></td>
      <td><button class="btn small secondary" data-action="qr" data-key="${escapeHtml(key)}">二维码</button></td>
    </tr>`;
  }).join("");
  const tbody = el("nodeRows");
  const tableCard = tbody?.closest(".nodes-table-card");
  const active = tbody?.contains(document.activeElement) ? document.activeElement : null;
  const focusKey = active?.dataset?.key || "";
  const focusKind = active?.classList?.contains("node-select")
    ? "select"
    : active?.classList?.contains("outbound-query")
      ? "outbound"
      : active?.dataset?.action || "";
  const scrollTop = tableCard?.scrollTop || 0;
  const scrollLeft = tableCard?.scrollLeft || 0;
  const nextHTML = rows || `<tr><td colspan="11" class="muted center">没有找到任何节点配置</td></tr>`;
  if (tbody && state.nodeRowsHTML !== nextHTML) {
    tbody.innerHTML = nextHTML;
    state.nodeRowsHTML = nextHTML;
    wireNodeTable();
    if (focusKey) {
      const target = Array.from(tbody.querySelectorAll("[data-key]")).find((item) => {
        if (item.dataset.key !== focusKey) return false;
        if (focusKind === "select") return item.classList.contains("node-select");
        if (focusKind === "outbound") return item.classList.contains("outbound-query");
        return item.dataset.action === focusKind;
      });
      try {
        target?.focus({ preventScroll: true });
      } catch {
        target?.focus();
      }
    }
    if (tableCard) {
      tableCard.scrollTop = scrollTop;
      tableCard.scrollLeft = scrollLeft;
    }
  }
  const batchSuffix = outboundQueries.length > 1 ? `（批量筛选 ${outboundQueries.length} 项）` : "";
  setText("nodeSummaryText", `共 ${allNodes.length} 条，当前页 ${visibleNodes.length} 条${batchSuffix}`);
  setText("nodePageText", `第 ${state.nodePage} / ${pages} 页`);
  el("nodePrevPageBtn").disabled = state.nodePage <= 1;
  el("nodeNextPageBtn").disabled = state.nodePage >= pages;
  updateNodeSelectionState();
}

function filteredNodes(aliasText = "", vpsIpText = "", groupText = "", outboundText = "", portText = "", preParsedQueries = null) {
  const queries = Array.isArray(preParsedQueries) ? preParsedQueries : parseOutboundFilterQueries(outboundText);
  return state.nodes.filter((node) => {
    const vps = vpsByAlias(node.vpsAlias);
    const group = groupFromNode(node).toLowerCase();
    const vpsIp = String(vps.address || "").toLowerCase();
    if (aliasText && !String(node.vpsAlias || "").toLowerCase().includes(aliasText)) return false;
    if (vpsIpText && !vpsIp.includes(vpsIpText)) return false;
    if (groupText && !group.includes(groupText)) return false;
    if (queries.length && !matchesNodeOutboundFilter(node, state.nodeSearchIndex.get(nodeKey(node)) || "", queries)) return false;
    if (portText && String(node.listenPort || "") !== portText) return false;
    return true;
  });
}

function currentFilteredNodes() {
  const aliasText = el("nodeAliasText")?.value.trim().toLowerCase() || "";
  const vpsIpText = el("nodeVpsIpSearch")?.value.trim().toLowerCase() || "";
  const groupText = el("nodeGroupSearch")?.value.trim().toLowerCase() || "";
  const outboundText = el("nodeSearch")?.value.trim() || "";
  const portText = el("nodePortSearch")?.value.trim() || "";
  return filteredNodes(aliasText, vpsIpText, groupText, outboundText, portText);
}

function syncNodeOutboundBatchUI(queries = null, syncTextarea = true) {
  const input = el("nodeSearch");
  const list = Array.isArray(queries) ? queries : parseOutboundFilterQueries(input?.value || "");
  const toggle = el("nodeBatchSearchToggle");
  const countEl = el("nodeBatchCountText");
  const textarea = el("nodeBatchSearchInput");
  if (toggle) {
    toggle.textContent = list.length > 1 ? `批量(${list.length})` : "批量";
    toggle.classList.toggle("active", list.length > 1);
  }
  if (countEl) {
    countEl.textContent = `${list.length} 条`;
  }
  if (syncTextarea && textarea && document.activeElement !== textarea) {
    textarea.value = list.map((q) => q.display).join("\n");
  }
}

function setNodeOutboundFilterValue(rawText, triggerRender = true) {
  const queries = parseOutboundFilterQueries(rawText);
  const input = el("nodeSearch");
  const textarea = el("nodeBatchSearchInput");
  if (input) input.value = queries.map((q) => q.display).join(", ");
  if (textarea) textarea.value = queries.map((q) => q.display).join("\n");
  syncNodeOutboundBatchUI(queries, false);
  if (triggerRender) {
    state.nodePage = 1;
    renderNodes();
  }
}

function closeNodeBatchPopover() {
  const combo = el("nodeOutboundCombo");
  const pop = el("nodeBatchSearchPopover");
  combo?.classList.remove("open");
  pop?.classList.add("hidden");
  pop?.classList.remove("align-right");
}

function openNodeBatchPopover() {
  document.querySelectorAll(".filter-combo.open").forEach((combo) => closeFilterCombo(combo));
  const combo = el("nodeOutboundCombo");
  const pop = el("nodeBatchSearchPopover");
  const textarea = el("nodeBatchSearchInput");
  if (!combo || !pop) return;
  const queries = parseOutboundFilterQueries(el("nodeSearch")?.value || "");
  if (textarea) textarea.value = queries.map((q) => q.display).join("\n");
  syncNodeOutboundBatchUI(queries, false);
  pop.classList.remove("align-right");
  combo.classList.add("open");
  pop.classList.remove("hidden");
  const rect = combo.getBoundingClientRect();
  if (rect.left + 400 > window.innerWidth - 16) {
    pop.classList.add("align-right");
  }
  setTimeout(() => textarea?.focus(), 20);
}

function bindMultiLineFilterPaste(inputId) {
  const input = el(inputId);
  if (!input) return;
  input.addEventListener("paste", (event) => {
    const pasted = event.clipboardData?.getData("text") || "";
    if (!/[\r\n\t]/.test(pasted)) return;
    event.preventDefault();
    const tokens = pasted.split(/[\r\n,;，；\s]+/).map((s) => s.trim()).filter(Boolean);
    const normalized = tokens.join(", ");
    const start = typeof input.selectionStart === "number" ? input.selectionStart : input.value.length;
    const end = typeof input.selectionEnd === "number" ? input.selectionEnd : input.value.length;
    const before = input.value.slice(0, start).trim();
    const after = input.value.slice(end).trim();
    const merged = [before, normalized, after].filter(Boolean).join(", ");
    input.value = merged;
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

function setupNodeOutboundBatchFilter() {
  bindMultiLineFilterPaste("nodeSearch");
  bindMultiLineFilterPaste("deletedFilterKeyword");

  on("nodeSearchClearBtn", "click", (event) => {
    event.preventDefault();
    event.stopPropagation();
    setNodeOutboundFilterValue("", true);
    el("nodeSearch")?.focus();
  });
  on("nodeBatchSearchToggle", "click", (event) => {
    event.preventDefault();
    event.stopPropagation();
    if (el("nodeOutboundCombo")?.classList.contains("open")) {
      closeNodeBatchPopover();
    } else {
      openNodeBatchPopover();
    }
  });
  on("nodeBatchSearchInput", "input", () => {
    const raw = el("nodeBatchSearchInput")?.value || "";
    const queries = parseOutboundFilterQueries(raw);
    if (el("nodeSearch")) el("nodeSearch").value = queries.map((q) => q.display).join(", ");
    syncNodeOutboundBatchUI(queries, false);
    state.nodePage = 1;
    renderNodesDebounced();
  });
  on("nodeBatchClearBtn", "click", () => {
    setNodeOutboundFilterValue("", true);
    el("nodeBatchSearchInput")?.focus();
  });
  on("nodeBatchApplyBtn", "click", () => {
    const raw = el("nodeBatchSearchInput")?.value || "";
    setNodeOutboundFilterValue(raw, true);
    closeNodeBatchPopover();
  });
  document.addEventListener("click", (event) => {
    const combo = el("nodeOutboundCombo");
    if (combo?.classList.contains("open") && !combo.contains(event.target)) {
      closeNodeBatchPopover();
    }
  });
  document.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && el("nodeOutboundCombo")?.classList.contains("open")) {
      closeNodeBatchPopover();
    }
  });
}

let lastSelectedInputKey = null;

function wireNodeTable() {
  const tbody = el("nodeRows");
  if (!tbody) return;
  tbody.onchange = (event) => {
    const input = event.target.closest(".node-select");
    if (!input) return;
    if (input.checked) state.nodeSelected.add(input.dataset.key);
    else state.nodeSelected.delete(input.dataset.key);
    lastSelectedInputKey = input.dataset.key;
    updateNodeSelectionState();
  };
  tbody.onclick = (event) => {
    const input = event.target.closest(".node-select");
    if (input) {
      if (event.shiftKey && lastSelectedInputKey && lastSelectedInputKey !== input.dataset.key) {
        const allInputs = Array.from(tbody.querySelectorAll(".node-select"));
        const lastIdx = allInputs.findIndex((item) => item.dataset.key === lastSelectedInputKey);
        const currIdx = allInputs.findIndex((item) => item.dataset.key === input.dataset.key);
        if (lastIdx !== -1 && currIdx !== -1) {
          const [start, end] = [Math.min(lastIdx, currIdx), Math.max(lastIdx, currIdx)];
          const targetChecked = input.checked;
          for (let i = start; i <= end; i++) {
            const targetInput = allInputs[i];
            targetInput.checked = targetChecked;
            if (targetChecked) state.nodeSelected.add(targetInput.dataset.key);
            else state.nodeSelected.delete(targetInput.dataset.key);
          }
          updateNodeSelectionState();
        }
      }
      lastSelectedInputKey = input.dataset.key;
      return;
    }
    const copyCell = event.target.closest(".copy-cell");
    if (copyCell) {
      const value = copyCell.dataset.copy || "";
      copyText(value, value ? `已复制落地：${value}` : "落地信息已复制");
      return;
    }
    const outboundButton = event.target.closest(".outbound-query");
    if (outboundButton) {
      queryOutboundByKey(outboundButton.dataset.key);
      return;
    }
    const button = event.target.closest("button[data-action]");
    if (!button || button.disabled) return;
    const node = findNodeByKey(button.dataset.key);
    if (!node) return showToast("节点不存在");
    const group = groupFromNode(node);
    switch (button.dataset.action) {
      case "detail":
        showNodeDetail(button.dataset.key);
        break;
      case "copy":
        copyNodeLink(button.dataset.key);
        break;
      case "delete":
        deleteNode(node.vpsAlias, node.fileName);
        break;
      case "delete-group":
        deleteNodeGroup(node.vpsAlias, group);
        break;
      case "copy-group":
        copyGroupLinks(node.vpsAlias, group);
        break;
      case "download-group":
        downloadGroup(node.vpsAlias, group);
        break;
      case "doc":
        downloadNodeDoc(button.dataset.key);
        break;
      case "qr":
        showNodeQR(button.dataset.key);
        break;
    }
  };
}

function updateNodeSelectionState() {
  setText("nodeSelectedCount", state.nodeSelected.size);
  ["batchDeleteNodesBtn", "batchForceDeleteNodesBtn", "batchRulesBtn", "batchCopyLinksBtn", "batchExportDocBtn"].forEach((id) => {
    const button = el(id);
    if (button) button.disabled = state.nodeSelected.size === 0;
  });
  const visibleKeys = Array.from(document.querySelectorAll(".node-select")).map((input) => input.dataset.key);
  const selectAll = el("selectAllNodesInput");
  if (selectAll) selectAll.checked = visibleKeys.length > 0 && visibleKeys.every((key) => state.nodeSelected.has(key));
}

function findNodeByKey(key) {
  return state.nodeIndex.get(key);
}

function beginBackupAction() {
  return {
    actionId: ++state.backupActionId,
    loadId: state.backupLoadId,
    sourceAlias: el("backupAliasFilter").value,
    targetAlias: state.backupTargetAlias,
  };
}

function backupActionCurrent(action, loadId = action.loadId) {
  return action.actionId === state.backupActionId &&
    loadId === state.backupLoadId &&
    el("backupAliasFilter").value === action.sourceAlias &&
    state.backupTargetAlias === action.targetAlias &&
    !el("backupModal").classList.contains("hidden");
}

function clearBackupPreview() {
  state.backupExpandedPath = "";
  state.backupExpandedContent = "";
  state.backupEditingPath = "";
}

async function loadBackups() {
  const requestId = ++state.backupLoadId;
  const sourceAlias = el("backupAliasFilter").value;
  let backups;
  try {
    backups = await api.GetBackups(sourceAlias);
  } catch (error) {
    if (requestId === state.backupLoadId && !el("backupModal").classList.contains("hidden")) {
      el("backupRows").innerHTML = `<tr><td colspan="5" class="status-fail">${escapeHtml(frontendErrorMessage(error, "备份读取失败"))}</td></tr>`;
    }
    return;
  }
  if (requestId !== state.backupLoadId || el("backupModal").classList.contains("hidden")) return;
  state.backups = Array.isArray(backups) ? backups : [];
  const rows = state.backups.map((file) => {
    const expanded = state.backupExpandedPath === file.path;
    const target = state.backupTargetAlias || el("backupAliasFilter").value || "";
    const source = file.sourceAlias || backupSourceAlias(file.name);
    const isCrossServer = Boolean(target && source && source.toLowerCase() !== target.toLowerCase());
    const deployLabel = isCrossServer ? `还原到本机 (${escapeHtml(target)})` : "还原到本机";
    const deployClass = isCrossServer ? "warning" : "primary";
    const deployTitle = isCrossServer
      ? `将【${escapeHtml(source)}】的历史备份还原并覆盖部署到当前本机【${escapeHtml(target)}】`
      : `将当前本机的备份还原并部署`;
    const preview = expanded ? `<tr class="backup-expand-row"><td colspan="5">
      <div class="backup-expand-panel">
        <div class="backup-expand-head">
          <span>${escapeHtml(file.name)}</span>
          <div class="actions">
            <button class="btn small secondary" data-backup-action="copy" data-path="${escapeHtml(file.path)}">复制</button>
            ${state.backupEditingPath === file.path
              ? `<button class="btn small primary" data-backup-action="save" data-path="${escapeHtml(file.path)}">保存部署</button>`
              : `<button class="btn small warning" data-backup-action="edit" data-path="${escapeHtml(file.path)}">编辑</button>`}
            <button class="btn small secondary" data-backup-action="read" data-path="${escapeHtml(file.path)}">收起</button>
          </div>
        </div>
        <textarea class="backup-expand-content" data-backup-path="${escapeHtml(file.path)}" ${state.backupEditingPath === file.path ? "" : "readonly"}>${escapeHtml(state.backupExpandedContent)}</textarea>
      </div>
    </td></tr>` : "";
    return `<tr class="${expanded ? "selected-row" : ""}">
    <td class="code" title="${escapeHtml(source || "通用")}"><strong>${escapeHtml(source || "通用")}</strong></td>
    <td class="code" title="${escapeHtml(file.name)}">${escapeHtml(file.name)}</td><td>${formatSize(file.size)}</td><td>${escapeHtml(file.modified)}</td>
    <td><div class="actions">
      <button class="btn small secondary" data-backup-action="read" data-path="${escapeHtml(file.path)}">${expanded ? "收起" : "查看"}</button>
      <button class="btn small secondary" data-backup-action="diff" data-path="${escapeHtml(file.path)}">对比</button>
      <button class="btn small ${deployClass}" data-backup-action="restore" data-path="${escapeHtml(file.path)}" title="${deployTitle}">${deployLabel}</button>
      <button class="btn small danger" data-backup-action="delete" data-path="${escapeHtml(file.path)}">删除</button>
    </div></td>
  </tr>${preview}`;
  }).join("");
  el("backupRows").innerHTML = rows || `<tr><td colspan="5" class="muted">暂无备份</td></tr>`;
  wireBackupTable();
}

async function previewBackupDiff(path) {
  const target = state.backupTargetAlias || el("backupAliasFilter")?.value || "";
  try {
    const diff = await api.PreviewBackupDiff(target, path);
    const lines = [diff.message || "对比完成"];
    if (diff.added?.length) lines.push(`\n[将新增 ${diff.added.length} 个]\n- ${diff.added.join("\n- ")}`);
    if (diff.modified?.length) lines.push(`\n[将变更 ${diff.modified.length} 个]\n- ${diff.modified.join("\n- ")}`);
    if (diff.removed?.length) lines.push(`\n[将移除 ${diff.removed.length} 个]\n- ${diff.removed.join("\n- ")}`);
    if (diff.bindIpWarnings?.length) lines.push(`\n[⚠ 跨机 IP 绑定警告]\n- ${diff.bindIpWarnings.join("\n- ")}`);
    showDetail(`备份差异预览 (${target || "当前"})`, lines.join("\n"));
  } catch (err) {
    showToast(`对比失败：${err?.message || err}`);
  }
}

function wireBackupTable() {
  el("backupRows").onclick = (event) => {
    const button = event.target.closest("button[data-backup-action]");
    if (!button || button.disabled) return;
    const path = button.dataset.path || "";
    const actions = {
      read: () => readBackup(path),
      diff: () => previewBackupDiff(path),
      copy: () => copyBackupContent(path),
      edit: () => enableBackupJsonEdit(path),
      save: () => saveBackupJson(path),
      restore: () => restoreBackup(path),
      delete: () => deleteBackup(path),
    };
    actions[button.dataset.backupAction]?.();
  };
}

function backupSourceAlias(name) {
  const text = String(name || "");
  const matched = text.match(/^(?:~)?(.*)_\d{8}_\d{6}_all\.json$/i);
  if (matched) {
    try { return decodeURIComponent(matched[1]); } catch { return matched[1]; }
  }
  const parts = text.split("_");
  return parts.length > 1 ? parts[0] : "";
}

function formatSize(size) {
  if (size > 1048576) return `${(size / 1048576).toFixed(2)} MB`;
  if (size > 1024) return `${(size / 1024).toFixed(1)} KB`;
  return `${size} B`;
}

async function readBackup(path) {
  if (state.backupExpandedPath === path) {
    state.backupActionId += 1;
    clearBackupPreview();
    await loadBackups();
    return false;
  }
  const action = beginBackupAction();
  let content;
  try {
    content = await api.ReadBackup(path);
  } catch (error) {
    if (backupActionCurrent(action)) throw error;
    return false;
  }
  if (!backupActionCurrent(action)) return false;
  state.backupExpandedPath = path;
  state.backupEditingPath = "";
  try { state.backupExpandedContent = JSON.stringify(JSON.parse(content), null, 2); }
  catch { state.backupExpandedContent = content; }
  const renderLoadId = state.backupLoadId + 1;
  await loadBackups();
  return backupActionCurrent(action, renderLoadId);
}

async function copyBackupContent(path) {
  const input = backupEditor(path);
  let content = input ? input.value : "";
  if (!content && state.backupExpandedPath === path) content = state.backupExpandedContent;
  if (!content) {
    content = await api.ReadBackup(path);
    try { content = JSON.stringify(JSON.parse(content), null, 2); } catch {}
  }
  await copyText(content, "备份内容已复制");
}

async function enableBackupJsonEdit(path) {
  if (state.backupExpandedPath !== path) {
    if (!await readBackup(path)) return;
  }
  const action = beginBackupAction();
  if (!backupActionCurrent(action)) return;
  state.backupEditingPath = path;
  const renderLoadId = state.backupLoadId + 1;
  await loadBackups();
  if (!backupActionCurrent(action, renderLoadId)) return;
  backupEditor(path)?.focus();
  showToast("已进入编辑模式");
}

async function saveBackupJson(path) {
  const alias = state.backupTargetAlias || el("backupAliasFilter").value;
  if (!alias) return showToast("请先选择目标 VPS");
  if (state.backupEditingPath !== path) return showToast("请先点击编辑");
  const input = backupEditor(path);
  const content = input ? input.value : state.backupExpandedContent;
  if (!content.trim()) return showToast("JSON 内容不能为空");
  if (!await appConfirm(`确认将当前编辑的 JSON 部署到 ${alias} 并重启 sing-box 吗？\n原备份文件不会被修改；失败会自动回滚。`, "保存部署 JSON")) return;
  setBackupBusy(true);
  try {
    showToast("正在保存并部署 JSON...");
    const result = await api.ImportAllJSONAndDeploy(alias, content);
    if (!result.success) {
      showDetail("JSON 保存部署失败", result);
      showToast("保存部署失败，已尝试回滚");
      return;
    }
    await finishBackupDeployment(alias, "保存部署完成");
  } finally {
    setBackupBusy(false);
  }
}

function backupEditor(path) {
  return Array.from(document.querySelectorAll(".backup-expand-content")).find((item) => item.dataset.backupPath === path);
}

async function deleteBackup(path) {
  if (!await appConfirm("确认删除该备份吗？", "删除备份")) return;
  await api.DeleteBackup(path);
  showToast("备份已删除");
  await loadBackups();
  await refreshOverviewAfterChange();
  notifyNodeDataChanged(state.backupTargetAlias || "");
}

function setBackupProgress(percent, text = "") {
  const box = el("backupProgress");
  if (!box) return;
  const value = Math.max(0, Math.min(100, Number(percent) || 0));
  box.classList.remove("hidden");
  box.scrollIntoView({ behavior: "smooth", block: "nearest" });
  if (el("backupProgressBar")) el("backupProgressBar").style.width = `${value}%`;
  setText("backupProgressPercent", `${Math.round(value)}%`);
  if (text) setText("backupProgressText", text);
}

function resetBackupProgress() {
  el("backupProgress")?.classList.add("hidden");
  if (el("backupProgressBar")) el("backupProgressBar").style.width = "0%";
  setText("backupProgressPercent", "0%");
  setText("backupProgressText", "准备执行");
  setText("backupProgressResult", "准备执行");
}

async function restoreBackup(path) {
  const alias = state.backupTargetAlias || el("backupAliasFilter").value;
  if (!alias) return showToast("请先选择目标 VPS");
  const file = state.backups.find((item) => item.path === path);
  const fileName = file?.name || String(path || "").split(/[\\/]/).pop() || "";
  const source = file?.sourceAlias || backupSourceAlias(fileName);
  const isMigration = Boolean(source && source.toLowerCase() !== alias.toLowerCase());
  const title = isMigration ? "跨机器还原到本机" : "还原到本机";
  const message = isMigration
    ? `【确认跨机器还原到当前本机】\n\n您正在将主机【${source}】的历史备份文件还原到当前本机【${alias}】！\n\n此操作会用【${source}】备份中的全部节点配置替换【${alias}】的本地节点，并下发部署到【${alias}】重启 sing-box 生效。\n\n确认将【${source}】的备份还原并覆盖部署到【${alias}】吗？`
    : `确认用该备份覆盖【${alias}】的本地节点配置，并部署到该服务器吗？\n部署成功后会自动重启 sing-box。`;
  if (!await appConfirm(message, title)) return;
  setBackupBusy(true);
  try {
    setBackupProgress(15, `正在读取并解析【${source || "历史"}】备份配置...`);
    setText("backupProgressResult", `正在将备份还原部署到【${alias}】...`);
    showToast(isMigration ? `正在将【${source}】备份还原到【${alias}】...` : "正在还原并部署配置...");
    let publish;
    setBackupProgress(45, `正在下发配置文件到【${alias}】(SSH)...`);
    if (isMigration) {
      if (typeof api.MigrateBackup === "function") {
        publish = await api.MigrateBackup(alias, path);
      } else {
        const content = await api.ReadBackup(path);
        publish = await api.ImportAllJSONAndDeploy(alias, content);
      }
    } else {
      if (typeof api.RestoreBackup === "function") {
        publish = await api.RestoreBackup(alias, path);
      } else {
        const content = await api.ReadBackup(path);
        publish = await api.ImportAllJSONAndDeploy(alias, content);
      }
    }
    if (!publish.success) {
      setBackupProgress(100, `${title}失败`);
      setText("backupProgressResult", `${title}失败: ${publish.message || "执行未成功"}`);
      showDetail(`${title}失败`, publish);
      showToast(`${title}失败: ${publish.message || "执行未成功"}`);
      return;
    }
    setBackupProgress(80, "正在重启服务并同步状态...");
    await finishBackupDeployment(alias, isMigration ? `已成功将【${source}】备份还原部署到【${alias}】` : "还原部署完成");
    setBackupProgress(100, "还原部署完成！");
    setText("backupProgressResult", "还原部署已完成，状态已同步");
    await new Promise((r) => setTimeout(r, 600));
  } finally {
    setBackupBusy(false);
  }
}

function setBackupBusy(busy) {
  document.querySelectorAll("#backupModal button, #backupModal select, #backupModal textarea").forEach((item) => {
    item.disabled = busy;
  });
}

async function finishBackupDeployment(alias, message) {
  let finalMessage = message;
  try {
    const backup = await api.BackupNow(alias);
    finalMessage += `，已备份：${backup.name}`;
  } catch (error) {
    finalMessage += `，但自动备份失败：${error?.message || "未知错误"}`;
  }
  closeBackupModal();
  await refreshStatusAfterVpsChange(alias);
  await showNodesForAlias("");
  showToast(finalMessage);
}

async function backupNow() {
  const alias = state.backupTargetAlias || el("backupAliasFilter").value;
  if (!alias) return showToast("请先选择 VPS");
  const btn = el("backupNowBtn");
  if (btn?.disabled) return;
  try {
    if (btn) {
      btn.disabled = true;
      btn.textContent = "备份中...";
    }
    setBackupProgress(30, `正在为【${alias}】生成配置备份...`);
    setText("backupProgressResult", `正在备份【${alias}】...`);
    showToast(`正在为【${alias}】生成备份...`);
    const file = await api.BackupNow(alias);
    setBackupProgress(100, `已备份：${file.name}`);
    setText("backupProgressResult", `已备份【${alias}】：${file.name}`);
    showToast(`已备份【${alias}】：${file.name}`);
    await loadBackups();
    await refreshOverviewAfterChange();
    notifyNodeDataChanged(alias);
  } catch (err) {
    setBackupProgress(100, `备份失败: ${err?.message || err}`);
    showToast(`备份失败: ${err?.message || err}`);
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.textContent = "立即备份";
    }
  }
}

async function restoreJsonFromNodes() {
  const alias = state.backupTargetAlias || el("backupAliasFilter").value;
  if (!alias) return showToast("请先选择 VPS");
  const btn = el("restoreJsonBtn");
  if (btn?.disabled) return;
  setBackupBusy(true);
  try {
    if (btn) btn.textContent = "生成中...";
    setBackupProgress(30, "正在根据本地节点生成还原 JSON...");
    setText("backupProgressResult", "正在生成还原 JSON...");
    showToast("正在根据本地节点生成还原 JSON...");
    const backup = await api.BackupAllJSONFromNodes(alias);
    setBackupProgress(100, `还原 JSON 已生成：${backup.name}`);
    setText("backupProgressResult", `还原 JSON 已保存：${backup.name}`);
    await loadBackups();
    await refreshOverviewAfterChange();
    notifyNodeDataChanged(alias);
    showToast("可迁移 all.json 已保存到备份列表：" + backup.name);
  } catch (error) {
    setBackupProgress(100, "保存还原 JSON 失败");
    showToast("保存还原 JSON 失败：" + frontendErrorMessage(error, "未知错误"));
  } finally {
    if (btn) btn.textContent = "保存还原 JSON";
    setBackupBusy(false);
  }
}

function setView(name, options = {}) {
  document.querySelectorAll(".nav-item").forEach((btn) => btn.classList.toggle("active", btn.dataset.view === name));
  ["vps", "nodes", "proxy", "middle", "backups", "records", "connections", "rules", "deleted", "debug"].forEach((view) => el(`${view}View`).classList.toggle("hidden", view !== name));
  const titles = {
    vps: ["VPS 连接列表", "管理服务器、Sing-box 状态和节点配置。"],
    nodes: ["所有节点的聚合列表", ""],
    proxy: ["代理检测", "SOCKS5、HTTP 验证真实代理请求；VMess、Trojan 仅检测端点连通。"],
    middle: ["中转加速", "批量生成中转后的节点或代理地址。"],
    backups: ["备份记录", "查看、还原、删除本地备份文件。"],
    records: ["节点记录", "管理节点采购和续费记录。"],
    connections: ["连接记录", "导入、搜索、导出落地连接信息。"],
    rules: ["规则组", "管理并应用节点路由规则组。"],
    deleted: ["删除记录", "自动删除会保留节点快照，可在这里恢复并重新发布到对应 VPS。"],
    debug: ["VPS 调试", "执行 Ping、MTR、端口检测、流量查看。"],
  };
  el("pageTitle").textContent = titles[name][0];
  el("pageDesc").textContent = titles[name][1];
  el("addVpsBtn").classList.toggle("hidden", name !== "vps");
  el("vpsCountryFilterWrap").classList.toggle("hidden", name !== "vps");
  if (name === "nodes" && !options.skipNodeLoad) loadNodes();
  if (name === "records") loadRecords();
  if (name === "connections") loadConnections();
  if (name === "rules") loadRules();
  if (name === "deleted") loadDeleted();
}

async function refreshNodeMode(force = false, refreshActiveNodes = true) {
  const fresh = Date.now() - state.nodeModeRefreshedAt < 15000;
  if (!force && !state.nodeModeDirty && fresh) return;
  if (state.nodeModeRefreshPromise) return state.nodeModeRefreshPromise;
  const revision = state.nodeModeRevision;
  state.nodeModeRefreshPromise = (async () => {
    await refreshOverviewAfterChange();
    try {
      await syncHostKeyTrust();
    } catch (error) {
      console.warn("同步 SSH 指纹信任状态失败", error);
    }
    if (refreshActiveNodes && document.querySelector(".nav-item.active")?.dataset.view === "nodes") {
      await loadNodes(true);
    }
    state.nodeModeRefreshedAt = Date.now();
    if (state.nodeModeRevision === revision) state.nodeModeDirty = false;
  })().finally(() => {
    state.nodeModeRefreshPromise = null;
  });
  return state.nodeModeRefreshPromise;
}

function markNodeModeDirty() {
  state.nodeModeDirty = true;
  state.nodeModeRevision += 1;
}

function openModal(vps) {
  el("modalTitle").textContent = vps ? "编辑 VPS" : "添加 VPS";
  el("vpsModal").dataset.originalAlias = vps ? (vps.alias || vps.id || "") : "";
  el("vpsModal").dataset.hostId = vps?.hostId || "";
  el("vpsAlias").value = vps?.alias || vps?.id || "";
  el("vpsAddress").value = vps?.address || "";
  el("vpsPort").value = vps?.port || 22;
  el("vpsUsername").value = vps?.username || "root";
  el("vpsCountryCode").value = vps?.countryCode && vps.countryCode !== "--" ? vps.countryCode : "";
  el("vpsPassword").value = vps?.password || "";
  setPasswordEyeVisible("vpsPassword", false);
  el("vpsAuthMethod").value = vps?.key_path ? "key" : "password";
  el("vpsDomain").value = vps?.domain || "";
  el("vpsMiddleDomain").value = vps?.middle_domain || "";
  el("vpsKeyPath").value = vps?.key_path || "";
  refreshVpsAuthFields();
  el("vpsModal").classList.remove("hidden");
}

function closeModal() { el("vpsModal").classList.add("hidden"); }

function refreshVpsAuthFields() {
  const method = el("vpsAuthMethod")?.value || "password";
  el("vpsPasswordField")?.classList.toggle("hidden", method !== "password");
  el("vpsKeyPathField")?.classList.toggle("hidden", method !== "key");
}

async function saveVPS() {
  const saveBtn = el("saveVpsBtn");
  const cancelBtn = el("cancelVpsModalBtn");
  const closeBtn = el("closeVpsModalBtn");
  if (saveBtn?.disabled) return;
  const originalAlias = el("vpsModal").dataset.originalAlias || "";
  const alias = el("vpsAlias").value.trim();
  const authMethod = el("vpsAuthMethod").value;
  const nextAddress = el("vpsAddress").value.trim();
  const nextPort = Number(el("vpsPort").value || 22);
  const nextUsername = el("vpsUsername").value.trim();
  const nextPassword = authMethod === "password" ? el("vpsPassword").value : "";
  const nextKeyPath = authMethod === "key" ? el("vpsKeyPath").value.trim() : "";
  const prevVps = originalAlias
    ? (state.overview?.vpsList || []).find((item) => (item.alias || item.id) === originalAlias)
    : null;
  const needRemoteRefresh = !prevVps ||
    String(prevVps.address || "").trim() !== nextAddress ||
    Number(prevVps.port || 22) !== nextPort ||
    String(prevVps.username || "root").trim() !== nextUsername ||
    String(prevVps.key_path || "").trim() !== nextKeyPath ||
    (authMethod === "password" && nextPassword !== "" && nextPassword !== String(prevVps.password || ""));
  try {
    if (saveBtn) {
      saveBtn.disabled = true;
      saveBtn.textContent = "保存中...";
    }
    if (cancelBtn) cancelBtn.disabled = true;
    if (closeBtn) closeBtn.disabled = true;
    await api.SaveVPS({
      id: originalAlias || alias,
      hostId: el("vpsModal").dataset.hostId || "",
      original_alias: originalAlias,
      alias,
      address: nextAddress,
      port: nextPort,
      username: nextUsername,
      password: nextPassword,
      key_path: nextKeyPath,
      domain: el("vpsDomain").value.trim(),
      middle_domain: el("vpsMiddleDomain").value.trim(),
      countryCode: el("vpsCountryCode").value.trim().toUpperCase(),
    });
    closeModal();
    showToast("VPS 已保存");
    await loadOverview();
    if (originalAlias && originalAlias !== alias) clearStatusCacheFor(originalAlias);
    if (needRemoteRefresh) {
      await refreshStatusAfterVpsChange(alias, { syncRemote: !originalAlias });
    }
  } finally {
    if (saveBtn) {
      saveBtn.disabled = false;
      saveBtn.textContent = "保存";
    }
    if (cancelBtn) cancelBtn.disabled = false;
    if (closeBtn) closeBtn.disabled = false;
  }
}

async function deleteVPS(alias, button = null) {
  if (!await appConfirm(`确认删除 ${alias} 吗？`, "删除 VPS")) return;
  if (button) {
    button.disabled = true;
    button.textContent = "删除中...";
  }
  showToast(`正在删除 ${alias}...`);
  try {
    await api.DeleteVPS(alias);
    showToast("VPS 已删除");
    await loadOverview();
    clearStatusCacheFor(alias);
  } finally {
    if (button) {
      button.disabled = false;
      button.textContent = "删除";
    }
  }
}

function showResult(result) {
  showDetail("执行结果", result);
}

async function testTCP() {
  el("tcpResult").textContent = "检测中...";
  el("tcpResult").textContent = JSON.stringify(await api.TestTCP(el("tcpHost").value, Number(el("tcpPort").value)), null, 2);
}

async function testProxyNodes() {
  const input = el("proxyNodes")?.value || "";
  if (!input.trim()) return showToast("请先输入需要检测的节点");
  const concurrency = Math.min(50, Math.max(1, Number(el("proxyConcurrency")?.value || 5)));
  if (el("proxyConcurrency")) el("proxyConcurrency").value = concurrency;
  const runId = ++state.proxyRunId;
  const button = el("proxyBatchBtn");
  const cancelButton = el("cancelProxyBtn");
  const oldButtonText = button?.textContent || "开始检测";
  if (button) {
    button.disabled = true;
    button.textContent = "检测中...";
    button.dataset.runId = String(runId);
  }
  if (cancelButton) cancelButton.classList.remove("hidden");

  const preset = el("proxyTargetPreset")?.value || "https://cp.cloudflare.com/generate_204";
  const customUrl = el("proxyCustomUrl")?.value?.trim() || "";
  const testUrl = preset === "custom" ? (customUrl || "https://cp.cloudflare.com/generate_204") : preset;

  const progressBox = el("proxyProgressBox");
  const progressBar = el("proxyProgressBar");
  const progressText = el("proxyProgressText");
  if (progressBox) progressBox.classList.remove("hidden");
  if (progressBar) progressBar.style.width = "0%";
  if (progressText) progressText.textContent = "进度：0%";

  setText("proxySummaryText", "检测中...");
  setText("proxyRunLocation", "检测位置：等待后端确认");
  el("proxyResultRows").innerHTML = `<tr><td colspan="7" class="muted center">检测中...</td></tr>`;
  const target = document.querySelector('input[name="proxyTarget"]:checked')?.value || "local";

  state.proxyRawItems = [];
  state.proxyLocation = null;

  EventsOff("proxy:item");
  EventsOff("proxy:progress");

  EventsOn("proxy:item", (item) => {
    if (runId !== state.proxyRunId) return;
    state.proxyRawItems.push(item);
    renderProxyResults(state.proxyRawItems, state.proxyLocation);
  });

  EventsOn("proxy:progress", (data) => {
    if (runId !== state.proxyRunId) return;
    const current = Number(data?.index || 0);
    const total = Number(data?.total || 1);
    const percent = Math.min(100, Math.max(0, Math.round((current / total) * 100)));
    if (progressBar) progressBar.style.width = `${percent}%`;
    if (progressText) progressText.textContent = `进度：${current}/${total} (${percent}%)`;
  });

  try {
    const response = await api.TestProxyNodes({ nodes: input, concurrency, target, testUrl });
    if (runId !== state.proxyRunId) return;
    const result = normalizeProxyDetectResponse(response);
    state.proxyRawItems = result.items;
    state.proxyLocation = result.location;
    if (progressBar) progressBar.style.width = "100%";
    if (progressText) progressText.textContent = `进度：${result.items.length}/${result.items.length} (100%)`;
    renderProxyResults(result.items, result.location);
    el("tcpResult").textContent = `检测完成：${result.items.length} 个节点`;
  } catch (error) {
    if (runId !== state.proxyRunId) return;
    const message = frontendErrorMessage(error, "代理检测失败");
    setText("proxySummaryText", "检测失败");
    setText("proxyRunLocation", "检测位置：后端未确认");
    el("proxyResultRows").innerHTML = `<tr><td colspan="7" class="status-fail center">${escapeHtml(message)}</td></tr>`;
    showToast(message);
  } finally {
    EventsOff("proxy:item");
    EventsOff("proxy:progress");
    if (cancelButton) cancelButton.classList.add("hidden");
    if (button?.dataset.runId === String(runId)) {
      button.disabled = false;
      button.textContent = oldButtonText;
      delete button.dataset.runId;
    }
  }
}

async function cancelProxyDetect() {
  try {
    if (typeof backend().CancelProxyDetect === "function") {
      await api.CancelProxyDetect();
    }
    showToast("已请求停止检测");
  } catch (e) {
    console.warn("停止代理检测请求失败:", e);
  }
}

function setProxyFilter(filter) {
  state.proxyFilter = filter;
  document.querySelectorAll("[data-proxy-filter]").forEach((btn) => {
    btn.classList.toggle("active", btn.dataset.proxyFilter === filter);
  });
  renderProxyResults(state.proxyRawItems, state.proxyLocation);
}

function getFilteredProxyItems() {
  const items = Array.isArray(state.proxyRawItems) ? state.proxyRawItems : [];
  if (state.proxyFilter === "ok") {
    return items.filter((item) => item.success);
  }
  if (state.proxyFilter === "fail") {
    return items.filter((item) => !item.success);
  }
  return items;
}

function copyProxyOkNodes() {
  const items = Array.isArray(state.proxyRawItems) ? state.proxyRawItems : [];
  const okItems = items.filter((item) => item.success);
  if (!okItems.length) return showToast("当前没有检测正常的节点");
  const text = okItems.map((item) => item.line || proxyEndpoint(item)).filter(Boolean).join("\n");
  copyText(text, `已复制 ${okItems.length} 个正常节点`);
}

async function exportProxyTxt() {
  const items = getFilteredProxyItems();
  if (!items.length) return showToast("当前没有可导出的结果");
  const content = items.map((item) => {
    const ep = proxyEndpoint(item);
    const tcp = Number.isFinite(item.tcpLatency) && item.tcpLatency >= 0 ? `${item.tcpLatency}ms` : "-";
    const url = Number.isFinite(item.urlLatency) && item.urlLatency >= 0 ? `${item.urlLatency}ms` : "-";
    const status = item.success ? "正常" : "失败";
    const exitIp = item.detectExitIp ? ` 出口IP:${item.detectExitIp}` : "";
    return `${ep}\t协议:${item.protocol || "-"}\tTCP:${tcp}\tURL:${url}\t状态:${status}\t国家:${item.country || "-"}\t运营商:${item.isp || "-"}${exitIp}\t说明:${item.message || "-"}`;
  }).join("\n");
  const timeStr = new Date().toISOString().slice(0, 10);
  try {
    const path = await api.SaveTextFile(`proxy-detect-${timeStr}.txt`, content);
    showToast(`已导出 TXT：${path}`);
  } catch (e) {
    if (!String(e).includes("取消")) showToast(`导出失败：${e?.message || e}`);
  }
}

async function exportProxyExcel() {
  const items = getFilteredProxyItems();
  if (!items.length) return showToast("当前没有可导出的结果");
  const header = ["节点", "协议", "TCP延迟(ms)", "URL延迟(ms)", "检测状态", "国家代码", "运营商", "真实出口IP", "说明信息"];
  const rows = items.map((item) => {
    const tcp = Number.isFinite(item.tcpLatency) && item.tcpLatency >= 0 ? item.tcpLatency : "";
    const url = Number.isFinite(item.urlLatency) && item.urlLatency >= 0 ? item.urlLatency : "";
    const status = item.success ? "正常" : "失败";
    return [
      proxyEndpoint(item),
      item.protocol || "",
      tcp,
      url,
      status,
      item.country || "",
      item.isp || "",
      item.detectExitIp || "",
      item.message || "",
    ];
  });
  const csvContent = "\uFEFF" + [header.join(","), ...rows.map(r => r.map(c => `"${String(c).replace(/"/g, '""')}"`).join(","))].join("\r\n");
  const timeStr = new Date().toISOString().slice(0, 10);
  try {
    const path = await api.SaveTextFile(`proxy-detect-${timeStr}.csv`, csvContent);
    showToast(`已导出 Excel/CSV 报表：${path}`);
  } catch (e) {
    if (!String(e).includes("取消")) showToast(`导出失败：${e?.message || e}`);
  }
}

function normalizeProxyDetectResponse(response) {
  const payload = response && typeof response === "object" && !Array.isArray(response) ? response : {};
  const items = Array.isArray(response)
    ? response
    : (Array.isArray(payload.results) ? payload.results : (Array.isArray(payload.items) ? payload.items : []));
  const first = items[0] && typeof items[0] === "object" ? items[0] : {};
  const responseLocation = payload.location ?? payload.detect_location ?? payload.detectLocation
    ?? first.detect_location ?? first.detectLocation;
  const target = payload.target ?? payload.detect_target ?? payload.detectTarget
    ?? responseLocation?.target ?? responseLocation?.alias
    ?? first.detect_target ?? first.detectTarget;
  const exitIP = payload.exit_ip ?? payload.exitIP ?? payload.detect_exit_ip ?? payload.detectExitIp ?? payload.detectExitIP
    ?? responseLocation?.exit_ip ?? responseLocation?.exitIP
    ?? first.exit_ip ?? first.exitIP ?? first.detect_exit_ip ?? first.detectExitIp ?? first.detectExitIP;
  return { items, location: { target, location: responseLocation, exitIP } };
}

function proxyLocationText(meta) {
  if (!meta || (!meta.target && !meta.location && !meta.exitIP)) return "检测位置：后端未返回";
  const target = String(meta.target || "").trim();
  const location = typeof meta.location === "object" && meta.location
    ? String(meta.location.label || meta.location.alias || meta.location.name || meta.location.host || "").trim()
    : String(meta.location || "").trim();
  const exitIP = String(meta.exitIP || "").trim();
  const parts = [];
  const normalizedTarget = target.toLowerCase() === "local" ? "本地" : target;
  if (location && target && location.toLowerCase().includes(target.toLowerCase())) {
    parts.push(location);
  } else {
    if (normalizedTarget) parts.push(normalizedTarget);
    if (location && location !== target && !(normalizedTarget === "本地" && /^(本机|本地)$/.test(location))) parts.push(location);
  }
  if (exitIP) parts.push(`出口 IP ${exitIP}`);
  return parts.length ? `检测位置：${parts.join(" · ")}` : "检测位置：后端未返回";
}

function proxyEndpoint(item) {
  const host = String(item?.host || "").trim();
  const port = Number(item?.port);
  if (!host || !Number.isInteger(port) || port < 1 || port > 65535) return "未解析";
  return `${host.includes(":") && !host.startsWith("[") ? `[${host}]` : host}:${port}`;
}

function renderProxyResults(results, location = null) {
  state.proxyRawItems = Array.isArray(results) ? results : [];
  if (location) state.proxyLocation = location;
  const allCount = state.proxyRawItems.length;
  const okCount = state.proxyRawItems.filter((item) => item.success).length;
  const failCount = allCount - okCount;
  setText("proxyFilterAll", `全部 (${allCount})`);
  setText("proxyFilterOk", `仅正常 (${okCount})`);
  setText("proxyFilterFail", `仅失败 (${failCount})`);

  if (!state.proxyRawItems.length) {
    setText("proxyRunLocation", state.proxyLocation ? proxyLocationText(state.proxyLocation) : "检测位置：未开始");
    el("proxyResultRows").innerHTML = `<tr><td colspan="7" class="muted center">暂无结果</td></tr>`;
    setText("proxySummaryText", "未开始");
    return;
  }

  setText("proxyRunLocation", proxyLocationText(state.proxyLocation));
  const filtered = getFilteredProxyItems();
  if (!filtered.length) {
    el("proxyResultRows").innerHTML = `<tr><td colspan="7" class="muted center">当前筛选条件下无结果</td></tr>`;
    setText("proxySummaryText", `完成：正常 ${okCount} 个，失败 ${failCount} 个`);
    return;
  }

  const rows = filtered.map((item) => {
    const ok = Boolean(item.success);
    const tcpLatency = Number.isFinite(item.tcpLatency) ? item.tcpLatency : item.latency;
    const urlLatency = Number.isFinite(item.urlLatency) ? item.urlLatency : -1;
    const verified = ok && urlLatency >= 0;
    const endpointOnly = !ok && Number.isFinite(tcpLatency) && tcpLatency >= 0 && String(item.message || "").includes("端口可达");
    const endpoint = proxyEndpoint(item);
    const exitIpTag = item.detectExitIp ? `<span class="badge" title="出口IP: ${escapeHtml(item.detectExitIp)}">${escapeHtml(item.detectExitIp)}</span> ` : "";
    return `<tr>
      <td class="node-cell" title="${escapeHtml(endpoint)}">${escapeHtml(endpoint)}</td>
      <td>${Number.isFinite(tcpLatency) && tcpLatency >= 0 ? `${escapeHtml(tcpLatency)} ms` : "-"}</td>
      <td>${urlLatency >= 0 ? `${escapeHtml(urlLatency)} ms` : "-"}</td>
      <td class="${ok ? "status-ok" : "status-fail"}">${ok ? (verified ? "代理正常" : "端点可达") : (endpointOnly ? "端点可达" : "失败")}</td>
      <td>${escapeHtml(item.country || "-")}</td>
      <td class="muted" title="${escapeHtml(item.isp || "-")}">${escapeHtml(item.isp || "-")}</td>
      <td class="muted" title="${escapeHtml(item.message || "-")}">${exitIpTag}${escapeHtml(item.message || "-")}</td>
    </tr>`;
  }).join("");
  el("proxyResultRows").innerHTML = rows;
  setText("proxySummaryText", `完成：正常 ${okCount} 个，失败 ${failCount} 个`);
}

async function deploySingbox(alias, button = null) {
  if (!await appConfirm(`确认部署 ${alias} 吗？\n服务器将直接从 Git 仓库高速拉取 fysingbox (1.14.8-fysingbox-1.9.0) 内核并校验 SHA256（不走本机上传，完整保留原有节点配置）。`, "部署 fysingbox 内核")) return;
  if (button) {
    button.disabled = true;
    button.textContent = "部署中...";
  }
  showLogDetail("部署中", `正在准备部署 ${alias} (fysingbox 1.14.8-fysingbox-1.9.0)...`, "log.txt", false);
  setDetailProgress(5, "准备建立 SSH 连接...");
  setText("detailProgressResult", "由服务器直接从 Git 仓库高速拉取（SHA256 强校验，无需本地上传）");
  EventsOff?.("deploy:progress");
  EventsOn?.("deploy:progress", (ev) => {
    if (!ev || ev.alias !== alias) return;
    setDetailProgress(ev.percent ?? 10, ev.stage || "正在部署...");
    if (ev.log) {
      state.detailLogContent = String(ev.log);
      if (el("detailContent")) el("detailContent").textContent = state.detailLogContent;
    }
  });
  try {
    const result = await api.DeploySingbox(alias);
    if (result.success) {
      setDetailProgress(100, "部署完成");
      closeDetail();
      showToast(result.message || "部署成功");
      await refreshStatusAfterVpsChange(alias);
      return;
    }
    const log = [
      `VPS: ${alias}`,
      `结果: 部署失败`,
      `退出码: ${result.exitCode ?? ""}`,
      `消息: ${result.message || ""}`,
      "",
      "STDOUT:",
      result.stdout || "",
      "",
      "STDERR:",
      result.stderr || "",
    ].join("\n");
    showLogDetail("部署失败", log, `deploy-${alias}-${new Date().toISOString().replace(/[:.]/g, "-")}.txt`);
  } finally {
    EventsOff?.("deploy:progress");
    if (button) {
      button.disabled = false;
      button.textContent = "部署";
    }
  }
}

async function controlSingbox(alias, action, button = null) {
  const actionLabel = action === "restart" ? "重启" : action;
  if (!await appConfirm(`确认对 ${alias} 执行 ${actionLabel} 吗？`, "sing-box 操作")) return;
  if (button) {
    button.disabled = true;
    button.textContent = `${actionLabel}中...`;
  }
  showToast(`正在向【${alias}】发送${actionLabel}指令 (SSH)...`);
  try {
    const result = await api.ControlSingbox(alias, action);
    showResult(result);
    if (result.success) await refreshStatusAfterVpsChange(alias);
  } finally {
    if (button) {
      button.disabled = false;
      button.textContent = actionLabel;
    }
  }
}

let trafficAutoTimer = 0;
let singboxLogAutoTimer = 0;
let singboxLogRawText = "";

async function pollVPSRecoveryAfterReboot(alias) {
  const maxAttempts = 36;
  for (let i = 0; i < maxAttempts; i += 1) {
    await new Promise((resolve) => window.setTimeout(resolve, 5000));
    try {
      const runtimeState = await api.RefreshVPSState(alias, false);
      if (runtimeState && runtimeState.status && runtimeState.status !== "ssh_failed") {
        await refreshStatusAfterVpsChange(alias);
        showToast(`VPS【${alias}】已重启恢复上线（状态：${runtimeState.status}）`);
        return;
      }
    } catch {}
  }
}

async function rebootVps(alias, button = null) {
  if (!await appConfirm(`确认重启 VPS ${alias} 吗？\n服务器将断开连接，重启后软件会自动监测其恢复上线。`, "重启 VPS")) return;
  if (button) {
    button.disabled = true;
    button.textContent = "重启中...";
  }
  showToast(`正在向【${alias}】发送重启服务器指令...`);
  try {
    const result = await api.RebootVPS(alias);
    showResult(result);
    if (result.success) {
      pollVPSRecoveryAfterReboot(alias).catch(() => {});
    }
  } finally {
    if (button) {
      button.disabled = false;
      button.textContent = "重启VPS";
    }
  }
}

async function syncAllJson(alias, button = null) {
  if (!await appConfirm(`确认从 ${alias} 拉取服务器 all.json 并同步到本地吗？\n同步前会自动为本地现有配置生成一份备份快照，可随时还原。`, "同步配置")) return;
  if (button) {
    button.disabled = true;
    button.textContent = "同步中...";
  }
  showToast(`正在从【${alias}】同步 all.json (SSH)...`);
  try {
    const result = await api.SyncAllJSON(alias);
    showResult(result);
    if (result.success) await refreshStatusAfterVpsChange(alias);
  } finally {
    if (button) {
      button.disabled = false;
      button.textContent = "同步配置";
    }
  }
}

async function trafficRank(alias) {
  state.trafficAlias = alias;
  state.trafficLimit = 10;
  state.trafficMode = "realtime";
  state.trafficData = null;
  if (el("trafficAutoRefresh")) el("trafficAutoRefresh").checked = false;
  if (trafficAutoTimer) { window.clearInterval(trafficAutoTimer); trafficAutoTimer = 0; }
  setText("trafficTitle", `${alias} 流量排行`);
  document.querySelectorAll(".segment").forEach((btn) => btn.classList.toggle("active", btn.dataset.limit === "10"));
  setTrafficMode("realtime", false);
  el("trafficModal").classList.remove("hidden");
  await refreshTrafficRank();
}

function closeTrafficModal() {
  state.trafficRequest += 1;
  if (trafficAutoTimer) { window.clearInterval(trafficAutoTimer); trafficAutoTimer = 0; }
  if (el("trafficAutoRefresh")) el("trafficAutoRefresh").checked = false;
  el("trafficModal").classList.add("hidden");
}

async function initTrafficCounterForModal() {
  const alias = state.trafficAlias;
  if (!alias) return;
  const btn = el("initTrafficCounterBtn");
  if (btn) { btn.disabled = true; btn.textContent = "初始化中..."; }
  try {
    const res = await api.InitTrafficCounter(alias);
    showToast(res?.message || (res?.success ? "已启用总流量统计" : "启用失败"));
    if (res?.success) {
      setTrafficMode("total", false);
      await refreshTrafficRank();
    }
  } catch (err) {
    showToast(`启用总流量统计失败：${err?.message || err}`);
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = "启用总流量统计"; }
  }
}

function formatTrafficBytes(value) {
  let size = Number(value || 0);
  const units = ["B", "KB", "MB", "GB", "TB"];
  let index = 0;
  while (size >= 1024 && index < units.length - 1) {
    size /= 1024;
    index += 1;
  }
  const fixed = size >= 10 || index === 0 ? 0 : 1;
  return `${size.toFixed(fixed)} ${units[index]}`;
}

function setTrafficMode(mode, render = true) {
  state.trafficMode = mode === "total" ? "total" : "realtime";
  document.querySelectorAll("#trafficModal .traffic-tabs .debug-tab").forEach((btn, index) => {
    btn.classList.toggle("active", state.trafficMode === (index === 1 ? "total" : "realtime"));
  });
  if (render) renderTrafficRows();
}

function renderTrafficRows() {
  const data = state.trafficData || {};
  const isTotal = state.trafficMode === "total";
  const rows = (isTotal ? data.total : data.realtime) || [];
  const limited = rows.slice(0, state.trafficLimit);
  const headers = isTotal
    ? ["排名", "端口", "节点名", "节点组", "协议", "下行总量", "上行总量", "合计", "连接数"]
    : ["排名", "端口", "节点名", "节点组", "协议", "实时下行", "实时上行", "合计", "连接数"];
  const thead = el("trafficHead");
  if (thead) thead.innerHTML = `<tr>${headers.map((item) => `<th>${item}</th>`).join("")}</tr>`;
  if (isTotal && data.total_available === false) {
    el("trafficRows").innerHTML = `<tr><td colspan="9" class="muted center">${escapeHtml(data.total_message || "端口总流量不可用")}</td></tr>`;
    return;
  }
  const body = limited.map((item, index) => {
    const rx = isTotal ? formatTrafficBytes(item.rx_total_bytes) : `${formatTrafficBytes(item.rx_bytes_per_second)}/s`;
    const tx = isTotal ? formatTrafficBytes(item.tx_total_bytes) : `${formatTrafficBytes(item.tx_bytes_per_second)}/s`;
    const total = isTotal ? formatTrafficBytes(item.total_bytes) : `${formatTrafficBytes(item.bytes_per_second)}/s`;
    return `<tr><td>${index + 1}</td><td class="code">${escapeHtml(item.port || "")}</td><td>${escapeHtml(item.node_name || "")}</td><td>${escapeHtml(item.group_name || "")}</td><td>${escapeHtml(item.protocol || "")}</td><td class="code">${rx}</td><td class="code">${tx}</td><td class="code">${total}</td><td class="code">${escapeHtml(item.connection_count || 0)}</td></tr>`;
  }).join("");
  el("trafficRows").innerHTML = body || `<tr><td colspan="9" class="muted center">暂无可显示数据</td></tr>`;
}

async function refreshTrafficRank() {
  const alias = state.trafficAlias;
  if (!alias) return;
  const request = ++state.trafficRequest;
  const button = el("refreshTrafficBtn");
  if (button) button.disabled = true;
  state.trafficData = null;
  setText("trafficStatus", "采集中...");
  el("trafficRows").innerHTML = `<tr><td colspan="9" class="muted center">采集中...</td></tr>`;
  try {
    const result = await api.GetTrafficRank(alias);
    if (request !== state.trafficRequest || alias !== state.trafficAlias) return;
    if (!result.success) {
      setText("trafficStatus", result.message || "获取失败");
      el("trafficRows").innerHTML = `<tr><td colspan="9" class="status-fail center">${escapeHtml(result.message || "获取失败")}</td></tr>`;
      return;
    }
    try {
      state.trafficData = JSON.parse(result.stdout || "{}");
    } catch {
      setText("trafficStatus", "流量数据解析失败");
      el("trafficRows").innerHTML = `<tr><td colspan="9" class="status-fail center">流量数据解析失败</td></tr>`;
      return;
    }
    renderTrafficRows();
    setText("trafficStatus", `采样完成，显示 Top${state.trafficLimit}`);
  } catch (error) {
    if (request !== state.trafficRequest || alias !== state.trafficAlias) return;
    const message = error?.message || String(error || "获取失败");
    setText("trafficStatus", message);
    el("trafficRows").innerHTML = `<tr><td colspan="9" class="status-fail center">${escapeHtml(message)}</td></tr>`;
  } finally {
    if (button && request === state.trafficRequest) button.disabled = false;
  }
}

function openNodes(alias) {
  el("nodeAliasText").value = alias || "";
  el("nodeAliasFilter").value = "";
  setView("nodes");
}

let portLimitAutoTimer = 0;
const PORT_LIMIT_AUTO_REFRESH_MS = 1000;
const portLimitState = {
  alias: "",
  requestId: 0,
  busy: false,
  polling: false,
  tab: "ports",
  editingPort: 0,
  drawerTouched: false,
  status: null,
  diagnostics: null,
};

function plFormatRate(bps, unit = "Mbps", showDual = false) {
  const num = Number(bps || 0);
  if (!num) return "不限速";
  const mbps = num / 125000;
  const mb = num / 1000000;
  if (showDual) {
    return unit === "MB/s"
      ? `${mb.toFixed(2)} MB/s (${mbps.toFixed(1)} Mbps)`
      : `${mbps.toFixed(1)} Mbps (${mb.toFixed(2)} MB/s)`;
  }
  if (unit === "MB/s") {
    if (num >= 1000000) return `${mb.toFixed(2)} MB/s`;
    if (num >= 1000) return `${(num / 1000).toFixed(1)} KB/s`;
    return `${num} B/s`;
  }
  if (mbps >= 1000) return `${(mbps / 1000).toFixed(2)} Gbps`;
  if (mbps >= 1) return `${mbps.toFixed(1)} Mbps`;
  if (num * 8 >= 1000) return `${((num * 8) / 1000).toFixed(1)} Kbps`;
  return `${num * 8} bps`;
}

function plFormatLiveRate(bps, unit = "Mbps") {
  const num = Number(bps || 0);
  if (!num) return unit === "MB/s" ? "0 B/s" : "0 bps";
  return plFormatRate(num, unit, false);
}

function plFormatUptime(sec) {
  const total = Math.max(0, Number(sec || 0));
  const d = Math.floor(total / 86400);
  const h = Math.floor((total % 86400) / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  if (d > 0) return `${d}天 ${h}小时`;
  if (h > 0) return `${h}小时 ${m}分`;
  if (m > 0) return `${m}分 ${s}秒`;
  return `${s}秒`;
}

function plShowFeedback(message, isError = false) {
  const box = el("plActionFeedback");
  if (!box) return;
  if (!message) {
    box.classList.add("hidden");
    box.textContent = "";
    return;
  }
  box.textContent = message;
  box.classList.toggle("error", Boolean(isError));
  box.classList.remove("hidden");
}

function plSetHeaderStatus(text, tone = "idle") {
  const pill = el("plLiveStatusPill");
  if (!pill) return;
  pill.textContent = text;
  pill.classList.remove("paused", "idle", "danger");
  if (tone === "paused") pill.classList.add("paused");
  else if (tone === "idle") pill.classList.add("idle");
  else if (tone === "danger") pill.classList.add("danger");
}

function plUpdateInstallSteps(phase) {
  const wrap = el("plInstallSteps");
  if (!wrap) return;
  const s1 = wrap.querySelector('[data-step="1"]');
  const s2 = wrap.querySelector('[data-step="2"]');
  const s3 = wrap.querySelector('[data-step="3"]');
  [s1, s2, s3].forEach((node) => node?.classList.remove("active", "done"));
  const s1Text = s1?.querySelector("span");
  const s2Text = s2?.querySelector("span");
  if (phase === "installing") {
    s1?.classList.add("done");
    s2?.classList.add("active");
    if (s1Text) s1Text.textContent = "环境检测完成";
    if (s2Text) s2Text.textContent = "正在自动安装服务...";
  } else if (phase === "stopped") {
    s1?.classList.add("done");
    s2?.classList.add("active");
    if (s1Text) s1Text.textContent = "已检测到安装组件";
    if (s2Text) s2Text.textContent = "启动后台限速服务";
  } else if (phase === "error") {
    s1?.classList.add("active");
    if (s1Text) s1Text.textContent = "环境检测异常";
    if (s2Text) s2Text.textContent = "一键安装服务（默认不限速）";
  } else {
    s1?.classList.add("done");
    s2?.classList.add("active");
    if (s1Text) s1Text.textContent = "环境检测完成";
    if (s2Text) s2Text.textContent = "一键安装服务（默认不限速）";
  }
}

function plSwitchView(mode) {
  el("plLoadingView")?.classList.toggle("hidden", mode !== "loading");
  el("plInstallView")?.classList.toggle("hidden", mode !== "install");
  el("plManageView")?.classList.toggle("hidden", mode !== "manage");
  el("plHeadTools")?.classList.toggle("hidden", mode !== "manage");
  if (mode !== "manage") {
    setText("plMetaSummary", "");
  }
}

function plSetTab(tab) {
  portLimitState.tab = tab;
  document.querySelectorAll("#plTabs .debug-tab").forEach((btn) => {
    btn.classList.toggle("active", btn.dataset.plTab === tab);
  });
  el("plTabPorts")?.classList.toggle("hidden", tab !== "ports");
  el("plTabSettings")?.classList.toggle("hidden", tab !== "settings");
  el("plTabDiagnostics")?.classList.toggle("hidden", tab !== "diagnostics");
  if (tab === "diagnostics" && !portLimitState.diagnostics && portLimitState.status) {
    loadPortLimitDiagnostics();
  }
}

function stopPortLimitAutoRefresh(resetCheckbox = true) {
  if (portLimitAutoTimer) {
    window.clearTimeout(portLimitAutoTimer);
    portLimitAutoTimer = 0;
  }
  if (resetCheckbox && el("plAutoRefresh")) el("plAutoRefresh").checked = false;
}

function isPortLimitModalActivelyVisible() {
  const modal = el("portLimitModal");
  if (!modal || modal.classList.contains("hidden") || !portLimitState.alias) return false;
  if (document.hidden || hostWindow.document?.hidden) return false;
  if (window.frameElement && typeof window.frameElement.closest === "function" && window.frameElement.closest(".hidden")) {
    return false;
  }
  return true;
}

function schedulePortLimitAutoRefresh(delayMs = PORT_LIMIT_AUTO_REFRESH_MS) {
  if (portLimitAutoTimer) {
    window.clearTimeout(portLimitAutoTimer);
    portLimitAutoTimer = 0;
  }
  if (!el("plAutoRefresh")?.checked) return;
  if (el("portLimitModal")?.classList.contains("hidden") || !portLimitState.alias) return;
  portLimitAutoTimer = window.setTimeout(async () => {
    portLimitAutoTimer = 0;
    if (!el("plAutoRefresh")?.checked || el("portLimitModal")?.classList.contains("hidden") || !portLimitState.alias) {
      return;
    }
    if (isPortLimitModalActivelyVisible() && portLimitState.status && !portLimitState.busy && !portLimitState.polling && !portLimitState.editingPort) {
      await refreshPortLimitState(true).catch(() => {});
    }
    schedulePortLimitAutoRefresh(PORT_LIMIT_AUTO_REFRESH_MS);
  }, delayMs);
}

function closePortLimitModal() {
  stopPortLimitAutoRefresh(true);
  portLimitState.requestId += 1;
  portLimitState.alias = "";
  portLimitState.polling = false;
  portLimitState.editingPort = 0;
  portLimitState.drawerTouched = false;
  portLimitState.status = null;
  portLimitState.diagnostics = null;
  el("portLimitModal")?.classList.add("hidden");
}

function openPortLimit(alias) {
  stopPortLimitAutoRefresh(false);
  if (el("plAutoRefresh")) el("plAutoRefresh").checked = true;
  if (el("plSortByTraffic")) el("plSortByTraffic").checked = true;
  portLimitState.alias = alias;
  portLimitState.requestId += 1;
  portLimitState.polling = false;
  portLimitState.editingPort = 0;
  portLimitState.drawerTouched = false;
  portLimitState.status = null;
  portLimitState.diagnostics = null;
  portLimitState.tab = "ports";
  el("plCustomRuleDrawer")?.removeAttribute("open");
  setText("plModalTitle", `PortLimit 端口限速 · ${alias}`);
  plSetHeaderStatus("检测中...", "idle");
  plShowFeedback("");
  el("plInstallLogWrap")?.classList.add("hidden");
  setText("plInstallLog", "");
  setText("plInstallStatusMsg", "");
  setText("plLoadingText", `正在连接 ${alias} 检测 PortLimit 状态...`);
  plSwitchView("loading");
  plSetTab("ports");
  el("portLimitModal")?.classList.remove("hidden");
  // 不阻塞 openPortLimit 返回，确保从 Shell 模式唤起时加载期间也能随时点击关闭遮罩。
  void refreshPortLimitState(false);
}

async function refreshPortLimitState(silent = false) {
  const alias = portLimitState.alias;
  if (!alias) return;
  if (silent && (portLimitState.busy || portLimitState.polling)) return;
  const reqId = ++portLimitState.requestId;
  portLimitState.polling = true;
  if (!silent && !portLimitState.status) {
    plSwitchView("loading");
    setText("plLoadingText", `正在获取 ${alias} 的 PortLimit 状态...`);
  }
  try {
    const res = await api.GetPortLimitState(alias);
    if (reqId !== portLimitState.requestId || alias !== portLimitState.alias) return;
    if (silent && portLimitState.status && (res?.state !== "running" || !res?.status)) {
      return;
    }
    applyPortLimitStateResult(res, silent);
  } catch (err) {
    if (reqId !== portLimitState.requestId || alias !== portLimitState.alias) return;
    if (silent && portLimitState.status) return;
    const msg = frontendErrorMessage(err, "获取 PortLimit 状态失败");
    plSetHeaderStatus("连接失败", "danger");
    plUpdateInstallSteps("error");
    plSwitchView("install");
    setText("plInstallHeading", `无法获取 ${alias} 的 PortLimit 状态`);
    setText("plInstallDesc", msg);
    el("plInstallBtn")?.classList.remove("hidden");
    el("plStartServiceBtn")?.classList.add("hidden");
    setText("plInstallStatusMsg", msg);
  } finally {
    portLimitState.polling = false;
  }
}

function applyPortLimitStateResult(res, silent = false) {
  if (res?.state === "running" && res.status) {
    portLimitState.status = res.status;
    plSwitchView("manage");
    renderPortLimitPanel(res.status, silent);
    if (!portLimitAutoTimer && el("plAutoRefresh")?.checked) {
      schedulePortLimitAutoRefresh(PORT_LIMIT_AUTO_REFRESH_MS);
    }
    return;
  }
  portLimitState.status = null;
  plSwitchView("install");
  const installBtn = el("plInstallBtn");
  const startBtn = el("plStartServiceBtn");
  const descEl = el("plInstallDesc");
  if (res?.state === "stopped" || res?.installed) {
    plSetHeaderStatus("服务未运行", "paused");
    plUpdateInstallSteps("stopped");
    setText("plInstallHeading", "PortLimit 已安装，但后台服务未运行");
    if (descEl) descEl.textContent = "可直接启动 systemd 后台服务（portlimit.service），或点击重新安装以修复配置与内核钩子。";
    if (installBtn) {
      installBtn.textContent = "重新安装";
      installBtn.classList.remove("hidden");
    }
    startBtn?.classList.remove("hidden");
  } else if (res?.state === "error") {
    plSetHeaderStatus("检测异常", "danger");
    plUpdateInstallSteps("error");
    setText("plInstallHeading", "PortLimit 检测异常");
    if (descEl) descEl.textContent = res.message || "检测失败，请确认 VPS 网络连通或点击一键安装。";
    if (installBtn) {
      installBtn.textContent = "一键自动安装";
      installBtn.classList.remove("hidden");
    }
    startBtn?.classList.add("hidden");
  } else {
    plSetHeaderStatus("未安装", "idle");
    plUpdateInstallSteps("ready_to_install");
    setText("plInstallHeading", "当前 VPS 尚未安装 PortLimit 端口限速");
    if (descEl) {
      descEl.innerHTML = "PortLimit 是基于 Linux eBPF (TC EDT) / nftables 的低开销内核级单端口限速工具。安装完成后默认处于<strong>全端口不限速</strong>安全状态，仅在您填写限速值后才开始限速，全程无需登录 VPS。";
    }
    if (installBtn) {
      installBtn.textContent = "一键自动安装";
      installBtn.classList.remove("hidden");
    }
    startBtn?.classList.add("hidden");
  }
  setText("plInstallStatusMsg", res?.message || "");
  if (res?.output) {
    setText("plInstallLog", res.output);
    el("plInstallLogWrap")?.classList.remove("hidden");
  }
}

async function installPortLimitFromModal() {
  const alias = portLimitState.alias;
  if (!alias || portLimitState.busy) return;
  portLimitState.busy = true;
  const installBtn = el("plInstallBtn");
  const startBtn = el("plStartServiceBtn");
  const recheckBtn = el("plRecheckBtn");
  if (installBtn) { installBtn.disabled = true; installBtn.textContent = "正在自动安装..."; }
  if (startBtn) startBtn.disabled = true;
  if (recheckBtn) recheckBtn.disabled = true;
  plSetHeaderStatus("正在安装...", "paused");
  plUpdateInstallSteps("installing");
  setText("plInstallStatusMsg", "正在远程下载并部署 PortLimit 服务（默认全端口不限速，预计 5~20 秒）...");
  try {
    const res = await api.InstallPortLimit(alias);
    if (alias !== portLimitState.alias) return;
    if (res?.output) {
      setText("plInstallLog", res.output);
      el("plInstallLogWrap")?.classList.remove("hidden");
    }
    if (res?.state === "running" && res.status) {
      portLimitState.status = res.status;
      plSwitchView("manage");
      renderPortLimitPanel(res.status);
      plShowFeedback("✓ 安装完成！当前默认不限速（覆盖 10000-60000 端口），在上方填写限速多少 M 并点击“开始限速”即可生效。", false);
      el("plQuickRateInput")?.focus();
    } else {
      applyPortLimitStateResult(res);
    }
  } catch (err) {
    if (alias !== portLimitState.alias) return;
    const msg = frontendErrorMessage(err, "自动安装失败");
    plSetHeaderStatus("安装失败", "danger");
    plUpdateInstallSteps("error");
    setText("plInstallStatusMsg", msg);
  } finally {
    portLimitState.busy = false;
    if (installBtn) {
      installBtn.disabled = false;
      installBtn.textContent = "一键自动安装";
    }
    if (startBtn) startBtn.disabled = false;
    if (recheckBtn) recheckBtn.disabled = false;
  }
}

async function startPortLimitServiceFromModal() {
  const alias = portLimitState.alias;
  if (!alias || portLimitState.busy) return;
  portLimitState.busy = true;
  const btn = el("plStartServiceBtn");
  if (btn) { btn.disabled = true; btn.textContent = "启动中..."; }
  setText("plInstallStatusMsg", "正在启动 portlimit.service ...");
  try {
    const res = await api.StartPortLimitService(alias);
    if (alias !== portLimitState.alias) return;
    applyPortLimitStateResult(res);
    if (res?.state === "running") {
      plShowFeedback("PortLimit 后台服务已启动", false);
    }
  } catch (err) {
    setText("plInstallStatusMsg", frontendErrorMessage(err, "启动服务失败"));
  } finally {
    portLimitState.busy = false;
    if (btn) { btn.disabled = false; btn.textContent = "启动后台服务"; }
  }
}

const PORT_LIMIT_MIN_RECOMMENDED_VERSION = "1.0.7";

function plCompareSemver(left = "", right = "") {
  const parse = (raw) => String(raw || "")
    .trim()
    .replace(/^v/i, "")
    .split(/[.+-]/)
    .slice(0, 3)
    .map((part) => Number.parseInt(part, 10) || 0);
  const a = parse(left);
  const b = parse(right);
  for (let i = 0; i < 3; i += 1) {
    const av = a[i] || 0;
    const bv = b[i] || 0;
    if (av !== bv) return av < bv ? -1 : 1;
  }
  return 0;
}

async function upgradePortLimitFromModal() {
  const alias = portLimitState.alias;
  if (!alias || portLimitState.busy) return;
  const oldVersion = String(portLimitState.status?.version || "").trim();
  portLimitState.busy = true;
  const btn = el("plUpgradeBtn");
  if (btn) {
    btn.disabled = true;
    btn.textContent = "升级中...";
  }
  plShowFeedback("正在从 GitHub 拉取最新 PortLimit 并无损升级（原有端口范围、限速规则与白名单均完整保留）...", false);
  try {
    const res = await api.UpgradePortLimit(alias);
    if (alias !== portLimitState.alias) return;
    if (res?.state === "running" && res.status) {
      portLimitState.status = res.status;
      portLimitState.diagnostics = null;
      plSwitchView("manage");
      renderPortLimitPanel(res.status);
      if (!portLimitAutoTimer && el("plAutoRefresh")?.checked) {
        schedulePortLimitAutoRefresh(PORT_LIMIT_AUTO_REFRESH_MS);
      }
      if (portLimitState.tab === "diagnostics") {
        void loadPortLimitDiagnostics();
      }
      const newVersion = String(res.status.version || "").trim();
      if (oldVersion && newVersion && oldVersion !== newVersion) {
        plShowFeedback(`升级完成：已从 v${oldVersion} 无损升级至 v${newVersion}（原有规则已全部保留）`, false);
      } else if (newVersion) {
        plShowFeedback(`已更新至最新 PortLimit v${newVersion} 并重启生效（原有规则已全部保留）`, false);
      } else {
        plShowFeedback(res.message || "PortLimit 升级成功", false);
      }
      return;
    }
    plShowFeedback(res?.message || "升级 PortLimit 失败", true);
    if (res && !portLimitState.status) {
      applyPortLimitStateResult(res);
    }
  } catch (err) {
    if (alias !== portLimitState.alias) return;
    plShowFeedback(frontendErrorMessage(err, "升级 PortLimit 失败"), true);
  } finally {
    portLimitState.busy = false;
    if (btn) {
      btn.disabled = false;
      const curVer = String(portLimitState.status?.version || "").trim();
      const outdated = Boolean(curVer) && plCompareSemver(curVer, PORT_LIMIT_MIN_RECOMMENDED_VERSION) < 0;
      btn.className = outdated ? "btn small primary" : "btn small outline";
      btn.textContent = "升级";
    }
  }
}

async function uninstallPortLimitFromModal() {
  const alias = portLimitState.alias;
  if (!alias || portLimitState.busy) return;
  const confirmed = await showConfirmModal(
    `确定从 VPS “${alias}” 彻底卸载 PortLimit 并清理所有内核限速规则与开机自启吗？`,
    { title: "卸载 PortLimit", okText: "确认卸载", okClass: "danger" },
  );
  if (!confirmed) return;
  stopPortLimitAutoRefresh();
  portLimitState.busy = true;
  const btn = el("plUninstallBtn");
  if (btn) { btn.disabled = true; btn.textContent = "卸载中..."; }
  try {
    const res = await api.UninstallPortLimit(alias);
    if (alias !== portLimitState.alias) return;
    if (!res?.success) {
      plShowFeedback(res?.message || res?.stderr || "卸载失败", true);
      return;
    }
    portLimitState.status = null;
    portLimitState.diagnostics = null;
    portLimitState.editingPort = 0;
    applyPortLimitStateResult({
      success: true,
      alias,
      state: "not_installed",
      installed: false,
      message: res.message || "PortLimit 已彻底卸载",
      output: [res.stdout, res.stderr].filter(Boolean).join("\n").trim(),
    });
  } catch (err) {
    plShowFeedback(frontendErrorMessage(err, "卸载失败"), true);
  } finally {
    portLimitState.busy = false;
    if (btn) { btn.disabled = false; btn.textContent = "卸载"; }
  }
}

function renderPortLimitPanel(st, isSilentPoll = false) {
  if (!st || !st.config) return;
  const cfg = st.config;
  const unit = cfg.display_unit || "Mbps";
  const enabled = Boolean(cfg.enabled);
  const defaultBps = Number(cfg.default_rate_bps || 0);
  const overridesCount = Object.keys(cfg.port_overrides || {}).length;
  const hasAnyLimit = enabled && (defaultBps > 0 || overridesCount > 0 || Number(st.active_limited_count || 0) > 0);

  if (!enabled) {
    plSetHeaderStatus("● 已暂停 (全端口放行)", "paused");
  } else if (defaultBps > 0) {
    plSetHeaderStatus(`● 限速生效中 · ${plFormatRate(defaultBps, unit)}`, "active");
  } else if (hasAnyLimit) {
    plSetHeaderStatus(`● 独立限速生效中 (${overridesCount}条)`, "active");
  } else {
    plSetHeaderStatus("● 已就绪 · 当前不限速", "idle");
  }

  const memMB = (Number(st.mem_alloc_bytes || 0) / (1024 * 1024)).toFixed(1);
  setText("plMetaSummary", `v${st.version || "—"} · 运行 ${plFormatUptime(st.uptime_seconds)} · 内存 ${memMB} MB`);

  const curVersion = String(st.version || "").trim();
  const isOutdatedVersion = Boolean(curVersion) && plCompareSemver(curVersion, PORT_LIMIT_MIN_RECOMMENDED_VERSION) < 0;
  const upgradeBtn = el("plUpgradeBtn");
  if (upgradeBtn && !portLimitState.busy) {
    upgradeBtn.className = isOutdatedVersion ? "btn small primary" : "btn small outline";
    upgradeBtn.textContent = "升级";
  }

  const pauseBtn = el("plPauseToggleBtn");
  if (pauseBtn) {
    pauseBtn.textContent = enabled ? "暂停限速" : "恢复限速";
    pauseBtn.className = enabled ? "btn small warning" : "btn small success";
    pauseBtn.classList.toggle("hidden", enabled && !hasAnyLimit);
  }

  const dirLabels = { both: "双向独立限速", egress: "仅出站(下载)", ingress: "仅入站(上传)" };
  const modeLabel = cfg.mode === "auto" ? "智能监听模式" : "全范围预限速";
  const rangeStr = `${cfg.port_min || 10000}-${cfg.port_max || 60000}`;
  const presetRateText = `${plFormatRate(defaultBps, unit)} · ${rangeStr}`;
  if (!enabled) {
    setText("plKpiDefault", "已暂停 · 全端口不限速");
    setText("plKpiModeDir", `预设策略: ${presetRateText}`);
  } else if (defaultBps === 0) {
    setText("plKpiDefault", `不限速 · ${rangeStr}`);
    setText("plKpiModeDir", overridesCount > 0 ? `全局不限速 · 含 ${overridesCount} 条独立端口规则` : "在上方填写限速多少 M 后开始控速");
  } else {
    setText("plKpiDefault", presetRateText);
    setText("plKpiModeDir", `${modeLabel} · ${dirLabels[cfg.direction] || cfg.direction}`);
  }

  const activeCountText = enabled ? String(st.active_limited_count || 0) : "0 (已暂停)";
  setText("plKpiCounts", `${activeCountText} / ${st.listening_in_range || 0} / ${overridesCount}`);
  const sshPorts = (st.ssh_protected_ports || []).join(", ") || "无";
  setText("plKpiProtected", `SSH 自动免限速: ${sshPorts}`);

  setText("plKpiTx", plFormatLiveRate(st.total_tx_rate_bps, unit));
  setText("plKpiRx", `实时总上行 (入站 RX): ${plFormatLiveRate(st.total_rx_rate_bps, unit)}`);

  const eng = st.engine || {};
  setText("plKpiEngine", eng.backend || "—");
  const nics = (eng.attachments || []).map((a) => `${a.name}[${a.root_qdisc || "-"} → ${a.egress_mode || "-"}]`).join(", ");
  setText("plKpiNics", nics || "等待网卡挂载...");

  const fbBanner = el("plFallbackBanner");
  if (fbBanner) {
    const warnings = [];
    if (isOutdatedVersion) {
      warnings.push(`检测到当前 PortLimit 为旧版 v${curVersion}，点击右上角“升级”可保留现有规则无损更新至新版（支持多队列网卡自动切换 mq+fq 无损 EDT）。`);
    }
    if (eng.fallback_note) {
      warnings.push(`引擎提示：${eng.fallback_note}`);
    }
    const aliasNodes = (state.nodes || []).filter((n) => n.vpsAlias === portLimitState.alias && Number(n.listenPort) > 0);
    const whitelistSet = new Set((cfg.whitelist_ports || []).map(Number));
    const overrideMap = cfg.port_overrides || {};
    const outOfRangePorts = aliasNodes
      .map((n) => Number(n.listenPort))
      .filter((p) => (p < Number(cfg.port_min || 0) || p > Number(cfg.port_max || 0)) && !whitelistSet.has(p) && overrideMap[String(p)] === undefined);
    if (outOfRangePorts.length) {
      const uniq = [...new Set(outOfRangePorts)].sort((a, b) => a - b);
      warnings.push(`检测到本机有 ${uniq.length} 个 Sing-box 节点端口（${uniq.slice(0, 6).join(", ")}${uniq.length > 6 ? "…" : ""}）位于默认控速范围 ${cfg.port_min}-${cfg.port_max} 之外，未受默认限速覆盖。`);
    }
    if (warnings.length) {
      fbBanner.textContent = warnings.join(" ｜ ");
      fbBanner.classList.remove("hidden");
    } else {
      fbBanner.classList.add("hidden");
    }
  }

  // Sync top hero control & advanced settings inputs only when user isn't actively editing them.
  const active = document.activeElement;
  const quickMin = el("plQuickMinPort");
  const quickMax = el("plQuickMaxPort");
  const quickRate = el("plQuickRateInput");
  const quickUnit = el("plQuickUnitSelect");
  const quickApplyBtn = el("plQuickApplyGlobalBtn");
  const quickUnlimitBtn = el("plQuickUnlimitGlobalBtn");
  if (quickMin && active !== quickMin) quickMin.value = String(cfg.port_min || 10000);
  if (quickMax && active !== quickMax) quickMax.value = String(cfg.port_max || 60000);
  if (quickUnit && active !== quickUnit) quickUnit.value = unit;
  if (quickRate && active !== quickRate) {
    if (defaultBps > 0) {
      const val = unit === "MB/s" ? (defaultBps / 1000000) : (defaultBps / 125000);
      quickRate.value = Number.isInteger(val) ? String(val) : val.toFixed(2).replace(/\.?0+$/, "");
    } else {
      quickRate.value = "";
    }
  }
  if (quickApplyBtn) {
    quickApplyBtn.textContent = defaultBps > 0 && enabled ? "更新限速" : "开始限速";
  }
  if (quickUnlimitBtn) {
    quickUnlimitBtn.disabled = enabled && defaultBps === 0;
  }

  const overrideBadge = el("plOverrideCountBadge");
  if (overrideBadge) {
    overrideBadge.textContent = `${overridesCount} 条独立规则`;
    overrideBadge.className = overridesCount > 0 ? "badge primary" : "badge muted";
  }
  if (overridesCount > 0 && !portLimitState.drawerTouched) {
    el("plCustomRuleDrawer")?.setAttribute("open", "");
  }

  if (el("plDirectionSelect") && active !== el("plDirectionSelect")) el("plDirectionSelect").value = cfg.direction || "both";
  if (el("plModeSelect") && active !== el("plModeSelect")) el("plModeSelect").value = cfg.mode || "range";

  renderPortLimitWhitelist(cfg.whitelist_ports || []);
  renderPortLimitPortsTable(st, isSilentPoll);
}

function renderPortLimitWhitelist(ports) {
  const wrap = el("plWhitelistChips");
  if (!wrap) return;
  if (!ports.length) {
    wrap.innerHTML = `<span class="muted">暂无自定义白名单端口</span>`;
    return;
  }
  wrap.innerHTML = ports.map((p) => (
    `<span class="pl-chip"><span>${escapeHtml(p)}</span><button type="button" data-pl-rm-wl="${escapeHtml(p)}" title="移出白名单">×</button></span>`
  )).join("");
}

function renderPortLimitPortsTable(st, isSilentPoll = false) {
  const tbody = el("plPortRows");
  if (!tbody || !st) return;
  if (isSilentPoll && !portLimitState.editingPort && document.querySelector?.("#plPortRows .pl-row-actions:hover")) {
    return;
  }
  const unit = st.config?.display_unit || "Mbps";
  const keyword = String(el("plPortFilter")?.value || "").trim().toLowerCase();
  const sortTraffic = Boolean(el("plSortByTraffic")?.checked);

  // Build map of local Sing-box nodes for current VPS so users can immediately see which node owns each port.
  const nodeByPort = new Map();
  (state.nodes || []).forEach((n) => {
    if (n.vpsAlias === portLimitState.alias && Number(n.listenPort) > 0 && !nodeByPort.has(Number(n.listenPort))) {
      nodeByPort.set(Number(n.listenPort), n);
    }
  });

  let ports = Array.isArray(st.ports) ? st.ports.slice() : [];
  if (keyword) {
    ports = ports.filter((item) => {
      const node = nodeByPort.get(Number(item.port));
      const nodeText = node ? `${node.tag || ""} ${nodeProtocolLabel(node)}`.toLowerCase() : "";
      return String(item.port).includes(keyword) || nodeText.includes(keyword);
    });
  }
  if (sortTraffic) {
    ports.sort((a, b) => ((b.tx_rate_bps + b.rx_rate_bps) - (a.tx_rate_bps + a.rx_rate_bps)) || (a.port - b.port));
  } else {
    ports.sort((a, b) => a.port - b.port);
  }
  const totalFiltered = ports.length;
  const maxRender = 300;
  const rendered = ports.slice(0, maxRender);
  setText(
    "plPortTableSummary",
    totalFiltered > maxRender
      ? `显示前 ${maxRender} / ${totalFiltered} 个匹配端口（输入端口号或节点名可精确筛选）`
      : `显示 ${rendered.length} / ${(st.ports || []).length} 个活跃监听或独立规则端口`,
  );

  if (!rendered.length) {
    tbody.innerHTML = `<tr><td colspan="8" class="muted center">当前范围内暂无活跃监听端口（可在上方设置全局限速，或展开“按单端口 / 端口段添加独立限速规则”预设任意端口）</td></tr>`;
    return;
  }

  const enabled = Boolean(st.config?.enabled);
  tbody.innerHTML = rendered.map((pv) => {
    const portNum = Number(pv.port);
    const proto = pv.tcp && pv.udp ? "TCP/UDP" : pv.tcp ? "TCP" : pv.udp ? "UDP" : "-";
    const tags = [];
    if (pv.listening) tags.push(`<span class="pl-tag listen">监听中</span>`);
    if (pv.custom_override) tags.push(`<span class="pl-tag custom">独立规则</span>`);
    if (pv.whitelisted) tags.push(`<span class="pl-tag whitelist">白名单</span>`);
    if (pv.ssh_protected) tags.push(`<span class="pl-tag ssh">SSH保护</span>`);
    const sbNode = nodeByPort.get(portNum);
    if (sbNode) {
      tags.push(`<span class="pl-tag" title="${escapeHtml(sbNode.tag || sbNode.fileName || "")}">${escapeHtml(nodeProtocolLabel(sbNode))}${sbNode.tag ? ` · ${escapeHtml(String(sbNode.tag).slice(0, 14))}` : ""}</span>`);
    }
    const presetRate = plFormatRate(pv.effective_rate_bps, unit);
    const effectiveBps = Number(pv.effective_rate_bps || 0);
    let limitHtml = "";
    if (pv.whitelisted || pv.ssh_protected) {
      limitHtml = `<span class="muted">免限速</span>`;
    } else if (!enabled) {
      limitHtml = `<span class="pl-paused-limit" title="当前已全局暂停限速；点击顶部“恢复限速”后将按 ${escapeHtml(presetRate)} 控速">已暂停 (不限速)</span>`;
    } else if (effectiveBps === 0) {
      limitHtml = `<span class="pl-unlimit-text">不限速</span>`;
    } else {
      limitHtml = `<span class="pl-active-limit">${escapeHtml(presetRate)}</span>`;
    }
    const ecn = (pv.egress_ecn || 0) + (pv.ingress_ecn || 0);
    const drops = (pv.egress_drops || 0) + (pv.ingress_drops || 0);

    let actionHtml = "";
    if (portLimitState.editingPort === portNum) {
      const curNum = effectiveBps > 0 ? (unit === "MB/s" ? (effectiveBps / 1000000) : (effectiveBps / 125000)) : "";
      const defaultVal = curNum !== "" ? (Number.isInteger(curNum) ? String(curNum) : curNum.toFixed(2).replace(/\.?0+$/, "")) : "";
      actionHtml = `<div class="pl-inline-editor">
        <input type="text" id="plInlineRateInput" value="${escapeHtml(defaultVal)}" placeholder="多少 ${escapeHtml(unit)}" data-pl-inline-port="${portNum}" />
        <button class="btn small primary" type="button" data-pl-save-inline="${portNum}">确定</button>
        <button class="btn small secondary" type="button" data-pl-cancel-inline="${portNum}">取消</button>
      </div>`;
    } else {
      const isUnlimitOverride = pv.custom_override && effectiveBps === 0;
      actionHtml = `<div class="pl-row-actions">
        <button class="btn small secondary" type="button" data-pl-fill-port="${portNum}">调速</button>
        ${!isUnlimitOverride ? `<button class="btn small outline-success" type="button" data-pl-unlimit-port="${portNum}">不限速</button>` : ""}
        ${pv.custom_override ? `<button class="btn small outline-warning" type="button" data-pl-clear-port="${portNum}">恢复默认</button>` : ""}
      </div>`;
    }

    return `<tr>
      <td class="code"><strong>${portNum}</strong></td>
      <td class="code">${proto}</td>
      <td><div class="pl-port-tags">${tags.join("") || '<span class="pl-tag">范围默认</span>'}</div></td>
      <td class="code">${limitHtml}</td>
      <td class="code">${escapeHtml(plFormatLiveRate(pv.tx_rate_bps, unit))}</td>
      <td class="code">${escapeHtml(plFormatLiveRate(pv.rx_rate_bps, unit))}</td>
      <td class="code">${ecn} / ${drops}</td>
      <td>${actionHtml}</td>
    </tr>`;
  }).join("");
}

async function runPortLimitAction(req) {
  const alias = portLimitState.alias;
  if (!alias || portLimitState.busy) return;
  portLimitState.busy = true;
  plShowFeedback("正在应用配置...");
  try {
    const payload = {
      default_unit: portLimitState.status?.config?.display_unit || "Mbps",
      ...req,
    };
    const resp = await api.ExecutePortLimitAction(alias, payload);
    if (alias !== portLimitState.alias) return;
    if (!resp?.ok) {
      plShowFeedback(resp?.error || "操作失败", true);
      return;
    }
    if (resp.status) {
      portLimitState.status = resp.status;
      renderPortLimitPanel(resp.status);
    } else {
      await refreshPortLimitState(true);
    }
    plShowFeedback(resp.message || "操作成功", false);
  } catch (err) {
    plShowFeedback(frontendErrorMessage(err, "执行操作失败"), true);
  } finally {
    portLimitState.busy = false;
  }
}

async function loadPortLimitDiagnostics() {
  const alias = portLimitState.alias;
  if (!alias) return;
  const body = el("plDiagBody");
  if (body) body.innerHTML = `<div class="muted center" style="padding:24px;">正在采集系统与内核队列诊断信息...</div>`;
  try {
    const resp = await api.ExecutePortLimitAction(alias, { action: "diagnostics" });
    if (alias !== portLimitState.alias) return;
    if (!resp?.ok || !resp.diagnostics) {
      if (body) body.innerHTML = `<div class="status-fail center" style="padding:20px;">${escapeHtml(resp?.error || "获取诊断失败")}</div>`;
      return;
    }
    portLimitState.diagnostics = resp.diagnostics;
    renderPortLimitDiagnostics(resp.diagnostics);
  } catch (err) {
    if (body) body.innerHTML = `<div class="status-fail center" style="padding:20px;">${escapeHtml(frontendErrorMessage(err, "获取诊断失败"))}</div>`;
  }
}

function renderPortLimitDiagnostics(diag) {
  const body = el("plDiagBody");
  if (!body || !diag) return;
  const sys = diag.system || {};
  const eng = diag.engine || {};
  const nics = Array.isArray(sys.nics) ? sys.nics : [];
  const memAlloc = (Number(diag.mem_alloc_bytes || 0) / (1024 * 1024)).toFixed(2);
  const memSys = (Number(diag.mem_sys_bytes || 0) / (1024 * 1024)).toFixed(2);
  const nicRows = nics.length
    ? nics.map((n) => `<tr>
        <td class="code">${escapeHtml(n.name)}</td>
        <td class="code">${n.mtu || "-"}</td>
        <td class="code">${escapeHtml(n.root_qdisc || "-")}</td>
        <td>${n.supports_fq ? '<span class="badge success">支持 fq/EDT</span>' : '<span class="badge warning">非 fq</span>'}</td>
        <td class="code">${n.ip_count || 0}</td>
      </tr>`).join("")
    : `<tr><td colspan="5" class="muted center">未检测到外部网卡</td></tr>`;

  body.innerHTML = `
    <div class="pl-diag-grid">
      <div class="pl-diag-item"><span>PortLimit 版本 / 运行时长</span><strong>v${escapeHtml(diag.version || "—")} · ${plFormatUptime(diag.uptime_seconds)}</strong></div>
      <div class="pl-diag-item"><span>Linux 内核版本</span><strong>${escapeHtml(sys.kernel_version || "—")}</strong></div>
      <div class="pl-diag-item"><span>TCP 拥塞控制 / 默认队列</span><strong>${escapeHtml(sys.congestion_control || "—")} / ${escapeHtml(sys.default_qdisc || "—")}</strong></div>
      <div class="pl-diag-item"><span>数据面引擎 / EDT / ECN</span><strong>${escapeHtml(eng.backend || "—")} · EDT:${eng.edt_supported ? "是" : "否"} · ECN:${eng.ecn_supported ? "是" : "否"}</strong></div>
      <div class="pl-diag-item"><span>Sing-box 状态 / SSH 保护端口</span><strong>${sys.singbox_running ? "运行中" : "未运行"} · [${escapeHtml((sys.ssh_protected_ports || []).join(", ") || "无")}]</strong></div>
      <div class="pl-diag-item"><span>守护进程内存 / Goroutines</span><strong>${memAlloc} MB (Sys ${memSys} MB) · ${diag.goroutines || 0}</strong></div>
    </div>
    ${diag.last_error ? `<div class="pl-inline-banner">最近告警：${escapeHtml(diag.last_error)}</div>` : ""}
    <div class="table-card flat">
      <table class="pl-ports-table">
        <thead><tr><th>网卡名</th><th>MTU</th><th>Root Qdisc</th><th>EDT 无损兼容</th><th>IP 数量</th></tr></thead>
        <tbody>${nicRows}</tbody>
      </table>
    </div>
  `;
}

function openBackups(alias) {
  state.backupActionId += 1;
  state.backupTargetAlias = alias || "";
  clearBackupPreview();
  resetBackupProgress();
  renderBackupAliasOptions(alias);
  el("backupAliasFilter").value = alias || "";
  el("backupAliasFilter").disabled = false;
  if (alias) {
    setText("backupModalTitle", `备份还原 / 目标本机：${alias}`);
  } else {
    setText("backupModalTitle", "备份管理");
  }
  el("backupModal").classList.remove("hidden");
  loadBackups();
}
function closeBackupModal() {
  state.backupLoadId += 1;
  state.backupActionId += 1;
  state.backupTargetAlias = "";
  el("backupAliasFilter").disabled = false;
  clearBackupPreview();
  resetBackupProgress();
  renderBackupAliasOptions("");
  el("backupModal").classList.add("hidden");
}
async function runLimited(items, limit, worker) {
  const queue = items.slice();
  const workers = Array.from({ length: Math.min(limit, queue.length) }, async () => {
    while (queue.length) {
      const item = queue.shift();
      await worker(item);
    }
  });
  await Promise.all(workers);
}

async function refreshAllStatus(options = {}) {
  const reloadBtn = el("reloadBtn");
  if (reloadBtn?.disabled && reloadBtn.textContent === "刷新中...") return;
  if (reloadBtn && !options.silent) {
    reloadBtn.disabled = true;
    reloadBtn.textContent = "刷新中...";
  }
  try {
    const activeView = document.querySelector(".nav-item.active")?.dataset.view || "vps";
    if (activeView === "nodes") {
      await loadNodes(true);
      if (!options.silent) showToast("节点列表已刷新");
      return;
    }
    if (activeView === "deleted") {
      await loadDeleted();
      if (!options.silent) showToast("删除记录已刷新");
      return;
    }
    const list = Array.isArray(options.list) ? options.list : (state.overview?.vpsList || []);
    if (!list.length) {
      if (!options.silent) showToast("暂无 VPS");
      return;
    }
    if (!options.silent) showToast("正在刷新状态...");
    const cache = loadStatusCache();
    const runtimeStates = new Map();
    const syncRemote = false;
    let failedCount = 0;
    for (const item of list) {
      const alias = item.alias || item.id;
      setText(`status-${alias}`, "检查中...");
      const nodeStatus = el(`node-status-${alias}`);
      if (nodeStatus) nodeStatus.textContent = item.nodeCount ? "检测中" : "无节点";
    }
    await runLimited(list, options.concurrency || 2, async (item) => {
      if (options.yieldUI) await new Promise((resolve) => setTimeout(resolve, options.yieldDelayMs || 60));
      const alias = item.alias || item.id;
      let result;
      try {
        result = options.silent
          ? await api.RefreshVPSState(alias, syncRemote)
          : await api.RefreshVPSStateInteractive(alias, syncRemote);
        runtimeStates.set(alias, result);
        setText(`status-${alias}`, statusTextMap(result.status));
        const badge = el(`status-${alias}`);
        if (badge) badge.className = `badge ${singboxStatusClass(result.status)}`;
        if (result.status === "ssh_failed" || result.status === "error" || /失败/.test(result.message || "")) failedCount += 1;
      } catch (error) {
        result = { alias, status: "ssh_failed", nodeCount: Number(item.nodeCount || 0), startPort: Number(item.startPort || 0), synced: false, message: String(error) };
        runtimeStates.set(alias, result);
        failedCount += 1;
        setText(`status-${alias}`, "SSH失败");
        const badge = el(`status-${alias}`);
        if (badge) badge.className = "badge warning";
      }
      const nodeStatus = el(`node-status-${alias}`);
      const nodeText = runtimeNodeText(result);
      if (nodeStatus) {
        nodeStatus.textContent = nodeText;
        nodeStatus.className = `badge ${nodeStatusClass(nodeText)}`;
      }
      cache[alias] = {
        singboxStatus: result.status || "unknown",
        nodeText,
        checkedAt: new Date().toISOString(),
      };
    });
    saveStatusCache(cache);
    if (!options.silent) {
      try {
        await syncHostKeyTrust();
      } catch (error) {
        console.warn("刷新后同步 SSH 指纹信任状态失败", error);
      }
    }
    await refreshOverviewAfterChange();
    runtimeStates.forEach((result, alias) => applyRuntimeOverview(alias, result));
    saveOverviewCache(state.overview);
    renderVPS();
    notifyNodeDataChanged();
    if (!options.silent) showToast(failedCount ? `状态刷新完成，${failedCount} 台连接或检测失败` : "状态刷新完成");
  } finally {
    if (reloadBtn) {
      reloadBtn.disabled = false;
      reloadBtn.textContent = "刷新状态";
    }
  }
}

async function refreshStatusAfterVpsChange(alias, options = {}) {
  alias = String(alias || "").trim();
  if (!alias) return;
  if (options.delayMs) await new Promise((resolve) => setTimeout(resolve, options.delayMs));
  const item = state.overview?.vpsList?.find((v) => (v.alias || v.id) === alias);
  setText(`status-${alias}`, "检查中...");
  const nodeStatus = el(`node-status-${alias}`);
  if (nodeStatus) nodeStatus.textContent = item?.nodeCount ? "检测中" : "无节点";
  let result;
  try {
    result = await api.RefreshVPSState(alias, Boolean(options.syncRemote));
    setText(`status-${alias}`, statusTextMap(result.status));
    const badge = el(`status-${alias}`);
    if (badge) badge.className = `badge ${singboxStatusClass(result.status)}`;
  } catch (error) {
    result = { alias, status: "ssh_failed", nodeCount: Number(item?.nodeCount || 0), startPort: Number(item?.startPort || 0), synced: false, message: String(error) };
    setText(`status-${alias}`, "SSH失败");
    const badge = el(`status-${alias}`);
    if (badge) badge.className = "badge warning";
  }
  const nodeText = runtimeNodeText(result);
  if (nodeStatus) {
    nodeStatus.textContent = nodeText;
    nodeStatus.className = `badge ${nodeStatusClass(nodeText)}`;
  }
  applyStatusCache(alias, result.status || "unknown", nodeText);
  try {
    await refreshOverviewAfterChange(alias, result);
  } finally {
    notifyNodeDataChanged(alias, result);
  }
  return result;
}

function defaultNodeGroupName() {
  return "";
}

function nodeOutboundPlaceholder() {
  if (el("nodeOutboundProtocol")?.value === "anytls") return "例如:\nanytls.example.com:443:示例密码\n192.0.2.1:443:示例密码:sni.example.com";
  return "例如:\nproxy.example.com:1080\nauth.example.com:8080:示例用户:示例密码\n192.0.2.1:10002:示例用户:示例密码";
}

function refreshInboundProtocolUI() {
  const value = el("nodeInboundProtocol")?.value || "vless-reality";
  const isReality = value === "vless-reality";
  const realityInput = el("nodeRealityEnabled");
  const sniLabel = el("nodeRealitySni")?.closest("label");
  if (realityInput) {
    realityInput.checked = isReality;
    realityInput.disabled = true;
    realityInput.closest("label")?.classList.add("hidden");
  }
  if (sniLabel) sniLabel.classList.toggle("hidden", !isReality);
}

function refreshMultiIpProtocolUI() {
  const value = el("multiIpInboundProtocol")?.value || "vless-reality";
  const sniLabel = el("multiIpRealitySni")?.closest("label");
  if (sniLabel) sniLabel.classList.toggle("hidden", value !== "vless-reality");
}

function countOutboundLines(text) {
  return String(text || "").split(/\r?\n/).map((line) => line.trim()).filter(Boolean).length;
}

function looksLikeOutboundLine(line) {
  const text = String(line || "").trim();
  if (!text) return false;
  if (text.includes(":")) {
    const parts = text.split(":");
    return parts.length >= 2 && parts[0].trim() && parts[1].trim();
  }
  const parts = text.split(/\s+/);
  return parts.length >= 2 && /^\d+$/.test(parts[1]);
}

function collectBatchNodeGroups(text) {
  const groups = [];
  let currentGroup = "";
  let lines = [];
  const append = () => {
    if (!currentGroup) return;
    groups.push({ groupName: currentGroup, outboundLines: lines.join("\n") });
  };
  String(text || "").split(/\r?\n/).forEach((raw) => {
    const line = raw.trim();
    if (!line) return;
    if (looksLikeOutboundLine(line)) {
      if (!currentGroup) {
        groups.push({ groupName: "", outboundLines: line });
        return;
      }
      lines.push(line);
      return;
    }
    append();
    currentGroup = line;
    lines = [];
  });
  append();
  return groups;
}

function collectAddNodeGroups() {
  if (el("nodeAddMode")?.value === "batch") return collectBatchNodeGroups(el("nodeBatchGroupsText")?.value || "");
  return Array.from(document.querySelectorAll(".node-group-card")).map((card) => ({
    groupName: card.querySelector(".node-group-name-input")?.value.trim() || "",
    outboundLines: card.querySelector(".node-group-outbound-input")?.value || "",
  }));
}

function requestedNodeCount() {
  const groups = collectAddNodeGroups();
  const needsOutbound = !["direct", "block", "dns"].includes(el("nodeOutboundProtocol")?.value || "socks");
  let total = 0;
  groups.forEach((group) => {
    total += needsOutbound ? Math.max(1, countOutboundLines(group.outboundLines)) : 1;
  });
  return Math.max(1, total || 1);
}

async function refreshNodeStartPort(force = false) {
  const alias = state.nodeTargetAlias || el("nodeVpsAlias")?.value || "";
  const input = el("nodeStartPort");
  if (!input || !alias) return;
  if (!force && input.value && input.dataset.autoValue !== input.value) return;
  try {
    const defaults = await api.GetNodeDefaults(alias, requestedNodeCount());
    input.value = defaults.default_start_port || 20000;
    input.dataset.autoValue = String(input.value);
    input.placeholder = `例如: ${input.value}`;
  } catch {
    input.value = input.value || "20000";
    input.placeholder = "例如: 20000";
  }
}

function refreshAddNodeMode() {
  const isBatch = el("nodeAddMode")?.value === "batch";
  el("nodeGroupsContainer")?.classList.toggle("hidden", isBatch);
  el("addNodeGroupBtn")?.classList.toggle("hidden", isBatch);
  el("nodeBatchSection")?.classList.toggle("hidden", !isBatch);
  refreshNodeStartPort();
}

function refreshNodeGroupCards() {
  const cards = Array.from(document.querySelectorAll(".node-group-card"));
  cards.forEach((card, index) => {
    const badge = card.querySelector(".node-group-badge");
    const remove = card.querySelector(".remove-node-group-btn");
    if (badge) badge.textContent = `第 ${index + 1} 组`;
    if (remove) remove.classList.toggle("hidden", cards.length <= 1);
  });
}

function addNodeGroupCard(groupName = "") {
  const box = el("nodeGroupsContainer");
  if (!box) return;
  const card = document.createElement("div");
  card.className = "node-group-card";
  card.innerHTML = `
    <div class="node-group-card-head">
      <span class="badge node-group-badge">第 1 组</span>
      <button type="button" class="btn small danger-soft remove-node-group-btn">删除本组</button>
    </div>
    <label>节点组名<input class="node-group-name-input" placeholder="可空，例如 8G" value="${escapeHtml(groupName)}" /></label>
    <label>落地信息<textarea class="node-group-outbound-input" rows="4" placeholder="${escapeHtml(nodeOutboundPlaceholder())}"></textarea></label>
  `;
  box.appendChild(card);
  card.querySelector(".remove-node-group-btn").addEventListener("click", () => {
    card.remove();
    refreshNodeGroupCards();
    refreshNodeStartPort();
  });
  card.querySelector(".node-group-outbound-input").addEventListener("input", () => refreshNodeStartPort());
  refreshNodeGroupCards();
}

function resetNodeGroups(alias = "") {
  const box = el("nodeGroupsContainer");
  if (!box) return;
  box.innerHTML = "";
  addNodeGroupCard(defaultNodeGroupName());
}

function setNodeSaveProgress(percent, text = "") {
  const box = el("nodeSaveProgress");
  if (!box) return;
  const value = Math.max(0, Math.min(100, Number(percent) || 0));
  box.classList.remove("hidden");
  box.scrollIntoView({ behavior: "smooth", block: "nearest" });
  if (el("nodeSaveProgressBar")) el("nodeSaveProgressBar").style.width = `${value}%`;
  setText("nodeSaveProgressPercent", `${Math.round(value)}%`);
  if (text) setText("nodeSaveProgressText", text);
}

function resetNodeSaveProgress() {
  const box = el("nodeSaveProgress");
  if (box) box.classList.add("hidden");
  if (el("nodeSaveProgressBar")) el("nodeSaveProgressBar").style.width = "0%";
  setText("nodeSaveProgressPercent", "0%");
  setText("nodeSaveProgressText", "准备保存");
  setText("nodeSaveResult", "请等待生成");
  el("viewNodeSaveResultBtn")?.classList.add("hidden");
}

async function refreshOverviewAfterChange(alias = "", runtimeState = null) {
  state.overview = await api.GetOverview();
  applyRuntimeOverview(alias, runtimeState);
  state.overviewReady = true;
  saveOverviewCache(state.overview);
  rebuildVpsIndex();
  setText("versionText", `版本 ${state.overview.appInfo.version}`);
  setText("dataPath", `数据目录：${state.overview.appInfo.dataDir}`);
  setText("vpsCount", state.overview.stats.vpsCount);
  setText("nodeCount", state.overview.stats.nodeCount);
  setText("backupCount", state.overview.stats.backupCount);
  renderVPS();
  fillAliasFilters();
}

async function refreshNodesAfterChange() {
  await refreshOverviewAfterChange();
  state.nodePage = 1;
  await loadNodes(true);
}

async function showNodesForAlias(alias) {
  if (el("nodeAliasText")) el("nodeAliasText").value = alias || "";
  if (el("nodeAliasFilter")) el("nodeAliasFilter").value = "";
  if (el("nodeVpsIpSearch")) el("nodeVpsIpSearch").value = "";
  if (el("nodeGroupSearch")) el("nodeGroupSearch").value = "";
  if (el("nodeSearch")) setNodeOutboundFilterValue("", false);
  if (el("nodePortSearch")) el("nodePortSearch").value = "";
  state.nodePage = 1;
  setView("nodes", { skipNodeLoad: true });
  await loadNodes(true);
}

function refreshAddNodeVpsInfo() {
  const alias = state.nodeTargetAlias || "";
  const vps = vpsByAlias(alias);
  if (el("nodeVpsAlias")) el("nodeVpsAlias").value = alias;
  if (el("nodeVpsAliasDisplay")) el("nodeVpsAliasDisplay").value = alias;
  if (el("nodeVpsAddress")) el("nodeVpsAddress").value = vps.domain || vps.address || "";
  setText("nodeModalTitle", alias ? `新增节点 - VPS: ${alias}` : "新增节点");
}

async function openAddNode(alias = "") {
  const targetAlias = String(alias || "").trim();
  if (!targetAlias) return showToast("未指定目标 VPS");
  state.nodeTargetAlias = targetAlias;
  if (!state.vpsIndex.has(targetAlias)) {
    try {
      await loadOverview();
    } catch (error) {
      state.nodeTargetAlias = "";
      return showToast(frontendErrorMessage(error, "目标 VPS 加载失败"));
    }
  }
  if (!state.vpsIndex.has(targetAlias)) {
    state.nodeTargetAlias = "";
    return showToast(`未找到目标 VPS：${targetAlias}`);
  }
  resetNodeSaveProgress();
  refreshAddNodeVpsInfo();
  resetNodeGroups(targetAlias);
  if (el("nodeAddMode")) el("nodeAddMode").value = "normal";
  if (el("nodeStartPort")) {
    el("nodeStartPort").value = "20000";
    el("nodeStartPort").dataset.autoValue = "20000";
  }
  refreshAddNodeMode();
  refreshInboundProtocolUI();
  el("nodeModal").classList.remove("hidden");
  refreshNodeStartPort(true);
}
function closeNodeModal() {
  el("nodeModal").classList.add("hidden");
  state.nodeTargetAlias = "";
}

function setMultiIpProgress(percent, text = "") {
  const box = el("multiIpProgress");
  if (!box) return;
  const value = Math.max(0, Math.min(100, Number(percent) || 0));
  box.classList.remove("hidden");
  box.scrollIntoView({ behavior: "smooth", block: "nearest" });
  if (el("multiIpProgressBar")) el("multiIpProgressBar").style.width = `${value}%`;
  setText("multiIpProgressPercent", `${Math.round(value)}%`);
  if (text) setText("multiIpProgressText", text);
}

function resetMultiIpProgress() {
  el("multiIpProgress")?.classList.add("hidden");
  if (el("multiIpProgressBar")) el("multiIpProgressBar").style.width = "0%";
  setText("multiIpProgressPercent", "0%");
  setText("multiIpProgressText", "准备执行");
  setText("multiIpResult", "请等待生成");
  el("viewMultiIpResultBtn")?.classList.add("hidden");
}

async function viewGeneratedNodes(alias) {
  if (shellActionHost) {
    window.parent.postMessage({ type: "node-view-list", alias }, "*");
    return;
  }
  closeNodeModal();
  closeMultiIpNodeModal();
  await showNodesForAlias(alias);
}

async function openAddMultiIPNode(alias = "") {
  el("multiIpAlias").value = alias;
  el("multiIpGroupName").value = "";
  el("multiIpStartPort").value = "20000";
  el("multiIpInboundProtocol").value = "vless-reality";
  refreshMultiIpProtocolUI();
  el("multiIpList").value = "";
  setText("multiIpSummary", "正在检测服务器绑定 IP，并过滤已创建协议的 IP...");
  resetMultiIpProgress();
  el("multiIpNodeModal").classList.remove("hidden");
  try {
    const result = await api.DetectVPSIPs(alias);
    el("multiIpList").value = (result.ips || []).join("\n");
    if (result.default_start_port && el("multiIpStartPort")) el("multiIpStartPort").value = result.default_start_port;
    const total = result.total_count ?? result.count ?? 0;
    const created = result.created_ip_count ?? 0;
    setText("multiIpSummary", `检测到 ${total} 个绑定 IP，已创建 ${created} 个，待创建 ${result.count || 0} 个；端口从 ${result.default_start_port || el("multiIpStartPort").value || 20000} 开始。`);
  } catch (error) {
    setText("multiIpSummary", `检测失败：${error?.message || error}`);
    showToast("多IP检测失败");
  }
}

function closeMultiIpNodeModal() { el("multiIpNodeModal").classList.add("hidden"); }

async function saveMultiIPNode() {
  const alias = el("multiIpAlias").value;
  if (!alias) return showToast("VPS 不能为空");
  const ips = (el("multiIpList").value || "")
    .split(/\r?\n/)
    .map((item) => item.trim())
    .filter(Boolean);
  if (!ips.length) return showToast("没有未创建协议的 IP");
  const button = el("saveMultiIpNodeBtn");
  const cancelButton = el("cancelMultiIpNodeModalBtn");
  if (button?.disabled) return;
  try {
    if (button) {
      button.disabled = true;
      button.textContent = "生成中...";
    }
    if (cancelButton) cancelButton.disabled = true;
    setMultiIpProgress(10, "读取当前 IP 列表");
    const result = await api.AddMultiIPNodes({
      vpsAlias: alias,
      groupName: el("multiIpGroupName").value.trim(),
      inboundProtocol: el("multiIpInboundProtocol").value,
      startPort: Number(el("multiIpStartPort").value || 20000),
      realitySni: el("multiIpRealitySni").value.trim(),
      ips,
    });
    setMultiIpProgress(45, "本地多IP节点已生成");
    if (!result.success) {
      setMultiIpProgress(100, result.message || "生成失败");
      showToast(result.message || "生成失败");
      return;
    }
    setMultiIpProgress(65, "正在发布到 VPS");
    let publish;
    try {
      publish = await api.UploadAllJSON(alias);
    } catch (err) {
      publish = { success: false, message: err?.message || String(err) };
    }
    if (!publish.success) {
      if (result.items?.length && api.RollbackLocalNodes) {
        try {
          await api.RollbackLocalNodes(alias, result.items);
        } catch (_) {}
      }
      setMultiIpProgress(100, "发布失败");
      showDetail("发布失败", publish);
      showToast("发布到 VPS 失败，未保存至本地");
      return;
    }
    setMultiIpProgress(88, "检查远端状态并同步");
    await refreshStatusAfterVpsChange(alias);
    setMultiIpProgress(95, "刷新节点列表");
    await refreshNodesAfterChange();
    setMultiIpProgress(100, "完成");
    setText("multiIpResult", `新增多IP节点结果：已创建 ${result.count || 0} 个节点`);
    el("viewMultiIpResultBtn").dataset.alias = alias;
    el("viewMultiIpResultBtn").classList.remove("hidden");
    finishAddNode(alias, result.count, true);
  } finally {
    if (button) {
      button.disabled = false;
      button.textContent = "生成并发布";
    }
    if (cancelButton) cancelButton.disabled = false;
  }
}

async function saveNode() {
  const button = el("saveNodeBtn");
  const cancelButton = el("cancelNodeModalBtn");
  if (button?.disabled) return;
  const groups = collectAddNodeGroups();
  if (!groups.length) return showToast("请先添加节点组");
  const alias = state.nodeTargetAlias;
  if (!alias) return showToast("目标 VPS 已失效，请关闭后重新进入");
  let startPort = Number(el("nodeStartPort").value || 0);
  if (!startPort) startPort = 20000;
  const seen = new Set();
  const batchGroups = [];
  for (const group of groups) {
    const groupName = group.groupName;
    const outboundLines = group.outboundLines;
    const outboundProtocol = el("nodeOutboundProtocol").value;
    const needsOutbound = !["direct", "block", "dns"].includes(outboundProtocol);
    if (needsOutbound && !outboundLines.trim()) return showToast(`第 ${batchGroups.length + 1} 组缺少落地信息`);
    const seenKey = `${groupName.toLowerCase()}|||${outboundLines.trim().toLowerCase()}`;
    if (seen.has(seenKey)) return showToast(`本次提交存在重复节点组：${groupName || "空"}`);
    seen.add(seenKey);
    const count = needsOutbound ? Math.max(1, countOutboundLines(outboundLines)) : 1;
    batchGroups.push({ groupName, outboundLines, count });
  }
  const inboundValue = el("nodeInboundProtocol").value;
  const outboundProtocol = el("nodeOutboundProtocol").value;
  try {
    if (button) {
      button.disabled = true;
      button.textContent = "保存中...";
    }
    if (cancelButton) cancelButton.disabled = true;
    setNodeSaveProgress(8, "检查输入参数");
    const result = await api.BatchAddNodes({
      vpsAlias: alias,
      inboundProtocol: inboundValue === "vless-reality" ? "vless" : inboundValue,
      outboundProtocol,
      startPort,
      tlsEnabled: true,
      realityEnabled: inboundValue === "vless-reality",
      realitySni: el("nodeRealitySni").value.trim(),
      groups: batchGroups,
    });
    setNodeSaveProgress(42, "本地节点已生成");
    if (!result.success) {
      setNodeSaveProgress(100, result.message || "节点添加失败");
      showToast(result.message || "节点添加失败");
      return;
    }
    setNodeSaveProgress(62, "正在发布到 VPS");
    let publish;
    try {
      publish = await api.UploadAllJSON(alias);
    } catch (err) {
      publish = { success: false, message: err?.message || String(err) };
    }
    if (!publish.success) {
      if (result.items?.length && api.RollbackLocalNodes) {
        try {
          await api.RollbackLocalNodes(alias, result.items);
        } catch (_) {}
      }
      setNodeSaveProgress(100, "发布失败");
      showDetail("发布失败", publish);
      showToast("发布到 VPS 失败，未保存至本地");
      return;
    }
    setNodeSaveProgress(86, "检查远端状态并同步");
    await refreshStatusAfterVpsChange(alias);
    setNodeSaveProgress(95, "刷新节点列表");
    await refreshNodesAfterChange();
    setNodeSaveProgress(100, "完成");
    setText("nodeSaveResult", `新增节点结果：已创建 ${result.count || 0} 个节点`);
    el("viewNodeSaveResultBtn").dataset.alias = alias;
    el("viewNodeSaveResultBtn").classList.remove("hidden");
    finishAddNode(alias, result.count);
  } finally {
    if (button) {
      button.disabled = false;
      button.textContent = "保存节点";
    }
    if (cancelButton) cancelButton.disabled = false;
  }
}

async function deleteNode(alias, filename) {
  if (!await appConfirm(`确认删除节点 ${filename} 吗？`, "删除节点")) return;
  const result = await api.DeleteNode(alias, filename);
  if (!result.success) {
    showToast(result.message || "节点删除失败");
    return;
  }
  const publish = await api.UploadAllJSONAndDeleteRemoteNodes(alias, result.items || [filename]);
  if (!publish.success) {
    if (await appConfirm(`发布到 VPS 失败：${publish.message}\n\n该机器可能已重装、失效或无法连接。\n是否直接强制仅从本地移除此节点？`, "强制移除本地节点")) {
      showToast("已强制从本地移除节点");
      await refreshNodesAfterChange();
      setView("nodes");
      await refreshStatusAfterVpsChange(alias);
      return;
    }
    await rollbackDeletedNodes(alias, result.items || [filename]);
    await refreshNodesAfterChange();
    showDetail("发布失败", publish);
    showToast("发布到 VPS 失败，已恢复本地节点");
    return;
  }
  showToast(result.message);
  await refreshNodesAfterChange();
  setView("nodes");
  await refreshStatusAfterVpsChange(alias);
}

async function rollbackDeletedNodes(alias, filenames) {
  const items = Array.from(new Set((filenames || []).filter(Boolean)));
  if (!items.length) return { success: true, count: 0, items: [] };
  try {
    const result = await api.RollbackDeletedNodes(alias, items);
    if (!result.success) showDetail("本地恢复失败", result);
    return result;
  } catch (err) {
    const message = String(err?.message || err || "本地恢复失败");
    showDetail("本地恢复失败", message);
    return { success: false, message };
  }
}

async function queryOutboundByKey(key) {
  const node = findNodeByKey(key);
  if (!node) return showToast("节点不存在");
  state.nodeOutboundResults.set(key, { success: false, message: "查询中..." });
  renderNodes();
  const result = await api.QueryOutboundIP(node.vpsAlias, node.fileName);
  state.nodeOutboundResults.set(key, result);
  renderNodes();
}

async function queryVisibleOutbounds() {
  const visible = Array.from(document.querySelectorAll(".node-select"))
    .map((input) => findNodeByKey(input.dataset.key))
    .filter(Boolean);
  if (!visible.length) return showToast("当前页没有节点");
  const button = el("queryAllOutboundBtn");
  if (button) button.disabled = true;
  let done = 0;
  try {
    for (const node of visible) {
      const key = nodeKey(node);
      state.nodeOutboundResults.set(key, { success: false, message: "查询中..." });
      const result = await api.QueryOutboundIP(node.vpsAlias, node.fileName);
      state.nodeOutboundResults.set(key, result);
      done += 1;
      if (button) button.textContent = `查询中 ${done}/${visible.length}`;
      renderNodes();
    }
    showToast(`出站查询完成：${done} 个`);
  } finally {
    if (button) {
      button.disabled = false;
      button.textContent = "查询当页出站";
    }
  }
}

async function showNodeDetail(key) {
  const node = findNodeByKey(key);
  if (!node) return;
  try {
    const content = await api.ReadNodeJSON(node.vpsAlias, node.fileName);
    showEditableJson(`节点 JSON：${node.tag || node.fileName}`, content, { alias: node.vpsAlias, filename: node.fileName });
  } catch (error) {
    showDetail("节点详情", node);
    showToast(error?.message || "读取节点 JSON 失败");
  }
}

async function openVpsJSON(alias) {
  if (!alias) return showToast("VPS 为空");
  try {
    const content = await api.ReadAllJSON(alias);
    showEditableJson(`编辑 all.json：${alias}`, content, { type: "all", alias });
  } catch (error) {
    showToast(error?.message || "读取 all.json 失败");
  }
}

function copyNodeLink(key) {
  const node = findNodeByKey(key);
  if (node) copyText(nodeLink(node), "节点链接已复制");
}

function copyGroupLinks(alias, group) {
  const matching = state.nodes.filter((node) => node.vpsAlias === alias && groupFromNode(node) === group);
  const links = matching
    .map(nodeLink)
    .filter(Boolean)
    .join("\n");
  copyText(links, `同组链接已复制（共 ${matching.length} 条）`);
}

async function deleteNodeGroup(alias, group) {
  const matching = state.nodes.filter((node) => node.vpsAlias === alias && groupFromNode(node) === group);
  const countDesc = matching.length > 0 ? `（共 ${matching.length} 个节点）` : "";
  if (!await appConfirm(`确认删除 ${alias} 的节点组 “${group}”${countDesc} 吗？\n删除后将同步清理远程节点配置。`, "删除节点组")) return;
  const result = await api.DeleteNodeGroup(alias, group);
  if (!result.success) {
    showToast(result.message || "节点组删除失败");
    return;
  }
  const publish = await api.UploadAllJSONAndDeleteRemoteNodes(alias, result.items || []);
  if (!publish.success) {
    if (await appConfirm(`发布到 VPS 失败：${publish.message}\n\n该机器可能已重装、失效或无法连接。\n是否直接强制仅从本地移除此节点组？`, "强制移除本地节点组")) {
      showToast(`已强制从本地移除节点组 “${group}”`);
      await refreshNodesAfterChange();
      setView("nodes");
      await refreshStatusAfterVpsChange(alias);
      return;
    }
    await rollbackDeletedNodes(alias, result.items || []);
    await refreshNodesAfterChange();
    showDetail("发布失败", publish);
    showToast("发布到 VPS 失败，已恢复本地节点组");
    return;
  }
  const deletedCount = result.count || result.items?.length || matching.length;
  showToast(result.message || `节点组 “${group}” 已删除，共清理 ${deletedCount} 个节点`);
  await refreshNodesAfterChange();
  setView("nodes");
  await refreshStatusAfterVpsChange(alias);
}

function downloadGroup(alias, group) {
  const matching = state.nodes.filter((node) => node.vpsAlias === alias && groupFromNode(node) === group);
  const content = matching
    .map(nodeLink)
    .filter(Boolean)
    .join("\n");
  if (!content) return showToast("该组没有可下载的节点链接");
  const blob = new Blob([content], { type: "text/plain;charset=utf-8" });
  const link = document.createElement("a");
  link.href = URL.createObjectURL(blob);
  link.download = `${alias}_${group}_${matching.length}个节点.txt`;
  link.click();
  URL.revokeObjectURL(link.href);
  showToast(`已下载同组链接（共 ${matching.length} 条）`);
}

function downloadBase64File(file) {
  const bytes = Uint8Array.from(atob(file.base64 || ""), (char) => char.charCodeAt(0));
  const blob = new Blob([bytes], { type: file.mimeType || "application/octet-stream" });
  const link = document.createElement("a");
  link.href = URL.createObjectURL(blob);
  link.download = file.fileName || "export.xlsx";
  link.click();
  URL.revokeObjectURL(link.href);
}

async function saveExportFile(file) {
  if (!file?.base64) return "";
  if (typeof api.SaveExportFile === "function") {
    try {
      const path = await api.SaveExportFile(file);
      if (path) showToast(`已导出：${path}`);
      return path || "";
    } catch (error) {
      const message = error?.message || String(error || "导出失败");
      showToast(message.includes("取消") ? "已取消导出" : `导出失败：${message}`);
      return "";
    }
  }
  downloadBase64File(file);
  showToast(`已导出：${file.fileName || "export.xlsx"}`);
  return file.fileName || "";
}

async function chooseExportMode(node) {
  return new Promise((resolve) => {
    const modal = el("exportModeModal");
    modal?.classList.remove("hidden");
    const finish = (value) => {
      if (modal) modal.classList.add("hidden");
      resolve(value);
    };
    if (el("exportSingleNodeBtn")) el("exportSingleNodeBtn").onclick = () => finish("single");
    if (el("exportBatchNodeBtn")) el("exportBatchNodeBtn").onclick = () => finish("batch");
    if (modal) modal.onclick = (event) => {
      if (event.target === modal) finish("");
    };
  });
}

async function downloadNodeDoc(key) {
  const node = findNodeByKey(key);
  if (!node) return showToast("节点不存在");
  if (state.exportingNodeDocs.has(key)) return;
  const mode = await chooseExportMode(node);
  if (!mode) return;
  state.exportingNodeDocs.add(key);
  renderNodes();
  try {
    if (typeof backend().ExportNodeExcelToFile === "function") {
      const path = await api.ExportNodeExcelToFile(node.vpsAlias, node.fileName, mode);
      if (path) showToast(`已导出：${path}`);
      return;
    }
    const file = await api.ExportNodeExcel(node.vpsAlias, node.fileName, mode);
    await saveExportFile(file);
  } catch (error) {
    const message = error?.message || String(error || "导出失败");
    showToast(message.includes("取消") ? "已取消导出" : `导出失败：${message}`);
  } finally {
    state.exportingNodeDocs.delete(key);
    renderNodes();
  }
}

async function showNodeQR(key) {
  const node = findNodeByKey(key);
  if (!node) return showToast("节点不存在");
  try {
    const qr = await api.GetNodeQRCode(node.vpsAlias, node.fileName);
    el("qrImage").src = qr.image || "";
    el("qrLink").value = qr.link || "";
    setText("qrNodeName", `${node.vpsAlias} · ${node.tag || node.fileName}`);
    el("qrModal").classList.remove("hidden");
  } catch (error) {
    showToast(frontendErrorMessage(error, "二维码生成失败"));
  }
}

function closeQrModal() {
  el("qrModal").classList.add("hidden");
  el("qrImage").removeAttribute("src");
  el("qrLink").value = "";
}

async function copyQrLink() {
  await copyText(el("qrLink").value, "节点链接已复制");
}

async function batchDeleteSelectedNodes() {
  const groups = new Map();
  state.nodeSelected.forEach((key) => {
    const node = findNodeByKey(key);
    if (!node) return;
    if (!groups.has(node.vpsAlias)) groups.set(node.vpsAlias, []);
    groups.get(node.vpsAlias).push(node.fileName);
  });
  if (!groups.size) return;
  const selectedCount = state.nodeSelected.size;
  if (!await appConfirm(`确认批量删除 ${selectedCount} 个节点吗？`, "批量删除节点")) return;

  const button = el("batchDeleteNodesBtn");
  if (button) {
    button.disabled = true;
    button.textContent = "删除中...";
  }
  try {
    const entries = Array.from(groups.entries());
    const localResults = await Promise.all(entries.map(async ([alias, files]) => {
      const result = await api.BatchDeleteNodes(alias, files);
      if (!result.success) throw new Error(result.message || `${alias} 删除失败`);
      return { alias, files, result };
    }));

    let deletedCount = 0;
    localResults.forEach(({ alias, result }) => {
      deletedCount += result.count || 0;
    });
    showToast(`正在发布删除结果到 VPS，共 ${deletedCount} 个节点...`);

    const publishResults = await Promise.all(localResults.map(async ({ alias, result }) => ({ alias, publish: await api.UploadAllJSONAndDeleteRemoteNodes(alias, result.items || []) })));
    const succeeded = publishResults.filter((item) => item.publish.success);
    const failed = publishResults.filter((item) => !item.publish.success);
    if (failed.length) {
      const failedAliases = failed.map((item) => item.alias).join("、");
      const confirmForce = await appConfirm(
        `部分 VPS（${failedAliases}）发布失败。\n服务器可能已重装、失效或无法连接。\n\n是否直接强制保留本地删除结果（不回滚）？`,
        "强制移除本地节点"
      );
      if (!confirmForce) {
        await Promise.all(failed.map((item) => {
          const local = localResults.find((result) => result.alias === item.alias);
          return rollbackDeletedNodes(item.alias, local?.result?.items || []);
        }));
        await refreshNodesAfterChange();
        showDetail("发布失败", failed.map((item) => ({ alias: item.alias, result: item.publish })));
        showToast(`${failed.length} 台 VPS 发布失败，已恢复对应本地节点`);
        return;
      }
      showToast(`已强制保留本地删除结果，共清理 ${deletedCount} 个节点（成功发布 ${succeeded.length}/${publishResults.length} 台 VPS）`);
    } else {
      showToast(`批量删除完成，已发布 ${publishResults.length} 台 VPS`);
    }
    state.nodeSelected.clear();
    await refreshNodesAfterChange();
    for (const item of succeeded) {
      await refreshStatusAfterVpsChange(item.alias);
    }
  } catch (err) {
    showToast(String(err?.message || err || "批量删除失败"));
    await refreshNodesAfterChange();
  } finally {
    if (button) {
      button.textContent = "批量删除";
      updateNodeSelectionState();
    }
  }
}

async function batchForceDeleteSelectedNodes() {
  const groups = new Map();
  state.nodeSelected.forEach((key) => {
    const node = findNodeByKey(key);
    if (!node) return;
    if (!groups.has(node.vpsAlias)) groups.set(node.vpsAlias, []);
    groups.get(node.vpsAlias).push(node.fileName);
  });
  if (!groups.size) return showToast("请先勾选需要强制移除的节点");

  const selectedCount = state.nodeSelected.size;
  const aliasList = Array.from(groups.keys()).join("、");
  const confirmed = await appConfirm(
    `确认强制移除选中的 ${selectedCount} 个本地节点吗？（涉及 VPS：${aliasList}）\n\n` +
    `⚡ 注意：此操作直接清理本地数据，【完全不连接服务器发布】，专用于机器已重装、失效、销毁或无法连接的节点。\n\n` +
    `确定直接移除？`,
    "强制移除本地节点"
  );
  if (!confirmed) return;

  const button = el("batchForceDeleteNodesBtn");
  const normalBtn = el("batchDeleteNodesBtn");
  if (button) {
    button.disabled = true;
    button.textContent = "移除中...";
  }
  if (normalBtn) normalBtn.disabled = true;

  try {
    const entries = Array.from(groups.entries());
    let deletedCount = 0;
    for (const [alias, files] of entries) {
      const result = await api.ForceDeleteNodes(alias, files);
      if (result.success) {
        deletedCount += result.count || files.length;
      }
    }

    state.nodeSelected.clear();
    showToast(`强制移除完成：已直接清理本地 ${deletedCount} 个节点（未发布远程）`);
    await refreshNodesAfterChange();
    setView("nodes");
  } catch (err) {
    showToast(String(err?.message || err || "强制移除失败"));
    await refreshNodesAfterChange();
  } finally {
    if (button) {
      button.disabled = state.nodeSelected.size === 0;
      button.textContent = "强制移除";
    }
    updateNodeSelectionState();
  }
}
function batchCopySelectedLinks() {
  const links = Array.from(state.nodeSelected).map(findNodeByKey).filter(Boolean).map(nodeLink).filter(Boolean).join("\n");
  copyText(links, "选中节点链接已复制");
}

async function batchExportSelectedDocs() {
  const selectedNodes = Array.from(state.nodeSelected)
    .map(findNodeByKey)
    .filter(Boolean);
  if (!selectedNodes.length) {
    showToast("请先勾选需要导出的节点");
    return;
  }

  const exportBtn = el("batchExportDocBtn");
  if (exportBtn?.disabled && exportBtn?.dataset.busy === "1") return;

  const originalText = exportBtn ? exportBtn.textContent : "批量导出文档";
  if (exportBtn) {
    exportBtn.disabled = true;
    exportBtn.dataset.busy = "1";
    exportBtn.textContent = `导出中(${selectedNodes.length})...`;
  }

  try {
    const req = {
      nodes: selectedNodes.map((n) => ({
        vpsAlias: n.vpsAlias,
        fileName: n.fileName,
      })),
    };

    if (typeof backend().ExportSelectedNodesExcelToFile === "function") {
      const path = await api.ExportSelectedNodesExcelToFile(req);
      if (path) {
        showToast(`已成功导出 ${selectedNodes.length} 个勾选节点文档：${path}`);
        return;
      }
    }
    const file = await api.ExportSelectedNodesExcel(req);
    await saveExportFile(file);
    showToast(`已成功导出 ${selectedNodes.length} 个勾选节点文档`);
  } catch (error) {
    const message = error?.message || String(error || "导出失败");
    showToast(message.includes("取消") ? "已取消导出" : `批量导出失败：${message}`);
  } finally {
    if (exportBtn) {
      exportBtn.disabled = state.nodeSelected.size === 0;
      exportBtn.dataset.busy = "";
      exportBtn.textContent = originalText;
    }
    updateNodeSelectionState();
  }
}

function setModifyProgress(percent, text = "") {
  const box = el("modifyProgress");
  if (!box) return;
  const value = Math.max(0, Math.min(100, Number(percent) || 0));
  box.classList.remove("hidden");
  box.scrollIntoView({ behavior: "smooth", block: "nearest" });
  if (el("modifyProgressBar")) el("modifyProgressBar").style.width = `${value}%`;
  setText("modifyProgressPercent", `${Math.round(value)}%`);
  if (text) setText("modifyProgressText", text);
}

function resetModifyProgress() {
  el("modifyProgress")?.classList.add("hidden");
  if (el("modifyProgressBar")) el("modifyProgressBar").style.width = "0%";
  setText("modifyProgressPercent", "0%");
  setText("modifyProgressText", "准备执行");
  setText("modifyResult", "准备修改");
}

function parseModifyOutboundLinesSummary(text) {
  const rawLines = (text || "").split(/\r?\n/).map((l) => l.trim()).filter(Boolean);
  if (!rawLines.length) {
    return { total: 0, valid: 0, invalid: 0, uniqueIps: 0 };
  }
  let valid = 0;
  let invalid = 0;
  const ipSet = new Set();
  for (const line of rawLines) {
    if (/^[a-zA-Z0-9+.-]+:\/\//.test(line)) {
      valid++;
      continue;
    }
    const parts = line.split(/[:|,\t]/).map((s) => s.trim()).filter(Boolean);
    if (parts.length >= 2) {
      valid++;
      ipSet.add(parts[0].replace(/^\[|\]$/g, "").toLowerCase());
    } else {
      invalid++;
    }
  }
  return { total: rawLines.length, valid, invalid, uniqueIps: ipSet.size };
}

function updateModifyLinesCount() {
  const text = el("modifyOutboundLines")?.value || "";
  const info = parseModifyOutboundLinesSummary(text);
  if (info.total === 0) {
    setText("modifyLinesCount", "已识别 0 条有效落地配置");
    setText("modifyLinesWarning", "");
    return;
  }
  let countText = `已输入 ${info.total} 行（${info.valid} 条有效落地配置`;
  if (info.uniqueIps > 0) {
    countText += `，${info.uniqueIps} 个独立 IP`;
  }
  countText += "）";
  setText("modifyLinesCount", countText);

  let warningText = "";
  if (info.invalid > 0) {
    warningText = `注意：有 ${info.invalid} 行格式不符合规范`;
  } else if (info.valid > info.uniqueIps) {
    warningText = `包含 ${info.valid - info.uniqueIps} 条相同 IP`;
  }
  setText("modifyLinesWarning", warningText);
}

function openModifyOutbound(alias) {
  el("modifyAlias").value = alias;
  el("modifyOutboundLines").value = "";
  resetModifyProgress();
  updateModifyLinesCount();
  const saveBtn = el("saveModifyBtn");
  if (saveBtn) {
    saveBtn.disabled = false;
    saveBtn.textContent = "保存修改";
  }
  if (el("cancelModifyModalBtn")) el("cancelModifyModalBtn").disabled = false;
  if (el("closeModifyModalBtn")) el("closeModifyModalBtn").disabled = false;
  el("modifyModal").classList.remove("hidden");
}

function closeModifyModal() {
  const saveBtn = el("saveModifyBtn");
  if (saveBtn?.disabled && saveBtn.textContent === "修改中...") return;
  el("modifyModal").classList.add("hidden");
}

async function saveModifyOutbound() {
  const alias = el("modifyAlias").value;
  const rawText = el("modifyOutboundLines")?.value || "";
  const lines = rawText.trim();
  if (!lines) {
    showToast("请输入落地代理配置");
    return;
  }
  const summary = parseModifyOutboundLinesSummary(lines);
  if (summary.valid === 0) {
    showToast("未检测到有效落地代理配置，请检查格式");
    return;
  }

  const saveBtn = el("saveModifyBtn");
  const cancelBtn = el("cancelModifyModalBtn");
  const closeBtn = el("closeModifyModalBtn");
  if (saveBtn?.disabled) return;

  try {
    if (saveBtn) {
      saveBtn.disabled = true;
      saveBtn.textContent = "修改中...";
    }
    if (cancelBtn) cancelBtn.disabled = true;
    if (closeBtn) closeBtn.disabled = true;

    setModifyProgress(15, `核对配置：共识别 ${summary.valid} 条有效落地`);
    setText("modifyResult", `正在处理 ${summary.valid} 条落地配置...`);

    setModifyProgress(40, "正在按 IP 匹配并更新本地节点配置...");
    const result = await api.ModifyNodeOutbounds(alias, [], lines, "");
    if (!result.success) {
      setModifyProgress(100, result.message || "修改落地失败");
      setText("modifyResult", result.message || "修改落地失败");
      showDetail("修改落地失败", result);
      showToast(result.message || "修改落地失败");
      return;
    }

    setModifyProgress(70, "正在发布配置文件到 VPS (SSH)...");
    let publish;
    try {
      publish = await api.UploadAllJSON(alias);
    } catch (err) {
      publish = { success: false, message: err?.message || String(err) };
    }
    if (!publish.success) {
      setModifyProgress(100, "发布到 VPS 失败");
      setText("modifyResult", "本地落地已修改，但发布到 VPS 失败");
      showDetail("发布失败", publish);
      showToast("本地落地已修改，但发布到 VPS 失败");
      return;
    }

    setModifyProgress(88, "检查远端服务状态并同步...");
    await refreshStatusAfterVpsChange(alias);

    setModifyProgress(95, "刷新节点列表...");
    await refreshNodesAfterChange();

    setModifyProgress(100, "修改完成！");
    setText("modifyResult", result.message || "落地修改成功并已发布");
    showToast(result.message || "落地修改成功并已发布");

    await new Promise((resolve) => setTimeout(resolve, 800));
    closeModifyModal();
    el("modifyOutboundLines").value = "";
    resetModifyProgress();
  } catch (error) {
    setModifyProgress(100, error?.message || "操作异常");
    setText("modifyResult", `修改异常: ${error?.message || error}`);
    showToast(`修改异常: ${error?.message || error}`);
  } finally {
    if (saveBtn) {
      saveBtn.disabled = false;
      saveBtn.textContent = "保存修改";
    }
    if (cancelBtn) cancelBtn.disabled = false;
    if (closeBtn) closeBtn.disabled = false;
  }
}

function openDebug(alias) {
  el("debugAlias").value = alias;
  setText("debugModalTitle", `${alias || "VPS"} 调试`);
  if (el("debugIperfCurrent")) {
    el("debugIperfCurrent").value = alias || "__local_windows__";
    updateDebugIperfTargetOptions(el("debugIperfCurrent").value);
  }
  if (el("debugIperfTarget")) {
    const target = (state.overview?.vpsList || []).find((v) => (v.alias || v.id) !== alias);
    el("debugIperfTarget").value = target ? (target.alias || target.id) : "";
  }
  setDebugTab("basic");
  el("debugModal").classList.remove("hidden");
}
function closeDebugModal() { el("debugModal").classList.add("hidden"); }
function setDebugTab(tab) {
  const isIperf = tab === "iperf3";
  document.querySelectorAll("#debugModal .debug-tab").forEach((btn, index) => {
    btn.classList.toggle("active", isIperf ? index === 1 : index === 0);
  });
  el("debugBasicPanel")?.classList.toggle("hidden", isIperf);
  el("debugIperfPanel")?.classList.toggle("hidden", !isIperf);
}
async function runDebug(action) {
  const target = action === "iperf3" ? el("debugIperfTarget").value : el("debugTarget").value.trim();
  const alias = action === "iperf3" ? el("debugIperfCurrent").value : el("debugAlias").value;
  setText("debugSummary", `${action} 执行中...`);
  setText("debugAnalysis", "正在等待返回结果。");
  el("debugResult").textContent = "执行中...";
  try {
    const result = await api.DebugVPS(alias, action, target, Number(el("debugPort").value || 0));
    el("debugResult").textContent = result.output || result.stdout || result.stderr || JSON.stringify(result, null, 2);
    setText("debugSummary", result.message || result.summary || "调试完成");
    setText("debugAnalysis", result.analysis || result.summary || result.message || "请查看左侧原始结果。");
  } catch (err) {
    const message = String(err?.message || err || "调试执行失败");
    el("debugResult").textContent = message;
    setText("debugSummary", message);
    setText("debugAnalysis", "执行失败，请检查 VPS 连接、目标地址和工具安装状态。");
  }
}

function renderSingboxLogText() {
  const pre = el("singboxLogContent");
  if (!pre) return;
  const level = el("singboxLogLevel")?.value || "all";
  let shown = singboxLogRawText || "暂无日志输出";
  if (level === "warn" && singboxLogRawText) {
    const filtered = singboxLogRawText
      .split(/\r?\n/)
      .filter((line) => /\b(error|fatal|panic|warn|warning|failed|refused)\b/i.test(line) || line.startsWith("==="));
    shown = filtered.length ? filtered.join("\n") : "当前日志中未检测到 ERROR / WARN 记录";
  }
  pre.textContent = shown;
  pre.scrollTop = pre.scrollHeight;
}

async function viewSingboxLog(alias) {
  if (el("singboxLogAlias")) {
    fillAliasFilters();
    if (alias) el("singboxLogAlias").value = alias;
    else alias = el("singboxLogAlias").value;
  }
  if (singboxLogAutoTimer) { window.clearInterval(singboxLogAutoTimer); singboxLogAutoTimer = 0; }
  if (el("singboxLogAutoRefresh")) el("singboxLogAutoRefresh").checked = false;
  setText("singboxLogModalTitle", `${alias || "VPS"} sing-box 运行日志`);
  el("singboxLogModal")?.classList.remove("hidden");
  await refreshSingboxLog();
}

function closeSingboxLogModal() {
  if (singboxLogAutoTimer) { window.clearInterval(singboxLogAutoTimer); singboxLogAutoTimer = 0; }
  if (el("singboxLogAutoRefresh")) el("singboxLogAutoRefresh").checked = false;
  el("singboxLogModal")?.classList.add("hidden");
}

function diagnoseSingboxLogWithAI() {
  const alias = el("singboxLogAlias")?.value || "";
  const content = (el("singboxLogContent")?.textContent || singboxLogRawText || "").trim();
  if (!content) return showToast("暂无可供诊断的日志内容");
  const excerpt = content.length > 6000 ? content.slice(-6000) : content;
  window.parent?.postMessage({ type: "node-ai-diagnose", alias, log: excerpt }, "*");
  closeSingboxLogModal();
}

async function refreshSingboxLog(silent = false) {
  const alias = el("singboxLogAlias")?.value || "";
  const lines = Number(el("singboxLogLines")?.value || 200);
  const pre = el("singboxLogContent");
  const status = el("singboxLogStatus");
  if (!alias) {
    if (pre) pre.textContent = "请先选择 VPS";
    return;
  }
  setText("singboxLogModalTitle", `${alias} sing-box 运行日志`);
  if (status) status.textContent = "正在拉取日志...";
  if (!silent && pre) pre.textContent = "正在连接 VPS 并读取 sing-box 运行日志，请稍候...";
  try {
    const result = await api.GetSingboxLog(alias, lines);
    singboxLogRawText = result.output || result.stdout || result.stderr || result.message || "暂无日志输出";
    renderSingboxLogText();
    const timeStr = new Date().toLocaleTimeString();
    if (status) status.textContent = `已获取 (更新于 ${timeStr})`;
  } catch (err) {
    const msg = String(err?.message || err || "获取日志失败");
    if (pre) pre.textContent = `获取日志失败：${msg}`;
    if (status) status.textContent = "获取失败";
  }
}

async function copySingboxLog() {
  const pre = el("singboxLogContent");
  const text = pre?.textContent || "";
  if (!text) {
    showToast("没有可复制的日志");
    return;
  }
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
    } else {
      const textarea = document.createElement("textarea");
      textarea.value = text;
      document.body.appendChild(textarea);
      textarea.select();
      document.execCommand("copy");
      document.body.removeChild(textarea);
    }
    showToast("日志已复制到剪贴板");
  } catch (err) {
    showToast(`复制失败: ${String(err?.message || err)}`);
  }
}

function clearSingboxLogView() {
  const pre = el("singboxLogContent");
  if (pre) pre.textContent = "";
  const status = el("singboxLogStatus");
  if (status) status.textContent = "已清空显示";
}

async function loadRecords() {
  state.records = await api.GetNodeRecords();
  const rows = state.records.map((r) => `<tr><td>${escapeHtml(r.country)}</td><td>${escapeHtml(r.quantity)}</td><td>${escapeHtml(r.created_date)}</td><td>${escapeHtml(r.renewal_date)}</td><td>${escapeHtml(r.remark)}</td><td><button class="btn small secondary" data-record-action="edit" data-id="${escapeHtml(r.id)}">编辑</button><button class="btn small danger" data-record-action="delete" data-id="${escapeHtml(r.id)}">删除</button></td></tr>`).join("");
  el("recordRows").innerHTML = rows || `<tr><td colspan="6" class="muted">暂无记录</td></tr>`;
  el("recordRows").onclick = (event) => {
    const button = event.target.closest("button[data-record-action]");
    if (!button) return;
    const id = Number(button.dataset.id);
    if (button.dataset.recordAction === "edit") editRecord(id);
    if (button.dataset.recordAction === "delete") deleteRecord(id);
  };
}
function openRecordModal(record) {
  state.editingRecord = record || null;
  el("recordCountry").value = record?.country || "";
  el("recordQuantity").value = record?.quantity || 1;
  el("recordCreatedDate").value = record?.created_date || "";
  el("recordRenewalDate").value = record?.renewal_date || "";
  el("recordRemark").value = record?.remark || "";
  el("recordModal").classList.remove("hidden");
}
function closeRecordModal() { el("recordModal").classList.add("hidden"); }
function editRecord(id) { openRecordModal(state.records.find((r) => r.id === id)); }
async function saveRecord() {
  const saveBtn = el("saveRecordBtn");
  const cancelBtn = el("cancelRecordModalBtn");
  const closeBtn = el("closeRecordModalBtn");
  if (saveBtn?.disabled) return;
  try {
    if (saveBtn) {
      saveBtn.disabled = true;
      saveBtn.textContent = "保存中...";
    }
    if (cancelBtn) cancelBtn.disabled = true;
    if (closeBtn) closeBtn.disabled = true;
    await api.SaveNodeRecord({ id: state.editingRecord?.id || 0, country: el("recordCountry").value.trim(), quantity: Number(el("recordQuantity").value || 1), created_date: el("recordCreatedDate").value, renewal_date: el("recordRenewalDate").value, remark: el("recordRemark").value.trim() });
    closeRecordModal();
    showToast("记录已保存");
    await loadRecords();
  } finally {
    if (saveBtn) {
      saveBtn.disabled = false;
      saveBtn.textContent = "保存";
    }
    if (cancelBtn) cancelBtn.disabled = false;
    if (closeBtn) closeBtn.disabled = false;
  }
}
async function deleteRecord(id) {
  if (!await appConfirm("确认删除这条记录吗？", "删除记录")) return;
  await api.DeleteNodeRecord(id);
  await loadRecords();
}

async function loadConnections() {
  state.connections = await api.SearchNodeConnections(el("connectionSearch").value.trim(), 300);
  const rows = state.connections.map((item) => `<tr><td>${escapeHtml(item.ip)}</td><td>${escapeHtml(item.port)}</td><td>${escapeHtml(item.username)}</td><td>${escapeHtml(item.password)}</td><td>${escapeHtml(item.renewal_date)}</td><td>${escapeHtml(item.remark)}</td><td>${escapeHtml(item.country)}</td><td><button class="btn small danger" data-connection-action="delete" data-id="${escapeHtml(item.id)}">删除</button></td></tr>`).join("");
  el("connectionRows").innerHTML = rows || `<tr><td colspan="8" class="muted">暂无连接记录</td></tr>`;
  el("connectionRows").onclick = (event) => {
    const button = event.target.closest("button[data-connection-action='delete']");
    if (button) deleteConnection(Number(button.dataset.id));
  };
}
async function importConnections() {
  const result = await api.ImportNodeConnections(el("connectionImportText").value);
  showToast(result.message);
  await loadConnections();
}
async function deleteConnection(id) {
  if (!await appConfirm("确认删除这条连接记录吗？", "删除连接记录")) return;
  await api.DeleteNodeConnection(id);
  await loadConnections();
}
async function clearConnections() {
  const text = await appPrompt("输入“确认清空”以清空连接记录", "清空连接记录");
  if (!text) return;
  const count = await api.ClearNodeConnections(text);
  showToast(`已清空 ${count} 条`);
  await loadConnections();
}
async function exportConnections() {
  const csv = await api.ExportNodeConnections(el("connectionSearch").value.trim());
  showDetail("导出结果", csv);
}

async function loadRules() {
  state.rules = await api.GetRuleGroups();
  const rows = state.rules.map((item) => `<tr><td>${escapeHtml(item.name)}</td><td>${escapeHtml(item.description)}</td><td>${item.rules.length}</td><td><button class="btn small secondary" data-rule-action="edit" data-name="${escapeHtml(item.name)}">编辑</button><button class="btn small danger" data-rule-action="delete" data-name="${escapeHtml(item.name)}">删除</button></td></tr>`).join("");
  el("ruleRows").innerHTML = rows || `<tr><td colspan="4" class="muted">暂无规则组</td></tr>`;
  el("ruleRows").onclick = (event) => {
    const button = event.target.closest("button[data-rule-action]");
    if (!button) return;
    if (button.dataset.ruleAction === "edit") editRule(button.dataset.name || "");
    if (button.dataset.ruleAction === "delete") deleteRule(button.dataset.name || "");
  };
}
function editRule(name) {
  const item = state.rules.find((rule) => rule.name === name);
  if (!item) return;
  el("ruleName").value = item.name;
  el("ruleDescription").value = item.description || "";
  el("ruleLines").value = item.rules.join("\n");
}
async function saveRule() {
  await api.SaveRuleGroup({ name: el("ruleName").value.trim(), description: el("ruleDescription").value.trim(), rules: el("ruleLines").value.split("\n").map((v) => v.trim()).filter(Boolean) });
  showToast("规则组已保存");
  await loadRules();
}
async function deleteRule(name) {
  if (!await appConfirm(`确认删除规则组 ${name} 吗？`, "删除规则组")) return;
  await api.DeleteRuleGroup(name);
  await loadRules();
}
async function applyRule() {
  const files = el("ruleFiles").value.split("\n").map((v) => v.trim()).filter(Boolean);
  const result = await api.ApplyRuleGroup(el("ruleAlias").value, files, el("ruleName").value.trim(), "add");
  showToast(result.message);
}

function setBatchRuleProgress(percent, text = "") {
  const box = el("batchRuleProgress");
  if (!box) return;
  const value = Math.max(0, Math.min(100, Number(percent) || 0));
  box.classList.remove("hidden");
  box.scrollIntoView({ behavior: "smooth", block: "nearest" });
  if (el("batchRuleProgressBar")) el("batchRuleProgressBar").style.width = `${value}%`;
  setText("batchRuleProgressPercent", `${Math.round(value)}%`);
  if (text) setText("batchRuleProgressText", text);
}

function resetBatchRuleProgress() {
  el("batchRuleProgress")?.classList.add("hidden");
  if (el("batchRuleProgressBar")) el("batchRuleProgressBar").style.width = "0%";
  setText("batchRuleProgressPercent", "0%");
  setText("batchRuleProgressText", "准备执行");
  setText("batchRuleResult", "准备执行");
}

async function openBatchRules() {
  if (!state.nodeSelected.size) return;
  await loadRules();
  const select = el("batchRuleName");
  select.innerHTML = state.rules.map((rule) => `<option value="${escapeHtml(rule.name)}">${escapeHtml(rule.name)}</option>`).join("");
  if (!state.rules.length) {
    showToast("请先创建规则组");
    setView("rules");
    return;
  }
  resetBatchRuleProgress();
  setText("batchRuleSelectedText", `已选 ${state.nodeSelected.size} 个节点`);
  refreshBatchRulePreview();
  el("batchRuleModal").classList.remove("hidden");
}

function closeBatchRules() {
  const applyBtn = el("applyBatchRuleBtn");
  if (applyBtn?.disabled && applyBtn.textContent.includes("中...")) return;
  resetBatchRuleProgress();
  el("batchRuleModal").classList.add("hidden");
}

function refreshBatchRulePreview() {
  const name = el("batchRuleName")?.value || "";
  const rule = state.rules.find((item) => item.name === name);
  setText("batchRulePreview", rule ? rule.rules.join("\n") : "请选择规则组");
}

async function applyBatchRules() {
  const ruleName = el("batchRuleName").value;
  if (!ruleName) return showToast("请选择规则组");
  const action = el("batchRuleAction").value || "add";
  const groups = new Map();
  state.nodeSelected.forEach((key) => {
    const node = findNodeByKey(key);
    if (!node) return;
    if (!groups.has(node.vpsAlias)) groups.set(node.vpsAlias, []);
    groups.get(node.vpsAlias).push(node.fileName);
  });
  if (!groups.size) return showToast("没有可处理的节点");
  const actionText = action === "remove" ? "移除" : "应用";
  if (!await appConfirm(`确认对 ${state.nodeSelected.size} 个节点${actionText}规则组“${ruleName}”吗？`, "批量规则")) return;

  const applyBtn = el("applyBatchRuleBtn");
  const cancelBtn = el("cancelBatchRuleModalBtn");
  const closeBtn = el("closeBatchRuleModalBtn");
  if (applyBtn?.disabled) return;

  try {
    if (applyBtn) {
      applyBtn.disabled = true;
      applyBtn.textContent = "执行中...";
    }
    if (cancelBtn) cancelBtn.disabled = true;
    if (closeBtn) closeBtn.disabled = true;

    setBatchRuleProgress(10, `正在解析选中的 ${state.nodeSelected.size} 个节点...`);
    setText("batchRuleResult", `正在批量${actionText}规则组...`);

    let count = 0;
    const entries = Array.from(groups.entries());
    for (let i = 0; i < entries.length; i++) {
      const [alias, files] = entries[i];
      const progressPercent = Math.round(15 + (i / entries.length) * 70);
      setBatchRuleProgress(progressPercent, `正在${actionText}并发布到【${alias}】(${i + 1}/${entries.length})...`);
      const result = await api.ApplyRuleGroup(alias, files, ruleName, action);
      count += result.count || 0;
      const publish = await api.UploadAllJSON(alias);
      if (!publish.success) {
        setBatchRuleProgress(100, `发布失败: ${alias}`);
        setText("batchRuleResult", `规则已写入本地，但 ${alias} 发布到 VPS 失败`);
        showDetail("发布失败", publish);
        showToast(`规则已写入本地，但 ${alias} 发布到 VPS 失败`);
        return;
      }
    }

    setBatchRuleProgress(92, "正在刷新节点状态...");
    await loadNodes(true);
    for (const alias of groups.keys()) {
      await refreshStatusAfterVpsChange(alias);
    }

    setBatchRuleProgress(100, `完成：已对 ${count} 个节点${actionText}规则`);
    setText("batchRuleResult", `规则已成功${actionText}并发布到全部节点！`);
    showToast(`批量规则完成，处理 ${count} 个节点`);
    await new Promise((r) => setTimeout(r, 600));
    closeBatchRules();
  } catch (err) {
    setBatchRuleProgress(100, err?.message || "执行失败");
    setText("batchRuleResult", `执行异常: ${err?.message || err}`);
    showToast(`批量规则失败: ${err?.message || err}`);
  } finally {
    if (applyBtn) {
      applyBtn.disabled = false;
      applyBtn.textContent = "执行";
    }
    if (cancelBtn) cancelBtn.disabled = false;
    if (closeBtn) closeBtn.disabled = false;
  }
}

async function loadDeleted() {
  const loadId = ++state.deletedLoadId;
  refreshDeletedScopeOptions();
  el("deletedRows").innerHTML = `<tr><td colspan="10" class="muted center">正在读取删除记录...</td></tr>`;
  let records;
  try {
    records = await api.GetDeletedRecords();
  } catch (error) {
    if (loadId !== state.deletedLoadId) return;
    setText("deletedSummaryText", "读取失败");
    el("deletedRows").innerHTML = `<tr><td colspan="10" class="status-fail center">${escapeHtml(frontendErrorMessage(error, "删除记录读取失败"))}</td></tr>`;
    return;
  }
  if (loadId !== state.deletedLoadId) return;
  state.deleted = Array.isArray(records) ? records : [];
  const currentIds = new Set(state.deleted.map((item) => item.id));
  for (const id of state.deletedLatencyResults.keys()) {
    if (!currentIds.has(id)) state.deletedLatencyResults.delete(id);
  }
  for (const id of state.deletedSelected) {
    if (!currentIds.has(id)) state.deletedSelected.delete(id);
  }
  renderDeleted();
  const extras = await Promise.allSettled([loadHealth(), loadAutoDeleteSettings()]);
  if (extras.some((item) => item.status === "rejected")) showToast("删除记录已读取，部分健康设置加载失败");
}

function refreshDeletedScopeOptions() {
  const select = el("runNowVpsInput");
  if (!select || select.tagName !== "SELECT") return;
  const previous = select.value || "";
  const aliases = (state.overview?.vpsList || [])
    .map((vps) => String(vps.alias || vps.id || "").trim())
    .filter(Boolean);
  select.innerHTML = [
    `<option value="">全部 VPS</option>`,
    ...aliases.map((alias) => `<option value="${escapeHtml(alias)}">${escapeHtml(alias)}</option>`),
  ].join("");
  if (previous && aliases.includes(previous)) {
    select.value = previous;
  }
}

function getFilteredDeletedRecords() {
  const alias = el("deletedFilterAlias")?.value.trim().toLowerCase() || "";
  const ip = el("deletedFilterIp")?.value.trim().toLowerCase() || "";
  const group = el("deletedFilterGroup")?.value.trim().toLowerCase() || "";
  const keywordRaw = el("deletedFilterKeyword")?.value.trim() || "";
  const keywordQueries = parseOutboundFilterQueries(keywordRaw);
  const statusFilter = el("deletedFilterStatus")?.value || "";
  return state.deleted.filter((item) => {
    if (alias && !String(item.vps_alias || "").toLowerCase().includes(alias)) return false;
    if (ip && !String(item.vps_ip || "").toLowerCase().includes(ip)) return false;
    if (group && !String(item.node_group || "").toLowerCase().includes(group)) return false;
    if (keywordQueries.length) {
      const outbounds = Array.isArray(item?.config_json?.outbounds) ? item.config_json.outbounds : [];
      const outboundObj =
        outbounds.find((o) => o && !["direct", "block", "dns"].includes(String(o.type || "").toLowerCase()) && o.server) ||
        outbounds[0] ||
        {};
      const outboundText = deletedOutboundText(item).toLowerCase();
      const tag = String(item.node_tag || item.filename || "").toLowerCase();
      const port = String(deletedInboundPort(item) || "").toLowerCase();
      const blob = `${outboundText} ${tag} ${port}`;
      const isBatch = keywordQueries.length > 1;
      const endpoint = {
        host: outboundObj.server,
        port: outboundObj.server_port,
        user: outboundObj.username,
        pass: outboundObj.password,
        tag: item.node_tag || item.filename,
      };
      if (!keywordQueries.some((q) => endpointMatchesSocks5Query(endpoint, blob, q, isBatch))) {
        return false;
      }
    }
    if (statusFilter) {
      const res = state.deletedLatencyResults.get(item.id);
      if (statusFilter === "ok" && !res?.success) return false;
      if (statusFilter === "fail" && (!res || res.testing || res.success)) return false;
      if (statusFilter === "untested" && res && !res.testing) return false;
    }
    return true;
  });
}

function deletedInboundPort(item) {
  if (Number(item?.inbound_port) > 0) return Number(item.inbound_port);
  const inbound = item?.config_json?.inbounds?.[0];
  return Number(inbound?.listen_port) || 0;
}

function deletedOutboundHost(item) {
  const outbounds = Array.isArray(item?.config_json?.outbounds) ? item.config_json.outbounds : [];
  const outbound =
    outbounds.find((o) => o && !["direct", "block", "dns"].includes(String(o.type || "").toLowerCase()) && o.server) ||
    outbounds[0] ||
    {};
  return String(outbound.server || "").trim();
}

let lastDeletedSelectedId = null;

function renderDeleted() {
  const filtered = getFilteredDeletedRecords();
  const pages = Math.max(1, Math.ceil(filtered.length / state.deletedPageSize));
  if (state.deletedPage > pages) state.deletedPage = pages;
  const start = (state.deletedPage - 1) * state.deletedPageSize;
  const pageItems = filtered.slice(start, start + state.deletedPageSize);

  let okCount = 0;
  let failCount = 0;
  for (const item of filtered) {
    const res = state.deletedLatencyResults.get(item.id);
    if (!res || res.testing) continue;
    if (res.success) okCount++;
    else failCount++;
  }

  const rows = pageItems.map((item) => {
    const latency = state.deletedLatencyResults.get(item.id);
    const outboundText = deletedOutboundText(item);
    const outboundHost = deletedOutboundHost(item);
    const port = deletedInboundPort(item);
    const proto = deletedProtocol(item);
    const protoPort = port > 0 ? `:${port}` : "";
    const statusClass = latency?.success ? "status-ok" : latency && !latency.testing ? "status-fail" : "muted";
    return `<tr>
      <td><input type="checkbox" class="deleted-select" data-id="${item.id}" ${state.deletedSelected.has(item.id) ? "checked" : ""}></td>
      <td class="deleted-time" title="${escapeHtml(item.deleted_at || "-")}">${escapeHtml(item.deleted_at || "-")}</td>
      <td title="${escapeHtml(item.vps_alias || "-")}">${escapeHtml(item.vps_alias || "-")}</td>
      <td class="code" title="${escapeHtml(item.vps_ip || "-")}">${escapeHtml(item.vps_ip || "-")}</td>
      <td title="${escapeHtml(item.node_group || "-")}">${escapeHtml(item.node_group || "-")}</td>
      <td title="${escapeHtml(item.node_tag || item.filename || "-")}">${escapeHtml(item.node_tag || item.filename || "-")}</td>
      <td><span class="badge">${escapeHtml(proto)}</span>${protoPort ? ` <span class="code">${escapeHtml(protoPort)}</span>` : ""}</td>
      <td class="${outboundText ? "copy-cell" : "muted"}" data-copy="${escapeHtml(outboundText)}" title="${escapeHtml(outboundText ? `点击复制：${outboundText}` : "直连 / 无落地代理")}">${escapeHtml(outboundHost || "无")}</td>
      <td class="${statusClass}" title="${escapeHtml(latency?.message || "")}"><button class="link-btn deleted-test-one ${statusClass}" type="button" data-id="${escapeHtml(item.id)}">${escapeHtml(latencyText(latency, Boolean(outboundText)))}</button></td>
      <td><div class="actions deleted-row-actions">
        <button class="btn small secondary" type="button" data-deleted-action="detail" data-id="${escapeHtml(item.id)}">详情</button>
        <button class="btn small success" type="button" data-deleted-action="restore" data-id="${escapeHtml(item.id)}">恢复</button>
        <button class="btn small danger-soft" type="button" data-deleted-action="delete" data-id="${escapeHtml(item.id)}">删除</button>
      </div></td>
    </tr>`;
  }).join("");

  const tbody = el("deletedRows");
  const tableCard = tbody?.closest(".deleted-table-card") || tbody?.closest(".table-card");
  const scrollTop = tableCard?.scrollTop || 0;
  if (tbody) {
    tbody.innerHTML = rows || `<tr><td colspan="10" class="muted center">暂无匹配的删除记录</td></tr>`;
    if (tableCard) tableCard.scrollTop = scrollTop;
  }

  const statSuffix = okCount || failCount ? `（正常 ${okCount} · 失败 ${failCount}）` : "";
  setText("deletedSummaryText", `共 ${filtered.length} 条，当前页 ${pageItems.length} 条${statSuffix}`);
  setText("deletedPageText", `第 ${state.deletedPage} / ${pages} 页`);
  el("deletedPrevPageBtn").disabled = state.deletedPage <= 1;
  el("deletedNextPageBtn").disabled = state.deletedPage >= pages;
  const testPageBtn = el("testPageDeletedOutboundBtn");
  if (testPageBtn && !state.deletedTesting) {
    testPageBtn.disabled = pageItems.length === 0;
  }
  wireDeletedTable();
  updateDeletedSelectionState(filtered);
}

function deletedProtocol(item) {
  const inbounds = item.config_json?.inbounds;
  return inbounds?.[0]?.type || "-";
}

function deletedOutboundText(item) {
  const outbounds = Array.isArray(item.config_json?.outbounds) ? item.config_json.outbounds : [];
  const outbound =
    outbounds.find((o) => o && !["direct", "block", "dns"].includes(String(o.type || "").toLowerCase()) && o.server) ||
    outbounds[0] ||
    {};
  return formatSocks5Endpoint(
    outbound.server,
    outbound.server_port || outbound.port,
    outbound.username,
    outbound.password,
  );
}

function latencyText(result, hasOutbound = true) {
  if (!result) return hasOutbound ? "点击检测" : "无落地";
  if (result.testing) return "检测中...";
  if (result.success) {
    const ms = Number.isFinite(result.urlLatency) && result.urlLatency > 0
      ? result.urlLatency
      : Number.isFinite(result.latency)
        ? result.latency
        : 0;
    const country = result.country ? ` · ${result.country}` : "";
    return ms > 0 ? `${ms} ms${country}` : `正常${country}`;
  }
  return result.message || "失败";
}

function wireDeletedTable() {
  const tbody = el("deletedRows");
  if (!tbody) return;
  tbody.onchange = (event) => {
    const input = event.target.closest(".deleted-select");
    if (!input) return;
    const id = Number(input.dataset.id);
    if (input.checked) state.deletedSelected.add(id);
    else state.deletedSelected.delete(id);
    lastDeletedSelectedId = id;
    updateDeletedSelectionState();
  };
  tbody.onclick = (event) => {
    const input = event.target.closest(".deleted-select");
    if (input) {
      const id = Number(input.dataset.id);
      if (event.shiftKey && lastDeletedSelectedId !== null && lastDeletedSelectedId !== id) {
        const allInputs = Array.from(tbody.querySelectorAll(".deleted-select"));
        const lastIdx = allInputs.findIndex((elItem) => Number(elItem.dataset.id) === lastDeletedSelectedId);
        const currIdx = allInputs.findIndex((elItem) => Number(elItem.dataset.id) === id);
        if (lastIdx !== -1 && currIdx !== -1) {
          const [sIdx, eIdx] = [Math.min(lastIdx, currIdx), Math.max(lastIdx, currIdx)];
          for (let i = sIdx; i <= eIdx; i++) {
            const target = allInputs[i];
            const tId = Number(target.dataset.id);
            target.checked = input.checked;
            if (input.checked) state.deletedSelected.add(tId);
            else state.deletedSelected.delete(tId);
          }
          updateDeletedSelectionState();
        }
      }
      lastDeletedSelectedId = id;
      return;
    }
    const copyCell = event.target.closest(".copy-cell");
    if (copyCell) {
      const val = copyCell.dataset.copy || "";
      copyText(val, val ? `已复制落地：${val}` : "落地信息已复制");
      return;
    }
    const testOneBtn = event.target.closest(".deleted-test-one");
    if (testOneBtn) {
      const id = Number(testOneBtn.dataset.id);
      const item = state.deleted.find((r) => r.id === id);
      if (item) runDeletedOutboundsTest([item]);
      return;
    }
    const button = event.target.closest("button[data-deleted-action]");
    if (!button) return;
    const id = Number(button.dataset.id);
    if (button.dataset.deletedAction === "detail") showDeletedDetail(id);
    else if (button.dataset.deletedAction === "restore") restoreDeleted(id);
    else if (button.dataset.deletedAction === "delete") deleteSingleDeleted(id);
  };
}

function updateDeletedSelectionState(filteredList = null) {
  setText("deletedSelectedCount", state.deletedSelected.size);
  ["copyDeletedOutboundBtn", "testDeletedOutboundBtn", "batchRestoreDeletedBtn", "batchDeleteDeletedBtn"].forEach((id) => {
    const button = el(id);
    if (button) button.disabled = state.deletedSelected.size === 0 || Boolean(state.deletedTesting && id === "testDeletedOutboundBtn");
  });
  const clearBtn = el("clearDeletedSelectionBtn");
  if (clearBtn) clearBtn.disabled = state.deletedSelected.size === 0;
  const filtered = Array.isArray(filteredList) ? filteredList : getFilteredDeletedRecords();
  const selectAll = el("selectAllDeletedInput");
  if (selectAll) {
    selectAll.checked = filtered.length > 0 && filtered.every((item) => state.deletedSelected.has(item.id));
  }
}

function showDeletedDetail(id) {
  const item = state.deleted.find((record) => record.id === id);
  if (!item) return;
  showDetail(`删除记录详情：${item.node_tag || item.filename || id}`, {
    记录ID: item.id,
    删除时间: item.deleted_at || "-",
    所属VPS: `${item.vps_alias || "-"} (${item.vps_ip || "-"})`,
    节点组: item.node_group || "-",
    节点标签: item.node_tag || item.filename || "-",
    协议与入站端口: `${deletedProtocol(item)} :${deletedInboundPort(item) || "-"}`,
    完整落地代理: deletedOutboundText(item) || "直连 / 无落地代理",
    节点原始配置: item.config_json || {},
  });
}

function copySelectedDeletedOutbounds() {
  const seen = new Set();
  const lines = [];
  for (const item of state.deleted) {
    if (!state.deletedSelected.has(item.id)) continue;
    const text = deletedOutboundText(item);
    if (text && !seen.has(text)) {
      seen.add(text);
      lines.push(text);
    }
  }
  copyText(lines.join("\n"), lines.length ? `已复制 ${lines.length} 条去重落地 SOCKS5` : "所选记录无落地代理信息");
}

async function runDeletedOutboundsTest(items) {
  if (!Array.isArray(items) || !items.length) return showToast("没有可检测的记录");
  if (state.deletedTesting) return showToast("正在执行落地检测，请稍候或点击停止");

  const lineToIds = new Map();
  let noOutboundCount = 0;
  for (const item of items) {
    const text = deletedOutboundText(item);
    if (!text) {
      state.deletedLatencyResults.set(item.id, { success: false, message: "直连/无落地" });
      noOutboundCount++;
      continue;
    }
    state.deletedLatencyResults.set(item.id, { testing: true });
    const list = lineToIds.get(text) || [];
    list.push(item.id);
    lineToIds.set(text, list);
  }
  renderDeleted();
  const uniqueLines = Array.from(lineToIds.keys());
  if (!uniqueLines.length) {
    showToast(`所选 ${noOutboundCount} 条均为直连/无落地节点`);
    return;
  }

  state.deletedTesting = true;
  const pageBtn = el("testPageDeletedOutboundBtn");
  const selBtn = el("testDeletedOutboundBtn");
  const cancelBtn = el("cancelDeletedTestBtn");
  const oldPageText = pageBtn?.textContent || "检测当页落地";
  if (pageBtn) {
    pageBtn.disabled = true;
    pageBtn.textContent = `检测中 0/${uniqueLines.length}`;
  }
  if (selBtn) selBtn.disabled = true;
  if (cancelBtn) cancelBtn.classList.remove("hidden");

  let finishedLines = 0;
  let renderTimer = null;
  const scheduleRender = () => {
    if (renderTimer) return;
    renderTimer = setTimeout(() => {
      renderTimer = null;
      renderDeleted();
    }, 80);
  };

  EventsOff("proxy:item");
  EventsOn("proxy:item", (resItem) => {
    const lineKey = String(resItem?.line || "").trim();
    const targetIds = lineToIds.get(lineKey);
    if (targetIds) {
      finishedLines++;
      targetIds.forEach((id) => state.deletedLatencyResults.set(id, resItem));
      if (pageBtn) pageBtn.textContent = `检测中 ${Math.min(finishedLines, uniqueLines.length)}/${uniqueLines.length}`;
      scheduleRender();
    }
  });

  try {
    const response = await api.TestProxyNodes({
      target: "local",
      nodes: uniqueLines.join("\n"),
      concurrency: Math.min(12, Math.max(1, uniqueLines.length)),
    });
    const { items: finalItems } = normalizeProxyDetectResponse(response);
    finalItems.forEach((resItem, idx) => {
      const key = String(resItem?.line || uniqueLines[idx] || "").trim();
      const ids = lineToIds.get(key) || (uniqueLines[idx] ? lineToIds.get(uniqueLines[idx]) : null);
      if (ids) ids.forEach((id) => state.deletedLatencyResults.set(id, resItem));
    });
    // 若用户中途点击了“停止检测”，将仍处于 testing 的项恢复为未检测
    for (const ids of lineToIds.values()) {
      for (const id of ids) {
        if (state.deletedLatencyResults.get(id)?.testing) {
          state.deletedLatencyResults.delete(id);
        }
      }
    }
    let ok = 0;
    let fail = 0;
    for (const item of items) {
      const r = state.deletedLatencyResults.get(item.id);
      if (!r) continue;
      if (r.success) ok++;
      else fail++;
    }
    showToast(`落地检测完成：正常 ${ok} 条，失败 ${fail} 条`);
  } catch (error) {
    for (const ids of lineToIds.values()) {
      for (const id of ids) {
        if (state.deletedLatencyResults.get(id)?.testing) {
          state.deletedLatencyResults.set(id, { success: false, message: frontendErrorMessage(error, "检测失败") });
        }
      }
    }
    showToast(`落地检测异常：${frontendErrorMessage(error, "检测失败")}`);
  } finally {
    EventsOff("proxy:item");
    if (renderTimer) {
      clearTimeout(renderTimer);
      renderTimer = null;
    }
    state.deletedTesting = false;
    if (pageBtn) {
      pageBtn.disabled = false;
      pageBtn.textContent = oldPageText;
    }
    if (cancelBtn) cancelBtn.classList.add("hidden");
    renderDeleted();
  }
}

async function testSelectedDeletedOutbounds() {
  const selected = state.deleted.filter((item) => state.deletedSelected.has(item.id));
  await runDeletedOutboundsTest(selected);
}

async function testPageDeletedOutbounds() {
  const filtered = getFilteredDeletedRecords();
  const start = (state.deletedPage - 1) * state.deletedPageSize;
  const pageItems = filtered.slice(start, start + state.deletedPageSize);
  await runDeletedOutboundsTest(pageItems);
}

function selectDeletedByTestStatus(wantSuccess) {
  const filtered = getFilteredDeletedRecords();
  let matched = 0;
  state.deletedSelected.clear();
  for (const item of filtered) {
    const res = state.deletedLatencyResults.get(item.id);
    if (!res || res.testing) continue;
    if (Boolean(res.success) === wantSuccess) {
      state.deletedSelected.add(item.id);
      matched++;
    }
  }
  renderDeleted();
  if (!matched) {
    showToast(wantSuccess ? "当前列表暂无检测正常的记录，请先点击“检测当页落地”" : "当前列表暂无检测失败的记录");
  } else {
    showToast(`已勾选 ${matched} 条检测${wantSuccess ? "正常" : "失败"}的记录`);
  }
}
function applyRestoredNodes(result, ids) {
  const idSet = new Set(ids || []);
  const restoredCount = Number(result.count || idSet.size || 0);
  state.deleted = state.deleted.filter((item) => !idSet.has(item.id));
  idSet.forEach((id) => {
    state.deletedSelected.delete(id);
    state.deletedLatencyResults.delete(id);
  });
  if (state.overview?.stats) {
    state.overview.stats.nodeCount = Number(state.overview.stats.nodeCount || 0) + restoredCount;
    setText("nodeCount", state.overview.stats.nodeCount);
  }
  const aliases = new Set();
  (result.items || []).forEach((item) => {
    const parts = String(item || "").split("::");
    if (parts[0]) aliases.add(parts[0]);
  });
  if (state.overview?.vpsList) {
    aliases.forEach((alias) => {
      const count = (result.items || []).filter((item) => String(item || "").startsWith(`${alias}::`)).length;
      const vps = state.overview.vpsList.find((item) => (item.alias || item.id) === alias);
      if (vps) vps.nodeCount = Number(vps.nodeCount || 0) + count;
    });
    renderVPS();
  }
  renderDeleted();
  return aliases;
}

async function publishRestoredNodes(result) {
  const aliases = new Set();
  (result.items || []).forEach((item) => {
    const parts = String(item || "").split("::");
    if (parts[0]) aliases.add(parts[0]);
  });
  return Promise.all(Array.from(aliases).map(async (alias) => ({ alias, publish: await api.UploadAllJSON(alias) })));
}

async function restoreDeleted(id) {
  if (!await appConfirm("确认恢复这个节点吗？", "恢复节点")) return;
  const result = await api.RestoreDeletedRecord(id);
  if (!result.success) return showToast(result.message || "恢复失败");
  applyRestoredNodes(result, [id]);
  showToast("本地已恢复，正在发布到 VPS...");
  const publishResults = await publishRestoredNodes(result);
  const failed = publishResults.filter((item) => !item.publish.success);
  if (failed.length) {
    showDetail("恢复发布失败", failed.map((item) => ({ alias: item.alias, result: item.publish })));
    showToast("节点已恢复到本地，但发布到 VPS 失败");
  } else {
    showToast(result.message || "节点已恢复并发布到 VPS");
    for (const item of publishResults) {
      await refreshStatusAfterVpsChange(item.alias);
    }
  }
  await refreshNodesAfterChange();
}
async function batchRestoreDeleted() {
  const ids = Array.from(state.deletedSelected);
  if (!ids.length) return;
  if (!await appConfirm(`确认恢复 ${ids.length} 条记录吗？`, "批量恢复")) return;
  const result = await api.RestoreDeletedRecords(ids);
  if (!result.success) return showToast(result.message || "批量恢复失败");
  applyRestoredNodes(result, ids);
  showToast(`本地已恢复 ${result.count || ids.length} 个节点，正在发布到 VPS...`);
  const publishResults = await publishRestoredNodes(result);
  const failed = publishResults.filter((item) => !item.publish.success);
  if (failed.length) {
    showDetail("恢复发布失败", failed.map((item) => ({ alias: item.alias, result: item.publish })));
    showToast(`已恢复到本地，但 ${failed.length} 台 VPS 发布失败`);
  } else {
    showToast(result.message || "恢复完成并发布到 VPS");
    for (const item of publishResults) {
      await refreshStatusAfterVpsChange(item.alias);
    }
  }
  state.deletedSelected.clear();
  await refreshNodesAfterChange();
}

async function deleteSingleDeleted(id) {
  const item = state.deleted.find((r) => r.id === id);
  const label = item ? `${item.vps_alias || ""} / ${item.node_tag || item.filename || id}` : `#${id}`;
  if (!await appConfirm(`确认永久删除记录「${label}」吗？永久删除后无法恢复。`, "永久删除记录")) return;
  const result = await api.DeleteDeletedRecords([id], "确认删除");
  if (!result?.success) return showToast(result?.message || "永久删除失败");
  state.deleted = state.deleted.filter((r) => r.id !== id);
  state.deletedSelected.delete(id);
  state.deletedLatencyResults.delete(id);
  renderDeleted();
  showToast("记录已永久删除");
}

async function batchDeleteDeleted() {
  const ids = Array.from(state.deletedSelected);
  if (!ids.length) return;
  if (!await appConfirm(`确认永久删除选中的 ${ids.length} 条记录吗？永久删除后无法恢复。`, "批量永久删除")) return;
  const result = await api.DeleteDeletedRecords(ids, "确认删除");
  if (!result?.success) return showToast(result?.message || "批量永久删除失败");
  const idSet = new Set(ids);
  state.deleted = state.deleted.filter((r) => !idSet.has(r.id));
  ids.forEach((id) => {
    state.deletedSelected.delete(id);
    state.deletedLatencyResults.delete(id);
  });
  renderDeleted();
  showToast(`已永久删除 ${result.count || ids.length} 条记录`);
}
async function loadHealth() {
  state.health = await api.GetHealthStatus();
  const rows = state.health.map((item) => `<tr><td>${escapeHtml(item.vps_alias)}</td><td>${escapeHtml(item.vps_ip)}</td><td>${escapeHtml(item.node_group)}</td><td>${escapeHtml(item.node_tag)}</td><td>${escapeHtml(item.inbound_port)}</td><td>${escapeHtml(item.fail_count)}</td><td>${escapeHtml(item.last_checked_at)}</td><td>${escapeHtml(item.last_message)}</td></tr>`).join("");
  el("healthRows").innerHTML = rows || `<tr><td colspan="8" class="muted center">暂无连续失败记录</td></tr>`;
  const healthBtn = el("healthRecordsBtn");
  if (healthBtn) {
    const failTotal = state.health.filter((h) => Number(h.fail_count) > 0).length;
    healthBtn.textContent = failTotal > 0 ? `失败记录 (${failTotal})` : "失败记录";
  }
}
function updateAutoDeleteBadge(settings) {
  const badge = el("autoDeleteStatusBadge");
  const toggleBtn = el("scheduleToggleBtn");
  const enabled = Boolean(settings?.enabled);
  if (badge) {
    badge.className = enabled ? "badge success" : "badge muted";
    badge.textContent = enabled
      ? `已启用 · 每日 ${settings.check_time || "03:00"} · 连续失败 ${settings.failure_days || 3} 次移入回收`
      : "定时未启用";
  }
  if (toggleBtn) {
    toggleBtn.textContent = enabled ? "停用定时" : "启用定时";
  }
}
async function loadAutoDeleteSettings() {
  const settings = await api.GetAutoDeleteSettings();
  el("autoEnabled").value = settings.enabled ? "1" : "0";
  el("autoFailureDays").value = settings.failure_days || 3;
  el("autoCheckTime").value = settings.check_time || "03:00";
  el("autoConcurrency").value = settings.concurrency || 10;
  el("autoTimezone").value = settings.timezone || "Asia/Shanghai";
  updateAutoDeleteBadge(settings);
}
async function saveAutoDeleteSettings() {
  const settings = await api.SaveAutoDeleteSettings({ enabled: el("autoEnabled").value === "1", failure_days: Number(el("autoFailureDays").value || 3), check_time: el("autoCheckTime").value, timezone: el("autoTimezone").value || "Asia/Shanghai", concurrency: Number(el("autoConcurrency").value || 10) });
  el("autoEnabled").value = settings.enabled ? "1" : "0";
  el("autoFailureDays").value = settings.failure_days || 3;
  el("autoCheckTime").value = settings.check_time || "03:00";
  el("autoConcurrency").value = settings.concurrency || 10;
  el("autoTimezone").value = settings.timezone || "Asia/Shanghai";
  updateAutoDeleteBadge(settings);
  showToast("自动删除设置已保存");
}
async function runAutoDelete() {
  const alias = el("runNowVpsInput")?.value.trim() || "";
  const scope = alias ? `VPS：${alias}` : "全部 VPS";
  if (!await appConfirm(`立即执行会检测 ${scope}，失败节点会转入删除记录并从本地节点列表移除。确认继续吗？`, "立即执行自动删除")) return;
  const button = el("runAutoDeleteBtn");
  const oldText = button.textContent;
  button.disabled = true;
  button.textContent = "执行中";
  try {
    const result = await api.RunAutoDeleteCheck(alias);
    showToast(result.message);
    await loadOverview();
    await loadDeleted();
  } finally {
    button.disabled = false;
    button.textContent = oldText;
  }
}
async function clearHealth() {
  const text = await appPrompt("输入“确认清空”以清空健康记录", "清空健康记录");
  if (!text) return;
  const count = await api.ClearHealthStatus(text);
  showToast(`已清空 ${count} 条`);
  await loadHealth();
}

document.querySelectorAll(".nav-item").forEach((btn) => btn.addEventListener("click", () => setView(btn.dataset.view)));
setupFilterCombos();
setupMiddleHistoryCombos();
setupPasswordEyeBoxes();
on("reloadBtn", "click", refreshAllStatus);
on("addVpsBtn", "click", () => openModal());
on("vpsCountryFilter", "change", renderVPS);
on("closeModalBtn", "click", closeModal);
on("cancelModalBtn", "click", closeModal);
on("saveVpsBtn", "click", saveVPS);
on("vpsAuthMethod", "change", refreshVpsAuthFields);
on("nodeAliasFilter", "change", loadNodes);
const renderNodesDebounced = debounce(renderNodes, 120);
setupNodeOutboundBatchFilter();
["nodeAliasText", "nodeVpsIpSearch", "nodeGroupSearch", "nodeSearch", "nodePortSearch"].forEach((id) => on(id, "input", () => {
  if (id === "nodeSearch") syncNodeOutboundBatchUI(null, true);
  state.nodePage = 1;
  renderNodesDebounced();
}));
on("nodeSearchBtn", "click", () => { state.nodePage = 1; renderNodes(); });
on("nodeClearBtn", "click", () => {
  ["nodeAliasText", "nodeVpsIpSearch", "nodeGroupSearch", "nodePortSearch"].forEach((id) => { if (el(id)) el(id).value = ""; });
  setNodeOutboundFilterValue("", false);
  closeNodeBatchPopover();
  state.nodePage = 1;
  loadNodes();
});
on("queryAllOutboundBtn", "click", queryVisibleOutbounds);
on("selectAllNodesInput", "change", () => {
  const isChecked = el("selectAllNodesInput").checked;
  const filtered = currentFilteredNodes();
  if (isChecked) {
    filtered.forEach((node) => state.nodeSelected.add(nodeKey(node)));
  } else {
    filtered.forEach((node) => state.nodeSelected.delete(nodeKey(node)));
  }
  document.querySelectorAll(".node-select").forEach((input) => {
    input.checked = isChecked;
  });
  updateNodeSelectionState();
});
on("batchDeleteNodesBtn", "click", batchDeleteSelectedNodes);
on("batchForceDeleteNodesBtn", "click", batchForceDeleteSelectedNodes);
on("batchCopyLinksBtn", "click", batchCopySelectedLinks);
on("batchExportDocBtn", "click", batchExportSelectedDocs);
on("batchRulesBtn", "click", openBatchRules);
on("clearNodeSelectionBtn", "click", () => { state.nodeSelected.clear(); renderNodes(); });
on("nodePrevPageBtn", "click", () => { if (state.nodePage > 1) { state.nodePage -= 1; renderNodes(); } });
on("nodeNextPageBtn", "click", () => { state.nodePage += 1; renderNodes(); });
on("nodePageSize", "change", () => { state.nodePageSize = Number(el("nodePageSize").value || 100); state.nodePage = 1; renderNodes(); });
on("backupAliasFilter", "change", () => {
  state.backupActionId += 1;
  clearBackupPreview();
  loadBackups();
});
on("backupNowBtn", "click", backupNow);
on("restoreJsonBtn", "click", restoreJsonFromNodes);
on("refreshBackupsBtn", "click", loadBackups);
on("closeBackupModalBtn", "click", closeBackupModal);
on("closeBackupModalBtn2", "click", closeBackupModal);
on("tcpTestBtn", "click", testTCP);
on("proxyBatchBtn", "click", testProxyNodes);
on("cancelProxyBtn", "click", cancelProxyDetect);
on("proxyTargetOptions", "change", syncProxyTargetSelection);
on("proxyTargetPreset", "change", (e) => {
  const isCustom = e.target.value === "custom";
  const customInput = el("proxyCustomUrl");
  if (customInput) {
    customInput.classList.toggle("hidden", !isCustom);
    if (isCustom) customInput.focus();
  }
});
on("proxyFilterAll", "click", () => setProxyFilter("all"));
on("proxyFilterOk", "click", () => setProxyFilter("ok"));
on("proxyFilterFail", "click", () => setProxyFilter("fail"));
on("copyProxyOkBtn", "click", copyProxyOkNodes);
on("exportProxyTxtBtn", "click", exportProxyTxt);
on("exportProxyExcelBtn", "click", exportProxyExcel);
on("clearProxyBtn", "click", () => {
  state.proxyRunId += 1;
  el("proxyNodes").value = "";
  el("tcpResult").textContent = "暂无结果";
  const progressBox = el("proxyProgressBox");
  if (progressBox) progressBox.classList.add("hidden");
  renderProxyResults([]);
});
on("convertMiddleBtn", "click", convertMiddleAcceleration);
on("clearMiddleBtn", "click", clearMiddleAcceleration);
on("copyMiddleBtn", "click", () => copyText(el("middleOutputText")?.value || "", "中转结果已复制"));
on("exportMiddleBtn", "click", exportMiddleAcceleration);
on("uploadMiddleFileBtn", "click", pickMiddleInputFile);
on("middleInputText", "input", () => {
  state.middleExcelFile = null;
  state.middleExcelExportFile = null;
  state.middleHasCachedExport = false;
  state.middleExcelExportPath = "";
});
on("saveMiddleSettingsBtn", "click", saveMiddleSettings);
on("closeMiddleLogModalBtn", "click", closeMiddleLog);
on("closeMiddleLogModalBtn2", "click", closeMiddleLog);
on("addNodeGroupBtn", "click", () => { addNodeGroupCard(defaultNodeGroupName()); refreshNodeStartPort(); });
on("nodeAddMode", "change", refreshAddNodeMode);
on("nodeBatchGroupsText", "input", () => refreshNodeStartPort());
on("nodeStartPort", "input", () => { if (el("nodeStartPort")) el("nodeStartPort").dataset.autoValue = ""; });
on("nodeOutboundProtocol", "change", () => {
  document.querySelectorAll(".node-group-outbound-input").forEach((input) => { input.placeholder = nodeOutboundPlaceholder(); });
  refreshNodeStartPort();
});
on("nodeInboundProtocol", "change", () => {
  refreshInboundProtocolUI();
});
on("nodeRealityEnabled", "change", refreshInboundProtocolUI);
on("closeNodeModalBtn", "click", closeNodeModal);
on("cancelNodeModalBtn", "click", closeNodeModal);
on("saveNodeBtn", "click", saveNode);
on("viewNodeSaveResultBtn", "click", () => viewGeneratedNodes(el("viewNodeSaveResultBtn")?.dataset.alias || ""));
on("closeMultiIpNodeModalBtn", "click", closeMultiIpNodeModal);
on("cancelMultiIpNodeModalBtn", "click", closeMultiIpNodeModal);
on("saveMultiIpNodeBtn", "click", saveMultiIPNode);
on("viewMultiIpResultBtn", "click", () => viewGeneratedNodes(el("viewMultiIpResultBtn")?.dataset.alias || ""));
on("multiIpInboundProtocol", "change", refreshMultiIpProtocolUI);
on("closeModifyModalBtn", "click", closeModifyModal);
on("cancelModifyModalBtn", "click", closeModifyModal);
async function previewModifyOutbound() {
  const alias = el("modifyAlias")?.value || "";
  const lines = el("modifyOutboundLines")?.value || "";
  const box = el("modifyPreviewBox");
  if (!alias || !lines.trim()) return showToast("请先输入要替换的落地配置");
  try {
    const filenames = Array.isArray(state.modifyTargetFilenames) ? state.modifyTargetFilenames : [];
    const res = await api.PreviewModifyNodeOutbounds(alias, filenames, lines, "socks");
    if (box) {
      box.classList.remove("hidden");
      if (!res?.success) {
        box.textContent = res?.message || "未匹配到可修改节点";
      } else {
        const previewLines = [res.message, ...(res.changes || []).map((c) => `• ${c.tag} (:${c.port})  ${c.oldOutbound}  →  ${c.newOutbound}`)];
        box.textContent = previewLines.join("\n");
      }
    }
  } catch (err) {
    showToast(`预览失败：${err?.message || err}`);
  }
}

on("previewModifyBtn", "click", previewModifyOutbound);
on("saveModifyBtn", "click", saveModifyOutbound);
on("modifyOutboundLines", "input", updateModifyLinesCount);
on("closeBatchRuleModalBtn", "click", closeBatchRules);
on("cancelBatchRuleModalBtn", "click", closeBatchRules);
on("batchRuleName", "change", refreshBatchRulePreview);
on("applyBatchRuleBtn", "click", applyBatchRules);
on("debugPingBtn", "click", () => runDebug("ping"));
on("debugMtrBtn", "click", () => runDebug("mtr"));
on("debugPortBtn", "click", () => runDebug("port"));
on("debugDnsBtn", "click", () => runDebug("dns"));
on("debugExitIpBtn", "click", () => runDebug("exitip"));
on("debugIperfBtn", "click", () => runDebug("iperf3"));
on("debugIperfCurrent", "change", () => updateDebugIperfTargetOptions(el("debugIperfCurrent")?.value || ""));
document.querySelectorAll("#debugModal .debug-tab").forEach((btn, index) => {
  btn.addEventListener("click", () => setDebugTab(index === 1 ? "iperf3" : "basic"));
});
on("closeDebugModalBtn", "click", closeDebugModal);
on("closeDebugModalBtn2", "click", closeDebugModal);
on("debugClearBtn", "click", () => {
  el("debugResult").textContent = "等待操作...";
  setText("debugSummary", "选择功能后会在这里显示中文说明。");
  setText("debugAnalysis", "MTR 开始后，这里显示简短结论：路径、最终延迟、丢包和异常点。");
});
on("addRecordBtn", "click", () => openRecordModal());
on("closeRecordModalBtn", "click", closeRecordModal);
on("cancelRecordModalBtn", "click", closeRecordModal);
on("saveRecordBtn", "click", saveRecord);
on("searchConnectionBtn", "click", loadConnections);
on("importConnectionBtn", "click", importConnections);
on("exportConnectionBtn", "click", exportConnections);
on("clearConnectionBtn", "click", clearConnections);
on("saveRuleBtn", "click", saveRule);
on("applyRuleBtn", "click", applyRule);
const renderDeletedDebounced = debounce(() => {
  state.deletedPage = 1;
  renderDeleted();
}, 120);
["deletedFilterAlias", "deletedFilterIp", "deletedFilterGroup", "deletedFilterKeyword"].forEach((id) =>
  on(id, "input", renderDeletedDebounced),
);
on("deletedFilterStatus", "change", () => {
  state.deletedPage = 1;
  renderDeleted();
});
on("reloadDeletedBtn", "click", () => { state.deletedPage = 1; renderDeleted(); });
on("resetDeletedBtn", "click", () => {
  ["deletedFilterAlias", "deletedFilterIp", "deletedFilterGroup", "deletedFilterKeyword", "deletedFilterStatus"].forEach((id) => {
    if (el(id)) el(id).value = "";
  });
  state.deletedPage = 1;
  renderDeleted();
});
on("refreshDeletedBtn", "click", loadDeleted);
on("saveAutoDeleteBtn", "click", saveAutoDeleteSettings);
on("toggleAutoSettingsBtn", "click", () => {
  const panel = el("deletedAutoSettingsBody");
  const btn = el("toggleAutoSettingsBtn");
  if (!panel) return;
  const hidden = panel.classList.toggle("hidden");
  if (btn) btn.setAttribute("aria-expanded", hidden ? "false" : "true");
});
on("scheduleToggleBtn", "click", async () => {
  el("autoEnabled").value = el("autoEnabled").value === "1" ? "0" : "1";
  await saveAutoDeleteSettings();
});
on("healthRecordsBtn", "click", async () => { await loadHealth(); el("healthModal").classList.remove("hidden"); });
on("runAutoDeleteBtn", "click", runAutoDelete);
on("clearHealthBtn", "click", clearHealth);
on("closeHealthModalBtn", "click", () => el("healthModal").classList.add("hidden"));
on("closeDetailModalBtn", "click", closeDetail);
on("closeQrModalBtn", "click", closeQrModal);
on("closeQrModalBtn2", "click", closeQrModal);
on("copyQrLinkBtn", "click", copyQrLink);
on("closeToastBtn", "click", () => closeToast(false));
on("toastOkBtn", "click", () => closeToast(true));
on("exportDetailLogBtn", "click", exportDetailLog);
on("copyDetailJsonBtn", "click", copyDetailJson);
on("formatDetailJsonBtn", "click", formatDetailJson);
on("checkDetailJsonBtn", "click", checkDetailJsonDryRun);
on("editDetailJsonBtn", "click", enableDetailJsonEdit);
on("saveDetailJsonBtn", "click", saveDetailJson);
on("confirmCloseBtn", "click", () => closeConfirmModal(false));
on("confirmCancelBtn", "click", () => closeConfirmModal(false));
on("confirmOkBtn", "click", () => {
  const input = el("confirmInput");
  closeConfirmModal(!input || input.classList.contains("hidden") ? true : input.value);
});
el("confirmModal")?.addEventListener("click", (event) => {
  if (event.target === el("confirmModal")) closeConfirmModal(false);
});
el("confirmInput")?.addEventListener("keydown", (event) => {
  if (event.key === "Enter") {
    event.preventDefault();
    el("confirmOkBtn")?.click();
  }
});
on("selectAllDeletedInput", "change", () => {
  const checked = Boolean(el("selectAllDeletedInput")?.checked);
  const filtered = getFilteredDeletedRecords();
  filtered.forEach((item) => {
    if (checked) state.deletedSelected.add(item.id);
    else state.deletedSelected.delete(item.id);
  });
  document.querySelectorAll(".deleted-select").forEach((input) => {
    input.checked = state.deletedSelected.has(Number(input.dataset.id));
  });
  updateDeletedSelectionState(filtered);
});
on("clearDeletedSelectionBtn", "click", () => {
  state.deletedSelected.clear();
  document.querySelectorAll(".deleted-select").forEach((input) => { input.checked = false; });
  updateDeletedSelectionState();
});
on("testPageDeletedOutboundBtn", "click", testPageDeletedOutbounds);
on("cancelDeletedTestBtn", "click", () => {
  if (typeof api.CancelProxyDetect === "function") api.CancelProxyDetect();
});
on("selectOkDeletedBtn", "click", () => selectDeletedByTestStatus(true));
on("selectFailDeletedBtn", "click", () => selectDeletedByTestStatus(false));
on("copyDeletedOutboundBtn", "click", copySelectedDeletedOutbounds);
on("testDeletedOutboundBtn", "click", testSelectedDeletedOutbounds);
on("batchRestoreDeletedBtn", "click", batchRestoreDeleted);
on("batchDeleteDeletedBtn", "click", batchDeleteDeleted);
on("deletedPrevPageBtn", "click", () => { if (state.deletedPage > 1) { state.deletedPage -= 1; renderDeleted(); } });
on("deletedNextPageBtn", "click", () => { state.deletedPage += 1; renderDeleted(); });
on("deletedPageSize", "change", () => { state.deletedPageSize = Number(el("deletedPageSize").value || 100); state.deletedPage = 1; renderDeleted(); });
on("closeTrafficModalBtn", "click", closeTrafficModal);
on("closeTrafficModalBtn2", "click", closeTrafficModal);
on("refreshTrafficBtn", "click", refreshTrafficRank);
on("initTrafficCounterBtn", "click", initTrafficCounterForModal);
on("trafficAutoRefresh", "change", () => {
  if (trafficAutoTimer) { window.clearInterval(trafficAutoTimer); trafficAutoTimer = 0; }
  if (el("trafficAutoRefresh")?.checked) {
    trafficAutoTimer = window.setInterval(() => {
      if (!el("trafficModal")?.classList.contains("hidden")) refreshTrafficRank().catch(() => {});
    }, 3000);
  }
});
el("toast")?.addEventListener("click", (event) => {
  if (event.target === el("toast")) closeToast();
});
document.addEventListener("keydown", (event) => {
  if (event.key !== "Escape") return;
  if (!el("toast")?.classList.contains("hidden")) {
    closeToast();
    return;
  }
  if (!el("confirmModal")?.classList.contains("hidden")) {
    closeConfirmModal(false);
    return;
  }
  if (!el("portLimitModal")?.classList.contains("hidden") && !portLimitState.busy) {
    closePortLimitModal();
  }
});
document.querySelectorAll("#trafficModal .traffic-tabs .debug-tab").forEach((btn, index) => {
  btn.addEventListener("click", () => setTrafficMode(index === 1 ? "total" : "realtime"));
});
document.querySelectorAll(".segment").forEach((btn) => {
  btn.addEventListener("click", async () => {
    state.trafficLimit = Number(btn.dataset.limit || 10);
    document.querySelectorAll(".segment").forEach((item) => item.classList.toggle("active", item === btn));
    if (state.trafficData) renderTrafficRows();
    else await refreshTrafficRank();
  });
});

on("closeSingboxLogModalBtn", "click", closeSingboxLogModal);
on("closeSingboxLogModalBtn2", "click", closeSingboxLogModal);
on("refreshSingboxLogBtn", "click", () => refreshSingboxLog(false));
on("singboxLogLevel", "change", renderSingboxLogText);
on("diagnoseSingboxLogBtn", "click", diagnoseSingboxLogWithAI);
on("singboxLogAutoRefresh", "change", () => {
  if (singboxLogAutoTimer) { window.clearInterval(singboxLogAutoTimer); singboxLogAutoTimer = 0; }
  if (el("singboxLogAutoRefresh")?.checked) {
    singboxLogAutoTimer = window.setInterval(() => {
      if (!el("singboxLogModal")?.classList.contains("hidden")) refreshSingboxLog(true).catch(() => {});
    }, 3000);
  }
});
on("copySingboxLogBtn", "click", copySingboxLog);
on("clearSingboxLogBtn", "click", clearSingboxLogView);
on("singboxLogAlias", "change", refreshSingboxLog);
on("singboxLogLines", "change", refreshSingboxLog);

on("closePortLimitModalBtn", "click", closePortLimitModal);
on("closePortLimitModalBtn2", "click", closePortLimitModal);
on("plInstallBtn", "click", installPortLimitFromModal);
on("plStartServiceBtn", "click", startPortLimitServiceFromModal);
on("plRecheckBtn", "click", () => refreshPortLimitState(false));
on("plRefreshBtn", "click", () => refreshPortLimitState(true));
on("plUpgradeBtn", "click", upgradePortLimitFromModal);
on("plUninstallBtn", "click", uninstallPortLimitFromModal);
on("plPauseToggleBtn", "click", () => {
  const enabled = Boolean(portLimitState.status?.config?.enabled);
  runPortLimitAction({ action: enabled ? "pause" : "resume" });
});
on("plAutoRefresh", "change", () => {
  if (el("plAutoRefresh")?.checked) {
    schedulePortLimitAutoRefresh(150);
  } else {
    stopPortLimitAutoRefresh(false);
  }
});
document.querySelectorAll("#plTabs .debug-tab").forEach((btn) => {
  btn.addEventListener("click", () => plSetTab(btn.dataset.plTab || "ports"));
});
el("plCustomRuleDrawer")?.addEventListener("toggle", () => {
  portLimitState.drawerTouched = true;
});
on("plSetPortBtn", "click", () => {
  const port = Number(el("plSinglePort")?.value || 0);
  const rateText = String(el("plSingleRate")?.value || "").trim();
  if (!port || port < 1 || port > 65535) return plShowFeedback("请输入有效的端口号（1-65535）", true);
  if (!rateText) return plShowFeedback("请输入限速值（如 50、20Mbps、5MB/s 或 0 表示不限速）", true);
  runPortLimitAction({ action: "set_port", port, rate_text: rateText });
});
on("plClearPortBtn", "click", () => {
  const port = Number(el("plSinglePort")?.value || 0);
  if (!port || port < 1 || port > 65535) return plShowFeedback("请输入要恢复默认的端口号", true);
  runPortLimitAction({ action: "clear_port", port, port_start: port, port_end: port });
});
on("plSetRangeBtn", "click", () => {
  const start = Number(el("plRangeStart")?.value || 0);
  const end = Number(el("plRangeEnd")?.value || 0);
  const rateText = String(el("plRangeRate")?.value || "").trim();
  if (!start || !end || start < 1 || end > 65535) return plShowFeedback("请输入有效的起始和结束端口", true);
  if (!rateText) return plShowFeedback("请输入批量限速值（0 表示不限速）", true);
  runPortLimitAction({ action: "set_range", port_start: start, port_end: end, rate_text: rateText });
});
on("plClearRangeBtn", "click", () => {
  const start = Number(el("plRangeStart")?.value || 0);
  const end = Number(el("plRangeEnd")?.value || 0);
  if (!start || !end || start < 1 || end > 65535) return plShowFeedback("请输入要清除规则的端口段", true);
  runPortLimitAction({ action: "clear_port", port_start: start, port_end: end });
});
on("plClearAllBtn", "click", async () => {
  const ok = await showConfirmModal("确定清空全部独立端口限速规则，使所有端口恢复全局默认策略吗？", {
    title: "清空独立规则", okText: "确认清空", okClass: "danger",
  });
  if (ok) runPortLimitAction({ action: "clear_all_overrides" });
});
on("plPortFilter", "input", () => { if (portLimitState.status) renderPortLimitPortsTable(portLimitState.status); });
on("plSortByTraffic", "change", () => { if (portLimitState.status) renderPortLimitPortsTable(portLimitState.status); });
el("plPortRows")?.addEventListener("click", (event) => {
  const fillBtn = event.target.closest("[data-pl-fill-port]");
  if (fillBtn) {
    const port = Number(fillBtn.dataset.plFillPort || 0);
    if (!port) return;
    portLimitState.editingPort = port;
    if (portLimitState.status) renderPortLimitPortsTable(portLimitState.status);
    window.requestAnimationFrame(() => {
      const inp = el("plInlineRateInput");
      inp?.focus();
      inp?.select();
    });
    return;
  }
  const saveInlineBtn = event.target.closest("[data-pl-save-inline]");
  if (saveInlineBtn) {
    const port = Number(saveInlineBtn.dataset.plSaveInline || 0);
    const rateText = String(el("plInlineRateInput")?.value || "").trim();
    if (!rateText) {
      plShowFeedback("请输入该端口的限速值（输入 0 表示该端口免限速）", true);
      el("plInlineRateInput")?.focus();
      return;
    }
    portLimitState.editingPort = 0;
    runPortLimitAction({ action: "set_port", port, rate_text: rateText });
    return;
  }
  const cancelInlineBtn = event.target.closest("[data-pl-cancel-inline]");
  if (cancelInlineBtn) {
    portLimitState.editingPort = 0;
    if (portLimitState.status) renderPortLimitPortsTable(portLimitState.status);
    return;
  }
  const unlimitBtn = event.target.closest("[data-pl-unlimit-port]");
  if (unlimitBtn) {
    const port = Number(unlimitBtn.dataset.plUnlimitPort || 0);
    portLimitState.editingPort = 0;
    if (port > 0) runPortLimitAction({ action: "set_port", port, rate_text: "0" });
    return;
  }
  const clearBtn = event.target.closest("[data-pl-clear-port]");
  if (clearBtn) {
    const port = Number(clearBtn.dataset.plClearPort || 0);
    portLimitState.editingPort = 0;
    if (port > 0) runPortLimitAction({ action: "clear_port", port, port_start: port, port_end: port });
  }
});
el("plPortRows")?.addEventListener("keydown", (event) => {
  const inp = event.target.closest("#plInlineRateInput");
  if (!inp) return;
  if (event.key === "Enter") {
    event.preventDefault();
    const port = Number(inp.dataset.plInlinePort || 0);
    const rateText = String(inp.value || "").trim();
    if (!rateText) {
      plShowFeedback("请输入该端口的限速值（输入 0 表示该端口免限速）", true);
      return;
    }
    portLimitState.editingPort = 0;
    runPortLimitAction({ action: "set_port", port, rate_text: rateText });
  } else if (event.key === "Escape") {
    event.preventDefault();
    portLimitState.editingPort = 0;
    if (portLimitState.status) renderPortLimitPortsTable(portLimitState.status);
  }
});
on("plSaveDirectionBtn", "click", () => {
  const direction = el("plDirectionSelect")?.value || "both";
  runPortLimitAction({ action: "set_direction", direction });
});
on("plSaveModeBtn", "click", () => {
  const mode = el("plModeSelect")?.value || "range";
  runPortLimitAction({ action: "set_mode", mode });
});
on("plAddWhitelistBtn", "click", () => {
  const port = Number(el("plWhitelistInput")?.value || 0);
  if (!port || port < 1 || port > 65535) return plShowFeedback("请输入有效的白名单端口号", true);
  runPortLimitAction({ action: "add_whitelist", port }).then(() => {
    if (el("plWhitelistInput")) el("plWhitelistInput").value = "";
  });
});
el("plWhitelistChips")?.addEventListener("click", (event) => {
  const btn = event.target.closest("[data-pl-rm-wl]");
  if (!btn) return;
  const port = Number(btn.dataset.plRmWl || 0);
  if (port > 0) runPortLimitAction({ action: "remove_whitelist", port });
});
on("plRefreshDiagBtn", "click", loadPortLimitDiagnostics);
on("plQuickUnitSelect", "change", () => {
  const selectedUnit = el("plQuickUnitSelect")?.value || "Mbps";
  const cfg = portLimitState.status?.config;
  if (cfg && cfg.display_unit !== selectedUnit && !portLimitState.busy) {
    runPortLimitAction({ action: "set_unit", unit: selectedUnit });
  }
});
on("plQuickApplyGlobalBtn", "click", () => {
  const start = Number(el("plQuickMinPort")?.value || 10000);
  const end = Number(el("plQuickMaxPort")?.value || 60000);
  const unit = el("plQuickUnitSelect")?.value || "Mbps";
  const rateText = String(el("plQuickRateInput")?.value || "").trim();
  if (!start || !end || start < 1 || end > 65535) return plShowFeedback("请输入有效的端口范围（1-65535）", true);
  if (!rateText || rateText === "0") return plShowFeedback("请输入要限速的数值（如 30、50、100）；如需取消限速请点击“设为不限速”", true);
  runPortLimitAction({
    action: "apply_global",
    port_start: start,
    port_end: end,
    unit,
    default_unit: unit,
    rate_text: rateText,
  });
});
el("plQuickRateInput")?.addEventListener("keydown", (event) => {
  if (event.key === "Enter") {
    event.preventDefault();
    el("plQuickApplyGlobalBtn")?.click();
  }
});
on("plQuickUnlimitGlobalBtn", "click", () => {
  const start = Number(el("plQuickMinPort")?.value || 10000);
  const end = Number(el("plQuickMaxPort")?.value || 60000);
  const unit = el("plQuickUnitSelect")?.value || "Mbps";
  runPortLimitAction({
    action: "apply_global",
    port_start: start || 10000,
    port_end: end || 60000,
    unit,
    default_unit: unit,
    rate_text: "0",
  });
});

Object.assign(window, {
  refreshNodeMode, markNodeModeDirty, showNodesForAlias,
  openBackups, deploySingbox, controlSingbox, rebootVps, syncAllJson,
  openVpsJSON, trafficRank, openPortLimit, openAddNode, openAddMultiIPNode,
  openModifyOutbound, openDebug, viewSingboxLog,
});

async function startApp() {
  const revision = state.nodeModeRevision;
  const embeddedNodeMode = hostWindow !== window && !shellActionHost;
  if (embeddedNodeMode) setView("nodes", { skipNodeLoad: true });
  await waitForBackend();
  await loadOverview();
  if (embeddedNodeMode) await loadNodes();
  state.nodeModeRefreshedAt = Date.now();
  if (state.nodeModeRevision === revision) state.nodeModeDirty = false;
}

window.nodeModeReady = startApp().catch((err) => {
  console.error(err);
  const message = frontendErrorMessage(err, "加载失败");
  if (!state.overview) showVpsLoadError(message);
  showToast(message);
});
