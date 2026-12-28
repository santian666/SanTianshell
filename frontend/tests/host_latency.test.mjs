import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import vm from "node:vm";
import { fileURLToPath } from "node:url";

const mainPath = fileURLToPath(new URL("../src/main.js", import.meta.url));
const mainSource = readFileSync(mainPath, "utf8");
const layoutPath = fileURLToPath(new URL("../src/layout.css", import.meta.url));
const layoutSource = readFileSync(layoutPath, "utf8");

function extractFunction(name) {
  let start = mainSource.indexOf(`function ${name}(`);
  assert.notEqual(start, -1, `未找到函数 ${name}`);
  if (mainSource.slice(start - 6, start) === "async ") start -= 6;
  const bodyStart = mainSource.indexOf("{", start);
  let depth = 0;
  let quote = "";
  let escaped = false;
  for (let index = bodyStart; index < mainSource.length; index += 1) {
    const char = mainSource[index];
    if (quote) {
      if (escaped) escaped = false;
      else if (char === "\\") escaped = true;
      else if (char === quote) quote = "";
      continue;
    }
    if (char === '"' || char === "'" || char === "`") {
      quote = char;
      continue;
    }
    if (char === "{") depth += 1;
    else if (char === "}" && --depth === 0) return mainSource.slice(start, index + 1);
  }
  throw new Error(`函数 ${name} 代码不完整`);
}

function createHarness(apiValue) {
  const id = "host-1";
  const state = {
    sessions: { [id]: { connected: true, connecting: false, closing: false, latencyLoading: false } },
    latencyChecks: new Set(),
    latencyTasks: new Map(),
    latencyTaskModes: new Map(),
    latencies: {},
  };
  const context = {
    api: () => apiValue,
    latencyResultTitle: (_id, attempts) => `测试路径 · ${attempts} 次取最优`,
    renderHosts() {},
    state,
    window: { clearTimeout, setTimeout },
  };
  const exported = vm.runInNewContext(
    `(() => { ${extractFunction("performHostLatencyCheck")}
return { performHostLatencyCheck }; })()`,
    context,
  );
  return { exported, id, state };
}

test("主机延迟按钮只保留一个点击入口", () => {
  assert.equal((mainSource.match(/\$\("#hostList"\)\.onclick\s*=/g) || []).length, 1);
  assert.equal(
    (mainSource.match(/\$\("#hostList"\)\.addEventListener\("click"/g) || []).length,
    0,
    "重复的捕获阶段监听会拦截主机列表点击",
  );
});

test("RDP 从主机页面连接时切换到远程桌面控制面板并提示运行中状态", () => {
  const rdpBranch = mainSource.match(
    /if \(e\.target\.closest\("\.connectHost"\)\) \{([\s\S]*?)\n  \}/,
  )?.[1] || "";
  assert.match(rdpBranch, /selectHost\(host\.id\)/);
  assert.match(rdpBranch, /host\.protocol[\s\S]*=== "rdp"/);
  assert.match(rdpBranch, /connectHostById\(host\.id\)/);
  assert.match(rdpBranch, /result\?\.skipped/);
});

test("手动延迟检测与 SSH 会话状态解耦", async () => {
  let rttCalls = 0;
  const harness = createHarness({
    async CheckHostRTT() {
      rttCalls += 1;
      return 37;
    },
  });

  const success = await harness.exported.performHostLatencyCheck(harness.id, true, true);

  assert.equal(success, true);
  assert.equal(rttCalls, 1);
  assert.equal(harness.state.latencies[harness.id].text, "37ms");
  assert.equal(harness.state.latencyChecks.has(harness.id), false);
});

test("工作台 SSH 延迟与主机列表 TCP 延迟状态隔离", async () => {
  assert.match(mainSource, /function sessionLatencyTargetText\([\s\S]*RTT/);
  assert.match(mainSource, /api\(\)\.CheckConnectedHostLatency\(id, epoch\)/);
  const source = extractFunction("updateSessionLatency");
  assert.doesNotMatch(source, /state\.latencies/);
  assert.doesNotMatch(source, /latencyChecks/);
  assert.doesNotMatch(extractFunction("advanceConnectionEpoch"), /state\.latencies/);
  assert.doesNotMatch(extractFunction("markSessionDisconnected"), /state\.latencies/);
  assert.doesNotMatch(mainSource, /等待当前 TCP 延迟检测完成/);
});

test("监控卡片标题保持单行并让右侧状态自适应省略", () => {
  assert.match(layoutSource, /\.monitor-side \.card-title > b\s*\{[\s\S]*white-space:\s*nowrap/);
  assert.match(layoutSource, /\.monitor-side \.card-title > span\s*\{[\s\S]*text-align:\s*right[\s\S]*text-overflow:\s*ellipsis[\s\S]*white-space:\s*nowrap/);
  assert.match(mainSource, /return `\$\{protocol\} RTT · \$\{host\?\.address/);
});

test("批量测速跳过已连接的 RDP 主机且 VPS 操作包含端口限速入口", () => {
  const batchSource = extractFunction("checkAllHostLatencies");
  assert.match(batchSource, /=== "rdp" && state\.sessions\[h\.id\]\?\.connected/);
  const buttonsSource = extractFunction("vpsActionButtons");
  assert.match(buttonsSource, /data-vps-action="openPortLimit"/);
  assert.match(layoutSource, /\.host-vps-actions\{display:grid!important;grid-template-columns:repeat\(6,/);
});

test("弹窗打开时顶部标题栏保持最高层级且不被遮罩拦截拖拽", () => {
  assert.match(layoutSource, /\.app-titlebar\{position:relative;z-index:120;[^\n]*--wails-draggable:drag/);
  assert.match(layoutSource, /\.node-modal-chrome-mask::before\{display:none;pointer-events:none\}/);
});

test("端口限速弹窗具备统一顶栏、10000-60000默认范围与行内调速且无快捷限速胶囊", () => {
  const nodeHtml = readFileSync(fileURLToPath(new URL("../src/node-mode/index.html", import.meta.url)), "utf8");
  const nodeMain = readFileSync(fileURLToPath(new URL("../src/node-mode/main.js", import.meta.url)), "utf8");
  assert.match(nodeHtml, /id="plQuickMinPort"[^>]*value="10000"/);
  assert.match(nodeHtml, /id="plQuickMaxPort"[^>]*value="60000"/);
  assert.doesNotMatch(nodeHtml, /pl-preset-chip|data-pl-preset/);
  assert.match(nodeHtml, /id="plCustomRuleDrawer"/);
  assert.doesNotMatch(nodeHtml, /id="plHeaderBadge"/);
  assert.doesNotMatch(nodeMain, /plHeaderBadge|plDefaultRateInput|plSaveBoundsBtn|plSyncPresetChips/);
  assert.match(nodeHtml, /id="plUpgradeBtn"[^>]*>升级<\/button>/);
  assert.match(nodeHtml, /id="plAutoRefresh"\s+type="checkbox"\s+checked\s*\/>\s*自动刷新\(1s\)/);
  assert.match(nodeHtml, /id="plSortByTraffic"\s+type="checkbox"\s+checked\s*\/>\s*按实时流量排序/);
  assert.match(nodeMain, /const PORT_LIMIT_AUTO_REFRESH_MS = 1000;/);
  assert.match(nodeMain, /isPortLimitModalActivelyVisible\(/);
  assert.match(nodeMain, /schedulePortLimitAutoRefresh\(/);
  assert.match(nodeMain, /api\.UpgradePortLimit\(alias\)/);
  assert.match(nodeMain, /on\("plUpgradeBtn",\s*"click",\s*upgradePortLimitFromModal\)/);
  assert.match(nodeMain, /已暂停 \(不限速\)/);
  assert.match(nodeMain, /data-pl-save-inline/);
});

test("手动延迟检测失败后会释放检测状态并保留真实原因", async () => {
  const harness = createHarness({
    async CheckHostRTT() {
      throw new Error("SOCKS5 目标连接超时");
    },
  });

  const success = await harness.exported.performHostLatencyCheck(harness.id, true, true);

  assert.equal(success, false);
  assert.equal(harness.state.latencies[harness.id].text, "超时");
  assert.match(harness.state.latencies[harness.id].title, /SOCKS5 目标连接超时/);
  assert.equal(harness.state.latencyChecks.has(harness.id), false);
});

test("编辑主机仅在修改 IP、端口、用户名或认证凭据时触发重新认证检测", () => {
  const { hostRequiresReverify } = vm.runInNewContext(
    `(() => { ${extractFunction("hostRequiresReverify")} return { hostRequiresReverify }; })()`,
    {},
  );
  const base = {
    id: "h-1",
    name: "IEPL-HK2",
    group: "中转",
    protocol: "ssh",
    address: "155.117.96.194",
    port: 22,
    username: "root",
    authType: "password",
    password: "secret",
    vpsDomain: "14.23.28.125",
    vpsMiddleDomain: "",
    remark: "old-remark",
  };

  assert.equal(hostRequiresReverify(null, base), true);
  assert.equal(hostRequiresReverify({ ...base, temporary: true }, base), true);
  assert.equal(
    hostRequiresReverify(base, {
      ...base,
      name: "IEPL-HK2-Renamed",
      group: "香港组",
      remark: "new-remark",
      vpsDomain: "new.example.com",
      vpsMiddleDomain: "relay.example.com",
      timeout: 30,
      keepAlive: 60,
    }),
    false,
  );
  assert.equal(hostRequiresReverify(base, { ...base, address: "155.117.96.195" }), true);
  assert.equal(hostRequiresReverify(base, { ...base, port: 2222 }), true);
  assert.equal(hostRequiresReverify(base, { ...base, username: "ubuntu" }), true);
  assert.equal(hostRequiresReverify(base, { ...base, password: "changed" }), true);
  assert.equal(hostRequiresReverify(base, { ...base, credentialId: "cred-1" }), true);
});

test("分组下无存活主机时不再显示该空分组，并自动将当前筛选重置回全部分组", () => {
  const elements = {
    "#search": { value: "" },
    "#showDeleted": { checked: false },
    "#countryFilter": { value: "", innerHTML: "" },
    "#groupFilter": { value: "FinalShell", innerHTML: "" },
    "#recentFilter": {
      classList: { toggle() {} },
      setAttribute() {},
    },
    "#sortHosts": { value: "manual" },
    "#hostCount": { textContent: "" },
    "#hostList": {
      className: "",
      innerHTML: "",
      querySelector: () => ({ scrollTop: 0, scrollLeft: 0 }),
    },
    "#hostSelectAll": { disabled: false, checked: false, indeterminate: false },
    "#exportHosts": { textContent: "" },
  };
  const state = {
    settings: {
      groups: ["FinalShell", "中转"],
      hosts: [
        { id: "h-1", name: "HK-1", address: "1.1.1.1", group: "中转", protocol: "ssh", deleted: false },
        { id: "h-2", name: "FS-Old", address: "2.2.2.2", group: "FinalShell", protocol: "ssh", deleted: true },
      ],
    },
    hostSelection: new Set(),
    expandedHosts: new Set(),
    vpsOverview: { vpsList: [] },
    vpsStatuses: {},
    latencies: {},
    recentOnly: false,
    selected: "",
  };

  const { renderHosts } = vm.runInNewContext(
    `(() => { ${extractFunction("renderHosts")} return { renderHosts }; })()`,
    {
      state,
      $: (selector) => elements[selector] || null,
      esc: (v) => String(v ?? ""),
      vpsStatusText: () => "未检测",
      vpsActionButtons: () => "",
      updateBatchConnectButton: () => {},
      updateTerminalToolButtons: () => {},
    },
  );

  renderHosts();

  assert.equal(elements["#groupFilter"].value, "");
  assert.equal(elements["#groupFilter"].innerHTML.includes("FinalShell"), false);
  assert.equal(elements["#groupFilter"].innerHTML.includes("中转"), true);
  assert.equal(elements["#hostCount"].textContent, "全部 · 1 台");
});

test("在线更新弹窗具备 minmax(0, 1fr) 防溢出布局并自动剥离超长签名下载 URL 参数", () => {
  assert.match(layoutSource, /\.app-update-dialog\s*\{[\s\S]*grid-template-columns:\s*minmax\(0,\s*1fr\)[\s\S]*overflow-x:\s*hidden/);
  assert.match(layoutSource, /#appUpdateStatusText\s*\{[\s\S]*min-width:\s*0[\s\S]*overflow-wrap:\s*anywhere/);

  const { formatAppUpdateError } = vm.runInNewContext(
    `(() => { ${extractFunction("formatAppUpdateError")} return { formatAppUpdateError }; })()`,
    { URL },
  );
  const rawErr = '下载更新包失败：Get "https://release-assets.githubusercontent.com/github-production-release-asset/123456/9515b896b4de?sp=r&sv=2018-11-09&jwt=eyJ0eXAiOiJKV1QiLCJhbGciOiJSUzI1NiJ9&response-content-disposition=attachment%3B%20filename%3DSanTianShell-0.1.62-Windows-x64.zip": read tcp 172.19.0.1:42694->198.18.1.154:443: wsarecv: An existing connection was forcibly closed by the remote host.';
  const formatted = formatAppUpdateError(rawErr);

  assert.equal(formatted.includes("jwt="), false);
  assert.equal(formatted.includes("response-content-disposition"), false);
  assert.match(formatted, /release-assets\.githubusercontent\.com/);
  assert.match(formatted, /连接被远端重置/);
});

test("中转设置与主机配置密码框均配备眼睛查看切换与一键复制完整密码按钮", () => {
  const nodeHtml = readFileSync(fileURLToPath(new URL("../src/node-mode/index.html", import.meta.url)), "utf8");
  const nodeMain = readFileSync(fileURLToPath(new URL("../src/node-mode/main.js", import.meta.url)), "utf8");
  assert.match(nodeHtml, /data-eye-target="middleRelayPassword"/);
  assert.match(nodeHtml, /data-copy-target="middleRelayPassword"/);
  assert.match(nodeHtml, /data-eye-target="vpsPassword"/);
  assert.match(nodeHtml, /data-copy-target="vpsPassword"/);
  assert.match(nodeMain, /setupPasswordEyeBoxes\(\)/);
  assert.match(mainSource, /data-eye-target="password"/);
  assert.match(mainSource, /data-copy-target="password"/);
  assert.match(mainSource, /data-eye-target="proxyPassword"/);
  assert.match(mainSource, /data-eye-target="apiKey"/);
});

test("中转加速页左右输入输出框等高撑满底部并收窄卡片边缘", () => {
  const nodeHtml = readFileSync(fileURLToPath(new URL("../src/node-mode/index.html", import.meta.url)), "utf8");
  const nodeStyle = readFileSync(fileURLToPath(new URL("../src/node-mode/style.css", import.meta.url)), "utf8");
  const nodeEmbedStyle = readFileSync(fileURLToPath(new URL("../src/node-mode-embed.css", import.meta.url)), "utf8");

  assert.match(
    nodeHtml,
    /<div class="middle-panel-title">\s*<h2>输出结果<\/h2>\s*<span class="muted middle-summary" id="middleSummaryText"/,
  );
  assert.doesNotMatch(
    nodeHtml,
    /<textarea id="middleOutputText"[^>]*><\/textarea>\s*<div[^>]*id="middleSummaryText"/,
  );
  assert.match(nodeStyle, /\.middle-page\s*\{[\s\S]*flex:\s*1\s+1\s+0[\s\S]*flex-direction:\s*column/);
  assert.match(nodeStyle, /\.middle-workspace\s*\{[\s\S]*flex:\s*1\s+1\s+0[\s\S]*grid-template-rows:\s*minmax\(0,\s*1fr\)/);
  assert.match(nodeStyle, /\.middle-panel textarea\s*\{[\s\S]*flex:\s*1\s+1\s+0[\s\S]*min-height:\s*0[\s\S]*resize:\s*none/);
  assert.match(nodeEmbedStyle, /\.middle-panel\.detect-card\s*\{[\s\S]*padding:\s*5px\s+6px\s+6px[\s\S]*margin-bottom:\s*0/);
  assert.match(nodeEmbedStyle, /\.middle-panel textarea\s*\{[\s\S]*flex:\s*1\s+1\s+0[\s\S]*height:\s*100%[\s\S]*resize:\s*none/);
});

test("中转加速上传文件采用防闪退原生隔离文件选择器并支持 .xls / .html / .xlsx 原位导出", () => {
  const nodeHtml = readFileSync(fileURLToPath(new URL("../src/node-mode/index.html", import.meta.url)), "utf8");
  const nodeMain = readFileSync(fileURLToPath(new URL("../src/node-mode/main.js", import.meta.url)), "utf8");

  assert.doesNotMatch(nodeHtml, /type="file"/);
  assert.match(nodeHtml, /id="uploadMiddleFileBtn"/);
  assert.match(nodeMain, /async function pickMiddleInputFile\(\)/);
  assert.match(nodeMain, /api\.PickMiddleInputFile\(\)/);
  assert.match(nodeMain, /api\.SaveLastMiddleExport\(\)/);
});

test("节点列表点击落地 IP 自动组装完整的 ip:端口:账号:密码 格式用于复制", () => {
  const nodeMain = readFileSync(fileURLToPath(new URL("../src/node-mode/main.js", import.meta.url)), "utf8");
  const startFn = nodeMain.indexOf("function formatSocks5Endpoint(");
  const endFn = nodeMain.indexOf("function nodeKey(");
  assert.notEqual(startFn, -1);
  assert.notEqual(endFn, -1);
  const snippet = nodeMain.slice(startFn, endFn);

  const { outboundFull } = vm.runInNewContext(`(() => { ${snippet} return { outboundFull }; })()`, {});
  assert.equal(
    outboundFull({
      outboundIp: "149.102.33.88",
      outboundPort: 8536,
      outboundUsername: "eFEf0MRg5ucj",
      outboundPassword: "Wzx1z2pM1LrS",
    }),
    "149.102.33.88:8536:eFEf0MRg5ucj:Wzx1z2pM1LrS",
  );
  assert.equal(
    outboundFull({
      outboundIp: "149.102.33.88",
      outboundPort: 8536,
      outboundUsername: "",
      outboundPassword: "",
    }),
    "149.102.33.88:8536",
  );
  assert.equal(outboundFull({ outboundIp: "", outboundPort: 0 }), "");
});

test("删除记录页面具备实时关键词状态筛选、当页并发测速、按测速结果快捷勾选与紧凑列宽", () => {
  const nodeHtml = readFileSync(fileURLToPath(new URL("../src/node-mode/index.html", import.meta.url)), "utf8");
  const nodeMain = readFileSync(fileURLToPath(new URL("../src/node-mode/main.js", import.meta.url)), "utf8");
  const nodeStyle = readFileSync(fileURLToPath(new URL("../src/node-mode/style.css", import.meta.url)), "utf8");

  assert.match(nodeHtml, /id="deletedFilterKeyword"/);
  assert.match(nodeHtml, /id="deletedFilterStatus"/);
  assert.match(nodeHtml, /id="testPageDeletedOutboundBtn"/);
  assert.match(nodeHtml, /id="selectOkDeletedBtn"/);
  assert.match(nodeHtml, /id="selectFailDeletedBtn"/);
  assert.match(nodeMain, /async function runDeletedOutboundsTest\(items\)/);
  assert.match(nodeMain, /function selectDeletedByTestStatus\(wantSuccess\)/);
  assert.match(nodeStyle, /\.record-table\s*\{[\s\S]*width:\s*100%[\s\S]*min-width:\s*100%[\s\S]*table-layout:\s*fixed/);
});

test("端口限速卸载与清空独立规则所使用的 showConfirmModal 正常工作且确认弹窗层级高于限速弹窗", async () => {
  const nodeMain = readFileSync(fileURLToPath(new URL("../src/node-mode/main.js", import.meta.url)), "utf8");
  const nodeStyle = readFileSync(fileURLToPath(new URL("../src/node-mode/style.css", import.meta.url)), "utf8");

  assert.match(nodeStyle, /#confirmModal\s*\{\s*z-index:\s*90;/);

  const startFn = nodeMain.indexOf("let confirmResolver = null;");
  const endFn = nodeMain.indexOf("async function copyText(");
  assert.notEqual(startFn, -1);
  assert.notEqual(endFn, -1);
  const confirmSnippet = nodeMain.slice(startFn, endFn);

  const uninstallStart = nodeMain.indexOf("async function uninstallPortLimitFromModal()");
  const uninstallEnd = nodeMain.indexOf("function renderPortLimitPanel(");
  assert.notEqual(uninstallStart, -1);
  assert.notEqual(uninstallEnd, -1);
  const uninstallSnippet = nodeMain.slice(uninstallStart, uninstallEnd);

  const makeEl = (initialText = "", initialClass = "") => {
    const classes = new Set(initialClass.split(/\s+/).filter(Boolean));
    return {
      textContent: initialText,
      value: "",
      disabled: false,
      get className() {
        return Array.from(classes).join(" ");
      },
      set className(val) {
        classes.clear();
        String(val || "").split(/\s+/).filter(Boolean).forEach((c) => classes.add(c));
      },
      classList: {
        add: (...items) => items.forEach((c) => classes.add(c)),
        remove: (...items) => items.forEach((c) => classes.delete(c)),
        contains: (c) => classes.has(c),
      },
      focus() {},
    };
  };

  const dom = {
    confirmModal: makeEl("", "modal hidden"),
    confirmTitle: makeEl("确认操作"),
    confirmMessage: makeEl(""),
    confirmInput: makeEl("", "hidden"),
    confirmOkBtn: makeEl("确认", "btn primary"),
    confirmCancelBtn: makeEl("取消", "btn secondary"),
    plUninstallBtn: makeEl("卸载", "btn small danger-soft"),
  };

  let uninstalledAlias = "";
  let appliedResult = null;
  const ctx = {
    el: (id) => dom[id] || null,
    setText: (id, text) => { if (dom[id]) dom[id].textContent = text; },
    setTimeout,
    portLimitState: { alias: "HZ德国", busy: false, status: { version: "1.0.7" }, diagnostics: {}, editingPort: 80 },
    stopPortLimitAutoRefresh: () => {},
    plShowFeedback: () => {},
    frontendErrorMessage: (err, fb) => err?.message || fb,
    applyPortLimitStateResult: (res) => { appliedResult = res; },
    api: {
      UninstallPortLimit: async (alias) => {
        uninstalledAlias = alias;
        return { success: true, message: "PortLimit 已彻底卸载", stdout: "ok", stderr: "" };
      },
    },
  };

  const fns = vm.runInNewContext(
    `(() => { ${confirmSnippet}\n${uninstallSnippet}\nreturn { showConfirmModal, appConfirm, closeConfirmModal, uninstallPortLimitFromModal }; })()`,
    ctx,
  );

  // 1) 点击卸载 -> 弹出确认框，标题/按钮文本/danger 样式均正确设置，取消时不调用后端
  const cancelFlow = fns.uninstallPortLimitFromModal();
  assert.equal(dom.confirmModal.classList.contains("hidden"), false);
  assert.equal(dom.confirmTitle.textContent, "卸载 PortLimit");
  assert.equal(dom.confirmOkBtn.textContent, "确认卸载");
  assert.equal(dom.confirmOkBtn.className, "btn danger");
  fns.closeConfirmModal(false);
  await cancelFlow;
  assert.equal(uninstalledAlias, "");
  assert.equal(dom.confirmOkBtn.textContent, "确认");
  assert.equal(dom.confirmOkBtn.className, "btn primary");

  // 2) 再次点击卸载并确认 -> 正常调用 api.UninstallPortLimit 并切换到未安装状态
  const okFlow = fns.uninstallPortLimitFromModal();
  assert.equal(dom.confirmModal.classList.contains("hidden"), false);
  fns.closeConfirmModal(true);
  await okFlow;
  assert.equal(uninstalledAlias, "HZ德国");
  assert.equal(appliedResult?.state, "not_installed");
  assert.equal(dom.plUninstallBtn.disabled, false);
  assert.equal(dom.plUninstallBtn.textContent, "卸载");
});

test("节点落地筛选支持单个与批量完整 ip:端口:账号:密码、socks5:// 链接及纯 IP 精准筛选", () => {
  const nodeHtml = readFileSync(fileURLToPath(new URL("../src/node-mode/index.html", import.meta.url)), "utf8");
  const nodeMain = readFileSync(fileURLToPath(new URL("../src/node-mode/main.js", import.meta.url)), "utf8");

  assert.match(nodeHtml, /id="nodeBatchSearchToggle"/);
  assert.match(nodeHtml, /id="nodeBatchSearchPopover"/);
  assert.match(nodeHtml, /id="nodeBatchSearchInput"/);

  const startFn = nodeMain.indexOf("function formatSocks5Endpoint(");
  const endFn = nodeMain.indexOf("function nodeLink(");
  assert.notEqual(startFn, -1);
  assert.notEqual(endFn, -1);
  const snippet = nodeMain.slice(startFn, endFn);

  const sampleNodes = [
    {
      vpsAlias: "HZ德国",
      fileName: "q-86.53.65.102.json",
      tag: "Q-86.53.65.102",
      outboundIp: "86.53.65.102",
      outboundPort: 8873,
      outboundUsername: "N8v1h5w1j9x9",
      outboundPassword: "d2w0s5b6m2c4",
    },
    {
      vpsAlias: "HZ德国",
      fileName: "other-auth.json",
      tag: "OTHER-86.53.65.102",
      outboundIp: "86.53.65.102",
      outboundPort: 8873,
      outboundUsername: "DifferentUser",
      outboundPassword: "DifferentPass",
    },
    {
      vpsAlias: "dedione-2",
      fileName: "n1.json",
      tag: "N1",
      outboundIp: "86.53.40.78",
      outboundPort: 8536,
      outboundUsername: "eFEf0MRg5ucj",
      outboundPassword: "Wzx1z2pM1LrS",
    },
    {
      vpsAlias: "JP-YXVM",
      fileName: "n2.json",
      tag: "N2",
      outboundIp: "86.53.40.7",
      outboundPort: 8536,
      outboundUsername: "user7",
      outboundPassword: "pass7",
    },
  ];

  const state = { nodes: sampleNodes, nodeIndex: new Map(), nodeSearchIndex: new Map() };
  const fns = vm.runInNewContext(
    `(() => { ${snippet}\nreturn { rebuildNodeIndex, parseOutboundFilterQueries, matchesNodeOutboundFilter, nodeKey }; })()`,
    { state },
  );
  fns.rebuildNodeIndex();

  const runFilter = (input) => {
    const queries = fns.parseOutboundFilterQueries(input);
    return sampleNodes.filter((n) => fns.matchesNodeOutboundFilter(n, state.nodeSearchIndex.get(fns.nodeKey(n)) || "", queries));
  };

  // 1) 单个完整 ip:端口:账号:密码 只命中账密完全一致的节点，不误匹配同 IP:端口的其他账号
  const singleExact = runFilter("86.53.65.102:8873:N8v1h5w1j9x9:d2w0s5b6m2c4");
  assert.deepEqual(singleExact.map((n) => n.fileName), ["q-86.53.65.102.json"]);

  // 2) socks5://账号:密码@ip:端口 格式同样精准命中
  const urlExact = runFilter("socks5://eFEf0MRg5ucj:Wzx1z2pM1LrS@86.53.40.78:8536");
  assert.deepEqual(urlExact.map((n) => n.fileName), ["n1.json"]);

  // 3) 批量输入多行完整 ip:端口:账号:密码（跨不同 VPS）精准筛出全部目标节点，且纯 IP 86.53.40.7 不误命中 86.53.40.78
  const batchHit = runFilter([
    "86.53.65.102:8873:N8v1h5w1j9x9:d2w0s5b6m2c4",
    "86.53.40.7",
  ].join("\n"));
  assert.deepEqual(batchHit.map((n) => n.fileName), ["q-86.53.65.102.json", "n2.json"]);

  // 4) 单条输入部分 IP 前缀时仍保持即输即搜模糊匹配
  const partialSingle = runFilter("86.53.40");
  assert.deepEqual(partialSingle.map((n) => n.fileName), ["n1.json", "n2.json"]);
});

test("重复落地 IP 自动标记 duplicate-outbound 红色高亮，且直连无落地节点不误标红", () => {
  const nodeMain = readFileSync(fileURLToPath(new URL("../src/node-mode/main.js", import.meta.url)), "utf8");
  const nodeStyle = readFileSync(fileURLToPath(new URL("../src/node-mode/style.css", import.meta.url)), "utf8");
  const nodeEmbedStyle = readFileSync(fileURLToPath(new URL("../src/node-mode/style.css", import.meta.url)), "utf8") + "\n" +
    readFileSync(fileURLToPath(new URL("../src/node-mode-embed.css", import.meta.url)), "utf8");

  assert.match(nodeStyle, /\.nodes-table td\.duplicate-outbound\s*\{[\s\S]*color:\s*var\(--danger\)/);
  assert.match(nodeEmbedStyle, /:root\[data-shell-theme="dark"\]\s+\.nodes-table td\.duplicate-outbound\s*\{[\s\S]*color:\s*#ff5c6c/);

  const startFn = nodeMain.indexOf("function formatSocks5Endpoint(");
  const endFn = nodeMain.indexOf("function nodeLink(");
  assert.notEqual(startFn, -1);
  assert.notEqual(endFn, -1);
  const snippet = nodeMain.slice(startFn, endFn);

  const sampleNodes = [
    { vpsAlias: "VPS-A", fileName: "d1.json", listenPort: 20001, outboundIp: "" },
    { vpsAlias: "VPS-B", fileName: "d2.json", listenPort: 20002, outboundIp: "" },
    { vpsAlias: "HZ德国", fileName: "a.json", listenPort: 20157, outboundIp: "86.53.65.102", outboundPort: 8873, outboundUsername: "u1", outboundPassword: "p1" },
    { vpsAlias: "dedione-2", fileName: "b.json", listenPort: 20247, outboundIp: "86.53.65.102", outboundPort: 8873, outboundUsername: "u1", outboundPassword: "p1" },
    { vpsAlias: "JP-YXVM", fileName: "c.json", listenPort: 20300, outboundIp: "149.102.33.88", outboundPort: 8536, outboundUsername: "u2", outboundPassword: "p2" },
  ];

  const state = { nodes: sampleNodes, nodeIndex: new Map(), nodeSearchIndex: new Map(), outboundIpPeers: new Map() };
  const fns = vm.runInNewContext(
    `(() => { ${snippet}\nreturn { rebuildNodeIndex, normalizeOutboundDuplicateKey, formatOutboundCellTitle, outboundFull }; })()`,
    { state },
  );
  fns.rebuildNodeIndex();

  // 无落地（"无" / 空）节点不计入重复落地
  assert.equal(fns.normalizeOutboundDuplicateKey(sampleNodes[0]), "");
  assert.equal(state.outboundIpPeers.has(""), false);

  // 跨 VPS 重复的 86.53.65.102 被标记为 2 个节点重复并给出悬浮提示位置
  const dupPeers = state.outboundIpPeers.get("86.53.65.102") || [];
  assert.equal(dupPeers.length, 2);
  const dupTitle = fns.formatOutboundCellTitle(fns.outboundFull(sampleNodes[2]), dupPeers);
  assert.match(dupTitle, /重复落地（共 2 个节点：HZ德国:20157、dedione-2:20247）/);

  // 唯一落地 149.102.33.88 不标红
  const uniquePeers = state.outboundIpPeers.get("149.102.33.88") || [];
  assert.equal(uniquePeers.length, 1);
  assert.equal(fns.formatOutboundCellTitle(fns.outboundFull(sampleNodes[4]), uniquePeers), "点击复制：149.102.33.88:8536:u2:p2");
});

test("软件更新合并入下载与启动卡片，且检测到新版时设置按钮与更新按钮同步显示更新提示", () => {
  const curMain = readFileSync(fileURLToPath(new URL("../src/main.js", import.meta.url)), "utf8");
  const curLayout = readFileSync(fileURLToPath(new URL("../src/layout.css", import.meta.url)), "utf8");

  // 确认独立 update-settings 卡片已移除，软件更新位于 download-startup-settings 内部
  assert.doesNotMatch(curMain, /<article class="update-settings">/);
  assert.match(curMain, /<article class="download-startup-settings">[\s\S]*<h3>下载与启动<\/h3>[\s\S]*<h4>软件更新<\/h4>[\s\S]*id="checkAppUpdateBtn"[\s\S]*<\/article>/);
  assert.match(curMain, /id="hostTab"[\s\S]*id="settingsBtnUpdateTag"/);
  assert.match(curLayout, /#hostTab\.has-update/);
  assert.match(curLayout, /#checkAppUpdateBtn\.has-update/);

  const startFn = curMain.indexOf("const appUpdateState = {");
  const endFn = curMain.indexOf("async function checkAppUpdateSilently()");
  assert.notEqual(startFn, -1);
  assert.notEqual(endFn, -1);
  const snippet = curMain.slice(startFn, endFn);

  const makeNode = (text = "", hidden = false) => {
    const classes = new Set(hidden ? ["hidden"] : []);
    return {
      textContent: text,
      title: "",
      disabled: false,
      classList: {
        add: (...c) => c.forEach((x) => classes.add(x)),
        remove: (...c) => c.forEach((x) => classes.delete(x)),
        toggle: (c, force) => {
          const on = force === undefined ? !classes.has(c) : Boolean(force);
          if (on) classes.add(c);
          else classes.delete(c);
          return on;
        },
        contains: (c) => classes.has(c),
      },
    };
  };

  const els = {
    "#hostTab": makeNode("设置"),
    "#settingsBtnUpdateTag": makeNode("有更新", true),
    "#checkAppUpdateBtn": makeNode("检查更新"),
    "#settingsUpdateBadge": makeNode("有新版本", true),
    "#appUpdateCheckHint": makeNode("原地纯净更新"),
  };

  const { applyAppUpdateIndicator, appUpdateState } = vm.runInNewContext(
    `(() => { ${snippet}\nreturn { applyAppUpdateIndicator, appUpdateState }; })()`,
    { $: (sel) => els[sel] || null },
  );

  // 1) 检测到新版时：设置按钮与更新按钮同时高亮提示
  applyAppUpdateIndicator({ available: true, currentVersion: "0.1.76", latestVersion: "v0.1.77" });
  assert.equal(els["#hostTab"].classList.contains("has-update"), true);
  assert.equal(els["#settingsBtnUpdateTag"].classList.contains("hidden"), false);
  assert.equal(els["#checkAppUpdateBtn"].classList.contains("has-update"), true);
  assert.equal(els["#checkAppUpdateBtn"].textContent, "有新版本 v0.1.77");
  assert.equal(els["#settingsUpdateBadge"].classList.contains("hidden"), false);
  assert.equal(els["#settingsUpdateBadge"].textContent, "可更新 v0.1.77");
  assert.match(els["#appUpdateCheckHint"].textContent, /发现新版本 v0\.1\.77/);
  assert.equal(Boolean(appUpdateState.availableInfo), true);

  // 2) 无新版时：恢复默认状态，不留残余角标
  applyAppUpdateIndicator({ available: false, currentVersion: "0.1.77", latestVersion: "v0.1.77" });
  assert.equal(els["#hostTab"].classList.contains("has-update"), false);
  assert.equal(els["#settingsBtnUpdateTag"].classList.contains("hidden"), true);
  assert.equal(els["#checkAppUpdateBtn"].classList.contains("has-update"), false);
  assert.equal(els["#checkAppUpdateBtn"].textContent, "检查更新");
  assert.equal(els["#settingsUpdateBadge"].classList.contains("hidden"), true);
});

test("全局设置提供全量数据迁移导出与导入入口及 AES-256 迁移密码弹窗", () => {
  const curMain = readFileSync(fileURLToPath(new URL("../src/main.js", import.meta.url)), "utf8");
  const curLayout = readFileSync(fileURLToPath(new URL("../src/layout.css", import.meta.url)), "utf8");

  assert.match(curMain, /<article class="security-settings">[\s\S]*<\/article><article class="migration-settings">[\s\S]*id="exportMigrationBtn"[\s\S]*id="importMigrationBtn"[\s\S]*<\/article>/);
  assert.match(curMain, /id="migrationModal"[\s\S]*id="migrationForm"[\s\S]*id="migrationPassword"[\s\S]*id="migrationPasswordConfirm"/);
  assert.match(curMain, /api\(\)\.ExportMigrationArchive\(/);
  assert.match(curMain, /api\(\)\.ImportMigrationArchive\(/);
  assert.doesNotMatch(curLayout, /\.security-settings,\s*\.ai-preset-settings\s*\{\s*grid-column:\s*1\s*\/\s*-1/);
  assert.match(curLayout, /\.migration-settings\s*\{\s*display:\s*flex;\s*flex-direction:\s*column;/);
});

test("单一版本源 version.json、双 WebView 按需懒加载与顶层 Portal 更多操作菜单不遮挡", () => {
  const versionJson = JSON.parse(readFileSync(fileURLToPath(new URL("../../version.json", import.meta.url)), "utf8"));
  assert.match(String(versionJson.version || ""), /^\d+\.\d+\.\d+$/);

  const nodeMain = readFileSync(fileURLToPath(new URL("../src/node-mode/main.js", import.meta.url)), "utf8");
  const nodeHtml = readFileSync(fileURLToPath(new URL("../src/node-mode/index.html", import.meta.url)), "utf8");
  const nodeCss = readFileSync(fileURLToPath(new URL("../src/node-mode/style.css", import.meta.url)), "utf8");

  // 1) shellActionHost 启动不抢跑全量 GetOverview / loadNodes
  assert.match(nodeMain, /async function startApp\(\)[\s\S]*if \(!shellActionHost\) \{[\s\S]*await loadOverview\(\);/);
  assert.match(nodeMain, /async function refreshNodeMode\([\s\S]*if \(shellActionHost && !state\.overview && !force\) return;/);

  // 2) 节点行操作列收敛为 4 项（复制/详情/删除/更多），顶层 Portal 菜单挂载于 body 且贴底自动上翻
  assert.match(nodeHtml, /<div id="nodeRowMoreMenu" class="node-more-portal hidden" role="menu"><\/div>/);
  assert.match(nodeCss, /\.node-more-portal\s*\{[\s\S]*position:\s*fixed;[\s\S]*z-index:\s*48;/);

  const startFn = nodeMain.indexOf("let activeNodeMoreKey = \"\";");
  const endFn = nodeMain.indexOf("function wireNodeTable()");
  assert.notEqual(startFn, -1);
  assert.notEqual(endFn, -1);
  const snippet = nodeMain.slice(startFn, endFn);

  const makeClassList = (initial = []) => {
    const set = new Set(initial);
    return {
      add: (...c) => c.forEach((x) => set.add(x)),
      remove: (...c) => c.forEach((x) => set.delete(x)),
      contains: (c) => set.has(c),
    };
  };

  const menuEl = {
    innerHTML: "",
    offsetWidth: 150,
    offsetHeight: 150,
    style: {},
    classList: makeClassList(["hidden"]),
  };
  const triggerBtn = {
    attrs: {},
    classList: makeClassList([]),
    setAttribute(k, v) { this.attrs[k] = v; },
    getBoundingClientRect: () => ({ left: 820, right: 880, top: 520, bottom: 548 }),
  };
  const triggered = [];

  const ctx = vm.runInNewContext(
    `(() => { ${snippet}\nreturn { openNodeMoreMenu, closeNodeMoreMenu, runNodeRowAction }; })()`,
    {
      el: (id) => (id === "nodeRowMoreMenu" ? menuEl : null),
      document: { querySelectorAll: () => (triggerBtn.classList.contains("active") ? [triggerBtn] : []) },
      window: { innerWidth: 1024, innerHeight: 600 },
      state: { exportingNodeDocs: new Set() },
      escapeHtml: (s) => String(s ?? ""),
      findNodeByKey: (k) => (k === "hk1::a.json" ? { vpsAlias: "hk1", fileName: "a.json", tag: "G1-01" } : null),
      groupFromNode: () => "G1",
      showToast: (m) => triggered.push(["toast", m]),
      showNodeDetail: (k) => triggered.push(["detail", k]),
      copyNodeLink: (k) => triggered.push(["copy", k]),
      deleteNode: (a, f) => triggered.push(["delete", a, f]),
      deleteNodeGroup: (a, g) => triggered.push(["delete-group", a, g]),
      copyGroupLinks: (a, g) => triggered.push(["copy-group", a, g]),
      downloadGroup: (a, g) => triggered.push(["download-group", a, g]),
      downloadNodeDoc: (k) => triggered.push(["doc", k]),
      showNodeQR: (k) => triggered.push(["qr", k]),
    },
  );

  // 触发器靠近视口底部（bottom=548, innerHeight=600, menuHeight=150）应自动向上翻转，零遮挡
  ctx.openNodeMoreMenu(triggerBtn, "hk1::a.json");
  assert.equal(menuEl.classList.contains("hidden"), false);
  assert.equal(parseInt(menuEl.style.top, 10) < 520, true);
  assert.match(menuEl.innerHTML, /data-action="copy-group"/);
  assert.match(menuEl.innerHTML, /data-action="delete-group"/);

  ctx.runNodeRowAction("copy-group", "hk1::a.json");
  assert.deepEqual(triggered[0], ["copy-group", "hk1", "G1"]);

  ctx.closeNodeMoreMenu();
  assert.equal(menuEl.classList.contains("hidden"), true);
  assert.equal(triggerBtn.classList.contains("active"), false);
});
