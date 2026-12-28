export function createQuickCommandsController({
  state,
  $,
  esc,
  api,
  toast,
  uiConfirm,
  replaceSettings,
  updateQueueRunUI,
}) {
  function renderPresetCommands() {
    const items = state.settings?.quickCommands || [];
    const render = (target, commands, empty) => {
      $(target).innerHTML = commands.length
        ? commands
            .map((item) => {
              const queue = item.type === "queue";
              const running = queue && state.queueRun?.commandId === item.id;
              const disabled = queue && state.queueRun ? " disabled" : "";
              const title = `单击${queue ? "执行队列" : "填入命令输入框"}；右键编辑或删除`;
              return `<button class="preset-command${running ? " running" : ""}" type="button" data-id="${esc(item.id)}" data-type="${queue ? "queue" : "single"}" title="${title}" aria-busy="${running}"${disabled}>${esc(item.name)}</button>`;
            })
            .join("")
        : `<div class="host-empty"><b>${empty}</b></div>`;
    };
    render(
      "#presetCommandList",
      items.filter((item) => item.type !== "queue"),
      "暂无快捷命令",
    );
    render(
      "#queueCommandList",
      items.filter((item) => item.type === "queue"),
      "暂无队列快捷命令",
    );
    updateQueueRunUI();
  }

  function queueStepValues() {
    return [...document.querySelectorAll("#queueSteps input")].map(
      (input) => input.value,
    );
  }

  function updateQueueStepButtons() {
    const steps = [...document.querySelectorAll("#queueSteps .queue-step")];
    steps.forEach((step, index) => {
      step.querySelector('[data-action="up"]').disabled =
        state.quickCommandBusy || index === 0;
      step.querySelector('[data-action="down"]').disabled =
        state.quickCommandBusy || index === steps.length - 1;
      step.querySelector('[data-action="delete"]').disabled =
        state.quickCommandBusy;
    });
  }

  function renderQueueSteps(commands = [""], focusIndex = -1) {
    const values = commands.length ? commands : [""];
    $("#queueSteps").innerHTML = values
      .map(
        (command, index) =>
          `<div class="queue-step" data-index="${index}"><b>${index + 1}</b><input value="${esc(command)}" maxlength="4096" aria-label="第 ${index + 1} 条队列命令" placeholder="输入第 ${index + 1} 条命令"><span class="queue-step-actions"><button type="button" data-action="up" title="上移步骤" aria-label="上移第 ${index + 1} 步">↑</button><button type="button" data-action="down" title="下移步骤" aria-label="下移第 ${index + 1} 步">↓</button><button type="button" data-action="delete" title="删除步骤" aria-label="删除第 ${index + 1} 步">×</button></span></div>`,
      )
      .join("");
    updateQueueStepButtons();
    if (focusIndex >= 0) {
      requestAnimationFrame(() =>
        $("#queueSteps").querySelectorAll("input")[focusIndex]?.focus(),
      );
    }
  }

  function setQuickCommandBusy(busy, operation = "") {
    state.quickCommandBusy = busy;
    const form = $("#quickCommandForm");
    form.setAttribute("aria-busy", String(busy));
    form
      .querySelectorAll("input, textarea, select, button")
      .forEach((control) => {
        control.disabled = busy;
      });
    $("#saveQuickCommand").textContent =
      busy && operation === "save" ? "保存中…" : "保存";
    $("#deleteQuickCommand").textContent =
      busy && operation === "delete" ? "删除中…" : "删除";
    if (!busy) updateQueueStepButtons();
  }

  function closeQuickCommandModal() {
    if (state.quickCommandBusy) return;
    $("#quickCommandModal").classList.add("hidden");
  }

  function openQuickCommand(item = {}, type = "single") {
    if (state.quickCommandBusy) return;
    const commandType = item.type || type;
    $("#quickCommandId").value = item.id || "";
    $("#quickCommandType").value = commandType;
    $("#quickCommandName").value = item.name || "";
    $("#quickCommandValue").value = item.command || "";
    $("#quickCommandTitle").textContent = item.id
      ? `编辑${commandType === "queue" ? "队列快捷命令" : "快捷命令"}`
      : `添加${commandType === "queue" ? "队列快捷命令" : "快捷命令"}`;
    $("#singleCommandField").classList.toggle("hidden", commandType === "queue");
    $("#queueCommandField").classList.toggle("hidden", commandType !== "queue");
    $("#deleteQuickCommand").classList.toggle("hidden", !item.id);
    if (commandType === "queue") {
      renderQueueSteps((item.command || "").split(/\r?\n/).filter(Boolean));
      $("#queueTimeout").value = String(item.timeoutSeconds || 300);
      $("#queueRetries").value = String(
        Math.min(3, Math.max(0, item.retries || 0)),
      );
    }
    setQuickCommandBusy(false);
    $("#quickCommandModal").classList.remove("hidden");
    $("#quickCommandName").focus();
  }

  function wireQuickCommandEditorEvents() {
    $("#cancelQuickCommand").onclick = closeQuickCommandModal;
    $("#quickCommandModal").onkeydown = (event) => {
      if (event.key !== "Escape" || state.quickCommandBusy) return;
      event.preventDefault();
      closeQuickCommandModal();
    };
    $("#deleteQuickCommand").onclick = async () => {
      if (state.quickCommandBusy) return;
      const id = $("#quickCommandId").value;
      const item = (state.settings.quickCommands || []).find(
        (command) => command.id === id,
      );
      if (!item) return;
      const label = item.type === "queue" ? "队列快捷命令" : "快捷命令";
      if (!(await uiConfirm(`确认删除${label}“${item.name}”？`, `删除${label}`)))
        return;
      setQuickCommandBusy(true, "delete");
      try {
        replaceSettings(await api().DeleteQuickCommand(id));
        $("#quickCommandModal").classList.add("hidden");
        renderPresetCommands();
        toast(`${label}已删除`);
      } catch (error) {
        toast(String(error), true);
      } finally {
        setQuickCommandBusy(false);
      }
    };
    $("#stopQueue").onclick = async () => {
      const run = state.queueRun;
      if (!run || run.cancelled) return;
      run.cancelled = true;
      updateQueueRunUI();
      try {
        await api().StopQueue(run.id);
      } catch (error) {
        toast(`停止队列失败：${String(error)}`, true);
      }
    };
    $("#addQueueStep").onclick = () => {
      const values = queueStepValues();
      values.push("");
      renderQueueSteps(values, values.length - 1);
    };
    $("#queueSteps").onclick = (event) => {
      const button = event.target.closest("button[data-action]");
      const step = button?.closest(".queue-step");
      if (!button || !step) return;
      const values = queueStepValues();
      const index = Number(step.dataset.index);
      let focusIndex = index;
      switch (button.dataset.action) {
        case "up":
          if (index <= 0) return;
          [values[index - 1], values[index]] = [values[index], values[index - 1]];
          focusIndex = index - 1;
          break;
        case "down":
          if (index >= values.length - 1) return;
          [values[index + 1], values[index]] = [values[index], values[index + 1]];
          focusIndex = index + 1;
          break;
        case "delete":
          values.splice(index, 1);
          if (!values.length) values.push("");
          focusIndex = Math.min(index, values.length - 1);
          break;
        default:
          return;
      }
      renderQueueSteps(values, focusIndex);
    };
    $("#queueSteps").onkeydown = (event) => {
      if (
        event.key !== "Enter" ||
        event.isComposing ||
        !event.target.matches("input")
      )
        return;
      event.preventDefault();
      const values = queueStepValues();
      const index = Number(event.target.closest(".queue-step").dataset.index);
      values.splice(index + 1, 0, "");
      renderQueueSteps(values, index + 1);
    };
    $("#quickCommandForm").onsubmit = async (e) => {
      e.preventDefault();
      if (state.quickCommandBusy) return;
      setQuickCommandBusy(true, "save");
      try {
        const editing = Boolean($("#quickCommandId").value);
        const queue = $("#quickCommandType").value === "queue";
        const label = queue ? "队列快捷命令" : "快捷命令";
        const command = queue
          ? queueStepValues()
              .map((value) => value.trim())
              .filter(Boolean)
              .join("\n")
          : $("#quickCommandValue").value.trim();
        if (!command) throw new Error("请至少填写一条命令");
        replaceSettings(
          await api().SaveQuickCommand({
            id: $("#quickCommandId").value,
            name: $("#quickCommandName").value.trim(),
            command,
            type: $("#quickCommandType").value,
            timeoutSeconds: queue ? Number($("#queueTimeout").value) || 300 : 0,
            retries: queue ? Number($("#queueRetries").value) || 0 : 0,
          }),
        );
        $("#quickCommandModal").classList.add("hidden");
        renderPresetCommands();
        toast(editing ? `${label}已更新` : `${label}已保存`);
      } catch (x) {
        toast(String(x), true);
      } finally {
        setQuickCommandBusy(false);
      }
    };
  }

  return {
    renderPresetCommands,
    openQuickCommand,
    closeQuickCommandModal,
    wireQuickCommandEditorEvents,
  };
}
