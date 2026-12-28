export function createPortForwardController({
  state,
  $,
  esc,
  api,
  toast,
  uiConfirm,
  availableSSHHosts,
  hostDisplayName,
}) {
  function portForwardKindText(kind) {
    return (
      {
        local: "本地",
        remote: "远程",
        dynamic: "动态 SOCKS",
      }[String(kind || "").toLowerCase()] ||
      kind ||
      "转发"
    );
  }

  function setPortForwardStatus(message = "", bad = false) {
    const status = $("#portForwardStatus");
    if (!status) return;
    status.textContent = message;
    status.classList.toggle("bad", bad && Boolean(message));
  }

  function renderPortForwards() {
    const items = Array.isArray(state.portForwards) ? state.portForwards : [];
    const list = $("#portForwardList");
    if (!list) return;
    list.innerHTML = items.length
      ? items
          .map((item) => {
            const target = item.targetAddress ? ` → ${item.targetAddress}` : "";
            const error = item.lastError
              ? `<small class="bad" title="${esc(item.lastError)}">${esc(item.lastError)}</small>`
              : `<small>${esc(item.state || "运行中")}</small>`;
            return `<article class="port-forward-item"><div><b>${esc(portForwardKindText(item.kind))} · ${esc(hostDisplayName(item.hostId))}</b><span title="${esc((item.listenAddress || "") + target)}">${esc(item.listenAddress || "等待监听")}${esc(target)}</span>${error}</div><button class="stopPortForward" type="button" data-forward-id="${esc(item.id)}">停止</button></article>`;
          })
          .join("")
      : '<div class="port-forward-empty">暂无运行中的转发</div>';
  }

  async function refreshPortForwards(showError = true) {
    const button = $("#refreshPortForwards");
    const request = ++state.portForwardRequest;
    if (button) {
      button.disabled = true;
      button.textContent = "刷新中";
    }
    try {
      const items = (await api().ListPortForwards()) || [];
      if (request !== state.portForwardRequest) return false;
      state.portForwards = items;
      renderPortForwards();
      return true;
    } catch (error) {
      if (request !== state.portForwardRequest) return false;
      setPortForwardStatus(`读取失败：${String(error)}`, true);
      if (showError) toast(`读取端口转发失败：${String(error)}`, true);
      return false;
    } finally {
      if (request === state.portForwardRequest && button) {
        button.disabled = false;
        button.textContent = "刷新";
      }
    }
  }

  function updatePortForwardFields() {
    const kind = $("#portForwardKind").value;
    const dynamic = kind === "dynamic";
    document
      .querySelectorAll(".port-forward-target")
      .forEach((label) => label.classList.toggle("hidden", dynamic));
    $("#portForwardTargetHost").disabled = dynamic;
    $("#portForwardTargetPort").disabled = dynamic;
    $("#portForwardHint").textContent = {
      local: "本机监听后，经 SSH 访问远端目标。",
      remote: "服务器监听后，经 SSH 访问本机目标。",
      dynamic: "在监听地址创建 SOCKS5 代理，经所选 SSH 主机访问网络。",
    }[kind];
  }

  function isLoopbackListenHost(value) {
    const host = String(value || "")
      .trim()
      .toLowerCase()
      .replace(/^\[|\]$/g, "");
    return (
      host === "localhost" ||
      host === "::1" ||
      /^127(?:\.\d{1,3}){3}$/.test(host)
    );
  }

  async function openPortForwardDialog() {
    const hosts = availableSSHHosts();
    if (!hosts.length) return toast("请先添加可用的 SSH 主机", true);
    $("#portForwardHost").innerHTML = hosts
      .map(
        (host) =>
          `<option value="${esc(host.id)}">${esc(host.name || host.address)} · ${esc(host.address)}</option>`,
      )
      .join("");
    $("#portForwardHost").value = hosts.some(
      (host) => host.id === state.selected,
    )
      ? state.selected
      : hosts[0].id;
    $("#portForwardKind").value = "local";
    $("#portForwardListenHost").value = "127.0.0.1";
    $("#portForwardListenPort").value = "0";
    $("#portForwardTargetHost").value = "127.0.0.1";
    $("#portForwardTargetPort").value = "0";
    updatePortForwardFields();
    setPortForwardStatus("正在读取转发列表…");
    $("#portForwardModal").classList.remove("hidden");
    $("#portForwardHost").focus();
    if (await refreshPortForwards(false)) setPortForwardStatus();
  }

  async function startPortForward() {
    const kind = $("#portForwardKind").value;
    const listenHost = $("#portForwardListenHost").value.trim() || "127.0.0.1";
    const listenPort = Number($("#portForwardListenPort").value);
    const targetHost = $("#portForwardTargetHost").value.trim();
    const targetPort = Number($("#portForwardTargetPort").value);
    if (!Number.isInteger(listenPort) || listenPort < 0 || listenPort > 65535) {
      return setPortForwardStatus("监听端口必须在 0 到 65535 之间", true);
    }
    if (
      kind !== "dynamic" &&
      (!targetHost ||
        !Number.isInteger(targetPort) ||
        targetPort < 1 ||
        targetPort > 65535)
    ) {
      return setPortForwardStatus("本地/远程转发需要有效目标地址和端口", true);
    }
    let allowExternal = false;
    if (!isLoopbackListenHost(listenHost)) {
      allowExternal = await uiConfirm(
        `监听地址 ${listenHost}:${listenPort} 可能被其他设备访问。仅在确认防火墙和访问控制安全时继续。`,
        "确认外部监听",
      );
      if (!allowExternal) return;
    }
    const button = $("#startPortForward");
    button.disabled = true;
    button.textContent = "启动中…";
    setPortForwardStatus("正在建立 SSH 转发…");
    try {
      const item = await api().StartPortForward({
        hostId: $("#portForwardHost").value,
        kind,
        listenHost,
        listenPort,
        targetHost: kind === "dynamic" ? "" : targetHost,
        targetPort: kind === "dynamic" ? 0 : targetPort,
        allowExternal,
        connectTimeoutSeconds: 0,
        handshakeTimeoutSeconds: 0,
      });
      setPortForwardStatus(`已启动：${item.listenAddress || "等待监听"}`);
      await refreshPortForwards(false);
      toast("端口转发已启动");
    } catch (error) {
      setPortForwardStatus(`启动失败：${String(error)}`, true);
      toast(`端口转发启动失败：${String(error)}`, true);
    } finally {
      button.disabled = false;
      button.textContent = "启动转发";
    }
  }

  async function stopPortForward(button) {
    const id = button.dataset.forwardId;
    if (!id) return;
    const item = state.portForwards.find((forward) => forward.id === id);
    if (
      !(await uiConfirm(
        `确认停止${item ? ` ${portForwardKindText(item.kind)} · ${item.listenAddress}` : "该"}端口转发？`,
        "停止端口转发",
      ))
    )
      return;
    button.disabled = true;
    button.textContent = "停止中";
    try {
      await api().StopPortForward(id);
      setPortForwardStatus("转发已停止");
      await refreshPortForwards(false);
    } catch (error) {
      button.disabled = false;
      button.textContent = "停止";
      setPortForwardStatus(`停止失败：${String(error)}`, true);
      toast(`停止端口转发失败：${String(error)}`, true);
    }
  }

  function wirePortForwardEvents() {
    $("#portForwardBtn").onclick = openPortForwardDialog;
    $("#closePortForward").onclick = () =>
      $("#portForwardModal").classList.add("hidden");
    $("#portForwardKind").onchange = updatePortForwardFields;
    $("#refreshPortForwards").onclick = () => refreshPortForwards();
    $("#portForwardForm").onsubmit = (event) => {
      event.preventDefault();
      startPortForward();
    };
    $("#portForwardList").onclick = (event) => {
      const button = event.target.closest(".stopPortForward");
      if (button) stopPortForward(button);
    };
    $("#portForwardModal").onclick = (event) => {
      if (event.target === $("#portForwardModal")) {
        $("#portForwardModal").classList.add("hidden");
      }
    };
  }

  return {
    renderPortForwards,
    refreshPortForwards,
    openPortForwardDialog,
    wirePortForwardEvents,
  };
}
