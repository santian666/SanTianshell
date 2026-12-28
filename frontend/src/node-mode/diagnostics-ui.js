export function createNodeDiagnosticsController({
  state,
  api,
  el,
  setText,
  escapeHtml,
  showToast,
  showDetail,
  appConfirm,
  appPrompt,
  ensureOverviewLoaded,
  fillAliasFilters,
  updateDebugIperfTargetOptions,
}) {
  let singboxLogAutoTimer = 0;
  let singboxLogRawText = "";

  async function openDebug(alias) {
    await ensureOverviewLoaded();
    el("debugAlias").value = alias;
    setText("debugModalTitle", `${alias || "VPS"} 调试`);
    if (el("debugIperfCurrent")) {
      el("debugIperfCurrent").value = alias || "__local_windows__";
      updateDebugIperfTargetOptions(el("debugIperfCurrent").value);
    }
    if (el("debugIperfTarget")) {
      const target = (state.overview?.vpsList || []).find(
        (v) => (v.alias || v.id) !== alias,
      );
      el("debugIperfTarget").value = target ? target.alias || target.id : "";
    }
    setDebugTab("basic");
    el("debugModal").classList.remove("hidden");
  }

  function closeDebugModal() {
    el("debugModal").classList.add("hidden");
  }

  function setDebugTab(tab) {
    const isIperf = tab === "iperf3";
    document.querySelectorAll("#debugModal .debug-tab").forEach((btn, index) => {
      btn.classList.toggle("active", isIperf ? index === 1 : index === 0);
    });
    el("debugBasicPanel")?.classList.toggle("hidden", isIperf);
    el("debugIperfPanel")?.classList.toggle("hidden", !isIperf);
  }

  async function runDebug(action) {
    const target =
      action === "iperf3"
        ? el("debugIperfTarget").value
        : el("debugTarget").value.trim();
    const alias =
      action === "iperf3"
        ? el("debugIperfCurrent").value
        : el("debugAlias").value;
    setText("debugSummary", `${action} 执行中...`);
    setText("debugAnalysis", "正在等待返回结果。");
    el("debugResult").textContent = "执行中...";
    try {
      const result = await api.DebugVPS(
        alias,
        action,
        target,
        Number(el("debugPort").value || 0),
      );
      el("debugResult").textContent =
        result.output ||
        result.stdout ||
        result.stderr ||
        JSON.stringify(result, null, 2);
      setText("debugSummary", result.message || result.summary || "调试完成");
      setText(
        "debugAnalysis",
        result.analysis ||
          result.summary ||
          result.message ||
          "请查看左侧原始结果。",
      );
    } catch (err) {
      const message = String(err?.message || err || "调试执行失败");
      el("debugResult").textContent = message;
      setText("debugSummary", message);
      setText(
        "debugAnalysis",
        "执行失败，请检查 VPS 连接、目标地址和工具安装状态。",
      );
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
        .filter(
          (line) =>
            /\b(error|fatal|panic|warn|warning|failed|refused)\b/i.test(line) ||
            line.startsWith("==="),
        );
      shown = filtered.length
        ? filtered.join("\n")
        : "当前日志中未检测到 ERROR / WARN 记录";
    }
    pre.textContent = shown;
    pre.scrollTop = pre.scrollHeight;
  }

  async function viewSingboxLog(alias) {
    await ensureOverviewLoaded();
    if (el("singboxLogAlias")) {
      fillAliasFilters();
      if (alias) el("singboxLogAlias").value = alias;
      else alias = el("singboxLogAlias").value;
    }
    if (singboxLogAutoTimer) {
      window.clearInterval(singboxLogAutoTimer);
      singboxLogAutoTimer = 0;
    }
    if (el("singboxLogAutoRefresh")) el("singboxLogAutoRefresh").checked = false;
    setText("singboxLogModalTitle", `${alias || "VPS"} sing-box 运行日志`);
    el("singboxLogModal")?.classList.remove("hidden");
    await refreshSingboxLog();
  }

  function closeSingboxLogModal() {
    if (singboxLogAutoTimer) {
      window.clearInterval(singboxLogAutoTimer);
      singboxLogAutoTimer = 0;
    }
    if (el("singboxLogAutoRefresh")) el("singboxLogAutoRefresh").checked = false;
    el("singboxLogModal")?.classList.add("hidden");
  }

  function setSingboxLogAutoRefresh(enabled) {
    if (singboxLogAutoTimer) {
      window.clearInterval(singboxLogAutoTimer);
      singboxLogAutoTimer = 0;
    }
    if (enabled) {
      singboxLogAutoTimer = window.setInterval(() => {
        if (!el("singboxLogModal")?.classList.contains("hidden")) {
          refreshSingboxLog(true).catch(() => {});
        }
      }, 3000);
    }
  }

  function diagnoseSingboxLogWithAI() {
    const alias = el("singboxLogAlias")?.value || "";
    const content = (
      el("singboxLogContent")?.textContent ||
      singboxLogRawText ||
      ""
    ).trim();
    if (!content) return showToast("暂无可供诊断的日志内容");
    const excerpt = content.length > 6000 ? content.slice(-6000) : content;
    window.parent?.postMessage(
      { type: "node-ai-diagnose", alias, log: excerpt },
      "*",
    );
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
    if (!silent && pre) {
      pre.textContent = "正在连接 VPS 并读取 sing-box 运行日志，请稍候...";
    }
    try {
      const result = await api.GetSingboxLog(alias, lines);
      singboxLogRawText =
        result.output ||
        result.stdout ||
        result.stderr ||
        result.message ||
        "暂无日志输出";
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
    const rows = state.records
      .map(
        (r) =>
          `<tr><td>${escapeHtml(r.country)}</td><td>${escapeHtml(r.quantity)}</td><td>${escapeHtml(r.created_date)}</td><td>${escapeHtml(r.renewal_date)}</td><td>${escapeHtml(r.remark)}</td><td><button class="btn small secondary" data-record-action="edit" data-id="${escapeHtml(r.id)}">编辑</button><button class="btn small danger" data-record-action="delete" data-id="${escapeHtml(r.id)}">删除</button></td></tr>`,
      )
      .join("");
    el("recordRows").innerHTML =
      rows || `<tr><td colspan="6" class="muted">暂无记录</td></tr>`;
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

  function closeRecordModal() {
    el("recordModal").classList.add("hidden");
  }

  function editRecord(id) {
    openRecordModal(state.records.find((r) => r.id === id));
  }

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
      await api.SaveNodeRecord({
        id: state.editingRecord?.id || 0,
        country: el("recordCountry").value.trim(),
        quantity: Number(el("recordQuantity").value || 1),
        created_date: el("recordCreatedDate").value,
        renewal_date: el("recordRenewalDate").value,
        remark: el("recordRemark").value.trim(),
      });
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
    if (!(await appConfirm("确认删除这条记录吗？", "删除记录"))) return;
    await api.DeleteNodeRecord(id);
    await loadRecords();
  }

  async function loadConnections() {
    state.connections = await api.SearchNodeConnections(
      el("connectionSearch").value.trim(),
      300,
    );
    const rows = state.connections
      .map(
        (item) =>
          `<tr><td>${escapeHtml(item.ip)}</td><td>${escapeHtml(item.port)}</td><td>${escapeHtml(item.username)}</td><td>${escapeHtml(item.password)}</td><td>${escapeHtml(item.renewal_date)}</td><td>${escapeHtml(item.remark)}</td><td>${escapeHtml(item.country)}</td><td><button class="btn small danger" data-connection-action="delete" data-id="${escapeHtml(item.id)}">删除</button></td></tr>`,
      )
      .join("");
    el("connectionRows").innerHTML =
      rows || `<tr><td colspan="8" class="muted">暂无连接记录</td></tr>`;
    el("connectionRows").onclick = (event) => {
      const button = event.target.closest(
        "button[data-connection-action='delete']",
      );
      if (button) deleteConnection(Number(button.dataset.id));
    };
  }

  async function importConnections() {
    const result = await api.ImportNodeConnections(
      el("connectionImportText").value,
    );
    showToast(result.message);
    await loadConnections();
  }

  async function deleteConnection(id) {
    if (!(await appConfirm("确认删除这条连接记录吗？", "删除连接记录"))) return;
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
    const csv = await api.ExportNodeConnections(
      el("connectionSearch").value.trim(),
    );
    showDetail("导出结果", csv);
  }

  async function loadRules() {
    state.rules = await api.GetRuleGroups();
    const rows = state.rules
      .map(
        (item) =>
          `<tr><td>${escapeHtml(item.name)}</td><td>${escapeHtml(item.description)}</td><td>${item.rules.length}</td><td><button class="btn small secondary" data-rule-action="edit" data-name="${escapeHtml(item.name)}">编辑</button><button class="btn small danger" data-rule-action="delete" data-name="${escapeHtml(item.name)}">删除</button></td></tr>`,
      )
      .join("");
    el("ruleRows").innerHTML =
      rows || `<tr><td colspan="4" class="muted">暂无规则组</td></tr>`;
    el("ruleRows").onclick = (event) => {
      const button = event.target.closest("button[data-rule-action]");
      if (!button) return;
      if (button.dataset.ruleAction === "edit")
        editRule(button.dataset.name || "");
      if (button.dataset.ruleAction === "delete")
        deleteRule(button.dataset.name || "");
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
    await api.SaveRuleGroup({
      name: el("ruleName").value.trim(),
      description: el("ruleDescription").value.trim(),
      rules: el("ruleLines")
        .value.split("\n")
        .map((v) => v.trim())
        .filter(Boolean),
    });
    showToast("规则组已保存");
    await loadRules();
  }

  async function deleteRule(name) {
    if (!(await appConfirm(`确认删除规则组 ${name} 吗？`, "删除规则组"))) return;
    await api.DeleteRuleGroup(name);
    await loadRules();
  }

  async function applyRule() {
    const files = el("ruleFiles")
      .value.split("\n")
      .map((v) => v.trim())
      .filter(Boolean);
    const result = await api.ApplyRuleGroup(
      el("ruleAlias").value,
      files,
      el("ruleName").value.trim(),
      "add",
    );
    showToast(result.message);
  }

  return {
    openDebug,
    closeDebugModal,
    setDebugTab,
    runDebug,
    renderSingboxLogText,
    viewSingboxLog,
    closeSingboxLogModal,
    setSingboxLogAutoRefresh,
    diagnoseSingboxLogWithAI,
    refreshSingboxLog,
    copySingboxLog,
    clearSingboxLogView,
    loadRecords,
    openRecordModal,
    closeRecordModal,
    saveRecord,
    loadConnections,
    importConnections,
    clearConnections,
    exportConnections,
    loadRules,
    saveRule,
    applyRule,
  };
}
