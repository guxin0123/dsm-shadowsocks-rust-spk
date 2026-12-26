"use strict";

(() => {
  const $ = (id) => document.getElementById(id);
  const stateLabels = {
    unconfigured: "尚未配置",
    disabled: "已停用",
    starting: "正在启动",
    running: "运行中",
    stopping: "正在停止",
    backoff: "等待自动重试",
    error: "运行异常",
  };
  const stateTones = {
    unconfigured: "neutral",
    disabled: "neutral",
    starting: "warn",
    running: "ok",
    stopping: "warn",
    backoff: "warn",
    error: "bad",
  };
  const modeLabels = {
    tcp_and_udp: "TCP + UDP",
    tcp_only: "仅 TCP",
    udp_only: "仅 UDP",
  };
  const fieldIds = {
    listen_address: "f-address",
    port: "f-port",
    method: "f-method",
    mode: "f-mode",
    password: "f-password",
  };
  const actionable = [
    "btn-enable", "btn-restart", "btn-retry", "btn-disable", "btn-save",
    "btn-save-enable", "btn-logs-refresh", "btn-logs-clear", "btn-share",
    "btn-generate-password", "btn-toggle-password",
  ];

  let appState = null;
  let configState = null;
  let synoToken = null;
  let busy = false;
  let accessBlocked = false;
  let serviceUnavailable = false;
  let initialized = false;
  let hostTouched = false;
  let toastTimer = null;
  let polling = false;
  let currentShareURI = "";
  let addressPresetKey = "";

  // Clicks inside this iframe do not bubble to the DSM desktop, so ask the
  // host application window to come forward. This deliberately does not call
  // Ext's toFront(), which would move keyboard focus out of the iframe input.
  function raiseDsmWindow() {
    try {
      var host = window.top;
      if (!host || host === window) return;
      var sds = host.SYNO && host.SYNO.SDS;
      if (!sds) return;
      var win = sds.ShadowsocksRustWindow;
      if (!win && sds.AppMgr && sds.AppMgr.getByAppName) {
        var apps = sds.AppMgr.getByAppName("com.dsmssrust.ShadowsocksRust.AppInstance") || [];
        var inst = apps.length ? apps[0] : null;
        if (inst && inst.window) win = inst.window;
      }
      if (!win || !win.el) return;
      if (typeof win.raiseWindow === "function") {
        win.raiseWindow();
        return;
      }
      // Fallback for an older dsm-wrapper.js already held by a running DSM page.
      var mgr = (sds.WindowMgr && sds.WindowMgr.bringToFront) ? sds.WindowMgr : win.manager;
      if (mgr && mgr.bringToFront) mgr.bringToFront(win);
      var maxZ = 0;
      var nodes = host.document.querySelectorAll(".x-window, .syno-app-win");
      for (var i = 0; i < nodes.length; i++) {
        var z = parseInt(host.getComputedStyle(nodes[i]).zIndex, 10);
        if (z > maxZ) maxZ = z;
      }
      if (win.setZIndex) win.setZIndex(maxZ + 10);
      else win.el.setStyle("z-index", String(maxZ + 10));
      if (mgr && mgr.getActive && mgr.getActive() !== win && win.setActive) {
        win.setActive(true);
      }
    } catch (e) {
      /* Parent page is unavailable when the page is opened outside DSM. */
    }
  }
  document.addEventListener("mousedown", raiseDsmWindow, true);
  document.addEventListener("touchstart", raiseDsmWindow, true);
  document.addEventListener("focusin", raiseDsmWindow, true);

  class UiError extends Error {
    constructor(code, message, fields) {
      super(message);
      this.name = "UiError";
      this.code = code || "APP";
      this.fields = fields || {};
    }
  }

  function formatError(error) {
    if (error && error.fields && Object.keys(error.fields).length > 0) {
      const details = Object.values(error.fields).filter(Boolean);
      if (details.length > 0) return details.join("；");
    }
    return error && error.message ? error.message : "操作失败，请查看日志。";
  }

  async function getSynoToken(force) {
    if (synoToken && !force) return synoToken;
    let response;
    try {
      response = await fetch("/webman/login.cgi?enable_syno_token=yes", {
        cache: "no-store",
        credentials: "same-origin",
      });
    } catch (error) {
      throw new UiError("NETWORK", "无法连接 DSM Web 服务，请检查网络后重试。");
    }
    let payload = null;
    try {
      payload = await response.json();
    } catch (error) {
      payload = null;
    }
    if (!response.ok || !payload || !payload.success || typeof payload.SynoToken !== "string" || !payload.SynoToken) {
      synoToken = null;
      throw new UiError("AUTH", "DSM 登录会话无效或已过期，请重新登录 DSM 后刷新此窗口。");
    }
    synoToken = payload.SynoToken;
    return synoToken;
  }

  async function api(op, method = "GET", body = null) {
    let refreshed = false;
    for (;;) {
      const token = await getSynoToken(refreshed);
      const options = {
        method,
        cache: "no-store",
        credentials: "same-origin",
        headers: { "X-Syno-Token": token },
      };
      if (method === "POST") {
        options.headers["Content-Type"] = "application/json";
        options.body = JSON.stringify(body || {});
      }
      let response;
      try {
        response = await fetch("cgi/api.cgi?op=" + encodeURIComponent(op), options);
      } catch (error) {
        throw new UiError("NETWORK", "无法连接 DSM Web 服务，请检查网络后重试。");
      }
      if ((response.status === 401 || response.status === 403) && !refreshed) {
        synoToken = null;
        refreshed = true;
        continue;
      }
      const contentType = (response.headers.get("content-type") || "").toLowerCase();
      if (!contentType.includes("application/json")) {
        if (response.status === 401) {
          synoToken = null;
          throw new UiError("AUTH", "DSM 登录会话已过期，请重新登录 DSM 后刷新此窗口。");
        }
        if (response.status === 403) {
          throw new UiError("FORBIDDEN", "当前 DSM 账号没有本地管理员权限，或会话令牌无效。");
        }
        throw new UiError("HTTP", "DSM 返回了异常响应（HTTP " + response.status + "）。");
      }
      let payload;
      try {
        payload = await response.json();
      } catch (error) {
        throw new UiError("HTTP", "控制服务返回了无法解析的数据（HTTP " + response.status + "）。");
      }
      if (!payload || typeof payload.ok !== "boolean") {
        throw new UiError("HTTP", "控制服务返回了不完整的数据。");
      }
      if (!response.ok) {
        throw new UiError("HTTP", "请求失败（HTTP " + response.status + "）。");
      }
      if (!payload.ok) {
        const detail = payload.error || {};
        throw new UiError(detail.code || "APP", detail.message || "操作失败。", detail.fields || {});
      }
      return payload.data;
    }
  }

  function showToast(message, isError = false) {
    const toast = $("toast");
    window.clearTimeout(toastTimer);
    toast.textContent = message;
    toast.classList.toggle("error", Boolean(isError));
    toast.classList.add("show");
    toastTimer = window.setTimeout(() => toast.classList.remove("show"), 4200);
  }

  function showGlobal(message) {
    $("global-message-text").textContent = message;
    $("global-message").classList.remove("hidden");
  }

  function clearGlobal() {
    $("global-message").classList.add("hidden");
  }

  function clearFormError() {
    $("form-error").classList.add("hidden");
    $("form-error").textContent = "";
    Object.values(fieldIds).forEach((id) => $(id).removeAttribute("aria-invalid"));
  }

  function showFormError(error) {
    const target = $("form-error");
    target.textContent = formatError(error);
    target.classList.remove("hidden");
    Object.values(fieldIds).forEach((id) => $(id).removeAttribute("aria-invalid"));
    if (error && error.fields) {
      Object.keys(error.fields).forEach((key) => {
        if (fieldIds[key]) $(fieldIds[key]).setAttribute("aria-invalid", "true");
      });
    }
  }

  function setActionButtonsDisabled(disabled) {
    actionable.forEach((id) => { $(id).disabled = disabled; });
  }

  function updateControls() {
    const blocked = busy || accessBlocked || serviceUnavailable;
    const hasConfig = Boolean(appState && appState.configured);
    const enabled = Boolean(appState && appState.enabled);
    const proxyState = appState && appState.proxy ? appState.proxy.state : "";

    $("btn-enable").classList.toggle("hidden", !(hasConfig && !enabled));
    $("btn-disable").classList.toggle("hidden", !enabled);
    $("btn-restart").classList.toggle("hidden", !(enabled && proxyState === "running"));
    $("btn-retry").classList.toggle("hidden", !(enabled && (proxyState === "error" || proxyState === "backoff")));
    $("btn-save-enable").classList.toggle("hidden", enabled);

    $("btn-save").textContent = enabled ? "保存并应用" : "保存配置";
    setActionButtonsDisabled(blocked);
    $("btn-share").disabled = blocked || !hasConfig || !$("share-host").value.trim();
    $("btn-enable").disabled = blocked || !hasConfig;
    $("btn-disable").disabled = blocked || !enabled;
    $("btn-restart").disabled = blocked || !(enabled && proxyState === "running");
    $("btn-retry").disabled = blocked || !(enabled && (proxyState === "error" || proxyState === "backoff"));
    $("btn-toggle-password").disabled = false;
    $("btn-retry-load").disabled = busy;
    $("btn-copy-uri").disabled = !currentShareURI;
    $("btn-hide-share").disabled = !currentShareURI;
  }

  function displayTime(value) {
    if (!value) return "—";
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return value;
    return date.toLocaleString("zh-CN", { hour12: false });
  }

  function formatEndpoint(config) {
    if (!config) return "—";
    const address = config.listen_address.includes(":") && !config.listen_address.startsWith("[")
      ? "[" + config.listen_address + "]" : config.listen_address;
    return address + ":" + config.port;
  }

  function describeProxy(status) {
    const value = status.proxy || {};
    const state = value.state || "unconfigured";
    switch (state) {
      case "unconfigured": return "尚未保存服务配置。请先填写并保存右侧配置。";
      case "disabled": return "配置已保存，代理当前未启用。";
      case "starting": return "正在启动 ssserver 并检查本机监听。";
      case "running": return "ssserver 已启动，NAS 本机端口正在监听。";
      case "stopping": return "正在停止代理进程。";
      case "backoff": return "ssserver 意外退出，将在稍后自动重试。";
      case "error": return status.config_error || value.last_error || "服务未正常运行，请查看下方日志。";
      default: return "状态未知，请查看下方日志。";
    }
  }

  function addAddressPreset(container, title, value) {
    const button = document.createElement("button");
    button.type = "button";
    button.className = "address-preset";
    button.dataset.value = value;
    button.title = "将监听地址设为 " + value;
    const label = document.createElement("span");
    label.className = "address-preset-title";
    label.textContent = title;
    const address = document.createElement("code");
    address.className = "address-preset-value";
    address.textContent = value;
    button.append(label, address);
    button.addEventListener("click", () => {
      $("f-address").value = value;
      updateAddressPresetState();
      $("f-address").focus();
    });
    container.appendChild(button);
  }

  function updateAddressPresetState() {
    const current = $("f-address").value.trim();
    document.querySelectorAll("#address-presets .address-preset").forEach((button) => {
      button.setAttribute("aria-pressed", button.dataset.value === current ? "true" : "false");
    });
  }

  function renderAddressPresets(status) {
    const addresses = Array.isArray(status.detected_addresses) ? status.detected_addresses : [];
    const ipv4 = addresses.filter((address) => !address.includes(":"));
    const ipv6 = addresses.filter((address) => address.includes(":"));
    const key = ipv4.join(",") + "|" + ipv6.join(",");
    const container = $("address-presets");
    if (key !== addressPresetKey) {
      addressPresetKey = key;
      container.replaceChildren();
      addAddressPreset(container, "全部监听（IPv4）", "0.0.0.0");
      addAddressPreset(container, "全部监听（IPv6）", "::");
      ipv4.forEach((address) => addAddressPreset(container, "本机 IPv4", address));
      ipv6.forEach((address) => addAddressPreset(container, "本机 IPv6", address));
    }
    updateAddressPresetState();
  }

  function renderStatus(status) {
    const proxy = status.proxy || {};
    const state = proxy.state || "unconfigured";
    const label = stateLabels[state] || "状态未知";
    const tone = stateTones[state] || "neutral";
    const heading = $("proxy-heading");
    const header = $("header-status");
    const dot = $("state-dot");
    heading.textContent = label;
    $("proxy-summary").textContent = describeProxy(status);
    header.textContent = label;
    header.className = "pill " + (tone === "ok" ? "ok" : tone === "warn" ? "warn" : tone === "bad" ? "bad" : "neutral");
    dot.className = "state-dot " + (tone === "ok" ? "ok" : tone === "warn" ? "warn" : tone === "bad" ? "bad" : "neutral");
    $("version").textContent = "套件 " + status.version + " · ssserver " + status.upstream_version;

    const cfg = status.config;
    $("endpoint-display").textContent = cfg ? formatEndpoint(cfg) : "尚未配置";
    $("cipher-display").textContent = cfg ? cfg.method + " · " + (modeLabels[cfg.mode] || cfg.mode) : "—";
    const lastError = status.config_error || proxy.last_error || "";
    $("last-error").classList.toggle("hidden", !lastError);
    $("last-error-text").textContent = lastError;
    $("control-ids").textContent = status.control.pid + " / " + status.control.uid;
    $("proxy-pid").textContent = proxy.pid ? String(proxy.pid) : "—";
    $("started-at").textContent = displayTime(proxy.started_at);
    $("failure-count").textContent = String(status.failures || 0);

    const datalist = $("detected-hosts");
    datalist.replaceChildren();
    (status.detected_addresses || []).forEach((address) => {
      const option = document.createElement("option");
      option.value = address;
      datalist.appendChild(option);
    });
    renderAddressPresets(status);
    initializeShareHost(status);
  }

  function initializeShareHost(status) {
    if (hostTouched || $("share-host").value.trim()) return;
    const locationName = window.location.hostname.replace(/^\[|\]$/g, "");
    const localNames = ["localhost", "127.0.0.1", "::1"];
    let suggestion = "";
    if (locationName && !localNames.includes(locationName.toLowerCase())) suggestion = locationName;
    if (!suggestion) suggestion = (status.detected_addresses || [])[0] || "";
    $("share-host").value = suggestion;
  }

  function renderConfig(config) {
    configState = config;
    $("f-address").value = config.listen_address;
    $("f-port").value = String(config.port);
    $("f-method").value = config.method;
    $("f-mode").value = config.mode;
    $("f-password").value = "";
    $("f-password").type = "password";
    $("btn-toggle-password").textContent = "显示";
    $("btn-toggle-password").setAttribute("aria-pressed", "false");
    $("f-password").placeholder = config.password_set ? "留空保持不变" : "至少 12 个字符";
    $("password-help").textContent = config.password_set
      ? "当前已设置密码（" + config.password_length + " 个字符）。留空表示保持不变；填写新值会替换。"
      : "尚未设置密码。请输入至少 12 个字符，或点击“随机生成”。";
    const label = !config.configured ? "尚未配置" : (appState && appState.enabled ? "已保存并启用" : "已保存，未启用");
    $("config-mode-label").textContent = label;
    updateAddressPresetState();
    clearFormError();
    updateControls();
  }

  function readForm(enabled) {
    const port = Number($("f-port").value);
    return {
      enabled,
      listen_address: $("f-address").value.trim(),
      port,
      method: $("f-method").value,
      mode: $("f-mode").value,
      password: $("f-password").value,
    };
  }

  async function refreshStatus() {
    const status = await api("status");
    appState = status;
    renderStatus(status);
    const label = !status.config || !status.config.configured ? "尚未配置" : (status.enabled ? "已保存并启用" : "已保存，未启用");
    $("config-mode-label").textContent = label;
    return status;
  }

  async function loadLogs(showMessage = false) {
    const data = await api("logs");
    const service = Array.isArray(data.service) ? data.service : [];
    const control = Array.isArray(data.control) ? data.control : [];
    $("log-service").textContent = service.length ? service.join("\n") : "暂无代理服务日志。";
    $("log-control").textContent = control.length ? control.join("\n") : "暂无控制日志。";
    if (showMessage) showToast("日志已刷新");
  }

  async function loadLogsQuietly() {
    try {
      await loadLogs(false);
    } catch (error) {
      // Status polling will report a lost control plane; log refresh is best effort.
    }
  }

  async function loadAll(announce = false) {
    if (busy) return;
    try {
      const status = await refreshStatus();
      const config = await api("config");
      renderConfig(config);
      await loadLogs(false);
      initialized = true;
      accessBlocked = false;
      serviceUnavailable = false;
      clearGlobal();
      updateControls();
      if (announce) showToast("状态已刷新");
      return status;
    } catch (error) {
      handleLoadError(error);
      return null;
    }
  }

  function handleLoadError(error) {
    if (error.code === "FORBIDDEN" || error.code === "AUTH") {
      accessBlocked = true;
    } else if (error.code === "control_unavailable") {
      serviceUnavailable = true;
      $("header-status").textContent = "套件服务未运行";
      $("header-status").className = "pill bad";
      $("proxy-heading").textContent = "套件服务未运行";
      $("proxy-summary").textContent = "请先在 DSM 的 Package Center 启动 ShadowsocksRust 套件。";
    } else if (error.code === "NETWORK") {
      $("header-status").textContent = "连接中断";
      $("header-status").className = "pill bad";
    }
    showGlobal(formatError(error));
    updateControls();
  }

  async function saveConfig(enabled) {
    if (busy) return;
    const payload = readForm(enabled);
    if (!configState || !configState.password_set) {
      if (!payload.password) {
        showFormError(new UiError("validation_error", "请输入至少 12 个字符的密码，或点击“随机生成”。", { password: "请输入或生成连接密码。" }));
        $("f-password").focus();
        return;
      }
    }
    clearFormError();
    busy = true;
    updateControls();
    try {
      await api("config", "POST", payload);
      hideShareResult();
      await refreshStatus();
      const config = await api("config");
      renderConfig(config);
      await loadLogsQuietly();
      showToast(enabled ? "配置已保存并启用" : "配置已保存");
    } catch (error) {
      showFormError(error);
      try { await refreshStatus(); } catch (refreshError) { /* original form error stays visible */ }
    } finally {
      busy = false;
      updateControls();
    }
  }

  async function runAction(action, confirmation, successMessage) {
    if (busy) return;
    if (confirmation && !window.confirm(confirmation)) return;
    busy = true;
    updateControls();
    try {
      const status = await api("action", "POST", { action });
      appState = status;
      renderStatus(status);
      if (action === "disable") hideShareResult();
      await loadLogsQuietly();
      showToast(successMessage);
    } catch (error) {
      if (error.code === "FORBIDDEN" || error.code === "AUTH") {
        accessBlocked = true;
      }
      showToast(formatError(error), true);
      try { await refreshStatus(); } catch (refreshError) { /* keep original error toast */ }
    } finally {
      busy = false;
      updateControls();
    }
  }

  function generatePassword() {
    const bytes = new Uint8Array(24);
    if (!window.crypto || !window.crypto.getRandomValues) {
      showToast("当前浏览器无法生成安全随机密码，请手动输入高熵密码。", true);
      return;
    }
    window.crypto.getRandomValues(bytes);
    let binary = "";
    bytes.forEach((value) => { binary += String.fromCharCode(value); });
    const password = window.btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/g, "");
    $("f-password").value = password;
    $("f-password").type = "text";
    $("btn-toggle-password").textContent = "隐藏";
    $("btn-toggle-password").setAttribute("aria-pressed", "true");
    showToast("已生成随机密码。请点击“保存配置”或“保存并启用”。");
  }

  function hideShareResult() {
    currentShareURI = "";
    $("share-uri").value = "";
    $("share-endpoint").textContent = "";
    $("share-result").classList.add("hidden");
    const canvas = $("share-qr");
    const context = canvas.getContext("2d");
    if (context) context.clearRect(0, 0, canvas.width, canvas.height);
    updateControls();
  }

  function drawQR(text) {
    if (typeof window.qrcode !== "function") throw new UiError("QR", "本地二维码组件未加载，请刷新页面后重试。");
    const qr = window.qrcode(0, "M");
    qr.addData(text);
    qr.make();
    const count = qr.getModuleCount();
    const canvas = $("share-qr");
    const cssSize = 280;
    const ratio = Math.min(window.devicePixelRatio || 1, 2);
    canvas.width = cssSize * ratio;
    canvas.height = cssSize * ratio;
    const context = canvas.getContext("2d");
    context.setTransform(ratio, 0, 0, ratio, 0, 0);
    context.fillStyle = "#ffffff";
    context.fillRect(0, 0, cssSize, cssSize);
    const quiet = 4;
    const moduleSize = Math.max(2, Math.floor((cssSize - 24) / (count + quiet * 2)));
    const symbolSize = moduleSize * (count + quiet * 2);
    const origin = Math.floor((cssSize - symbolSize) / 2);
    context.fillStyle = "#10283e";
    for (let row = 0; row < count; row += 1) {
      for (let col = 0; col < count; col += 1) {
        if (qr.isDark(row, col)) {
          context.fillRect(origin + (col + quiet) * moduleSize, origin + (row + quiet) * moduleSize, moduleSize, moduleSize);
        }
      }
    }
  }

  async function generateShareLink() {
    if (busy) return;
    const host = $("share-host").value.trim();
    if (!host) {
      showToast("请先填写客户端实际连接的 NAS 地址或域名。", true);
      $("share-host").focus();
      return;
    }
    busy = true;
    updateControls();
    try {
      const data = await api("share-link", "POST", { host });
      currentShareURI = data.uri;
      $("share-uri").value = data.uri;
      $("share-endpoint").textContent = data.host + ":" + data.port + " · " + data.method + " · " + (modeLabels[data.mode] || data.mode);
      drawQR(data.uri);
      $("share-result").classList.remove("hidden");
      $("share-result").scrollIntoView({ block: "nearest" });
    } catch (error) {
      hideShareResult();
      showToast(formatError(error), true);
    } finally {
      busy = false;
      updateControls();
    }
  }

  async function copyShareLink() {
    const text = $("share-uri").value;
    if (!text) return;
    let copied = false;
    if (navigator.clipboard && window.isSecureContext) {
      try {
        await navigator.clipboard.writeText(text);
        copied = true;
      } catch (error) {
        copied = false;
      }
    }
    if (!copied) {
      try {
        const field = $("share-uri");
        field.focus();
        field.select();
        copied = document.execCommand("copy");
      } catch (error) {
        copied = false;
      }
    }
    showToast(copied ? "连接链接已复制" : "无法自动复制，请手动选择链接文本。", !copied);
  }

  async function pollStatus() {
    if (!initialized || busy || polling || accessBlocked || document.hidden) return;
    polling = true;
    const previousState = appState && appState.proxy ? appState.proxy.state : null;
    const previousEnabled = appState ? appState.enabled : null;
    try {
      const status = await refreshStatus();
      if (serviceUnavailable || accessBlocked) {
        serviceUnavailable = false;
        clearGlobal();
        initialized = true;
      }
      updateControls();
      if (previousState !== status.proxy.state || previousEnabled !== status.enabled) await loadLogsQuietly();
    } catch (error) {
      if (error.code === "AUTH" || error.code === "FORBIDDEN") {
        accessBlocked = true;
        showGlobal(formatError(error));
        updateControls();
      } else if (error.code === "control_unavailable") {
        serviceUnavailable = true;
        $("header-status").textContent = "套件服务未运行";
        $("header-status").className = "pill bad";
        $("proxy-heading").textContent = "套件服务未运行";
        $("proxy-summary").textContent = "请先在 DSM 的 Package Center 启动 ShadowsocksRust 套件。";
        showGlobal(formatError(error));
        updateControls();
      } else if (error.code === "NETWORK") {
        $("header-status").textContent = "连接中断";
        $("header-status").className = "pill bad";
      }
    } finally {
      polling = false;
    }
  }

  function bindEvents() {
    $("config-form").addEventListener("submit", (event) => {
      event.preventDefault();
      saveConfig(false);
    });
    $("f-address").addEventListener("input", updateAddressPresetState);
    $("btn-save-enable").addEventListener("click", () => saveConfig(true));
    $("btn-enable").addEventListener("click", () => runAction("enable", "", "代理已启用"));
    $("btn-restart").addEventListener("click", () => runAction(
      "restart", "重启会短暂中断已连接的客户端。确定重启代理吗？", "代理已重启"
    ));
    $("btn-retry").addEventListener("click", () => runAction("retry", "", "已重新尝试启动代理"));
    $("btn-disable").addEventListener("click", () => runAction(
      "disable", "停用后已连接的客户端会断开，代理端口将停止监听。确定停用吗？", "代理已停用"
    ));
    $("btn-logs-refresh").addEventListener("click", async () => {
      if (busy) return;
      busy = true;
      updateControls();
      try { await loadLogs(true); } catch (error) { showToast(formatError(error), true); } finally {
        busy = false;
        updateControls();
      }
    });
    $("btn-logs-clear").addEventListener("click", () => runAction(
      "clear_logs", "确定清空套件的运行日志吗？此操作不能撤销。", "日志已清空"
    ));
    $("btn-retry-load").addEventListener("click", () => loadAll(false));
    $("btn-generate-password").addEventListener("click", generatePassword);
    $("btn-toggle-password").addEventListener("click", () => {
      const field = $("f-password");
      const reveal = field.type === "password";
      field.type = reveal ? "text" : "password";
      $("btn-toggle-password").textContent = reveal ? "隐藏" : "显示";
      $("btn-toggle-password").setAttribute("aria-pressed", reveal ? "true" : "false");
    });
    $("btn-share").addEventListener("click", generateShareLink);
    $("share-host").addEventListener("input", () => {
      hostTouched = true;
      hideShareResult();
      updateControls();
    });
    $("btn-copy-uri").addEventListener("click", copyShareLink);
    $("btn-hide-share").addEventListener("click", hideShareResult);
    document.addEventListener("visibilitychange", () => { if (!document.hidden) pollStatus(); });
    initSectionNav();
  }

  function setActiveNav(sectionId) {
    document.querySelectorAll(".side-nav .nav-item").forEach((item) => {
      const active = item.dataset.section === sectionId;
      item.classList.toggle("active", active);
      if (active) item.setAttribute("aria-current", "page");
      else item.removeAttribute("aria-current");
    });
  }

  function initSectionNav() {
    const items = Array.from(document.querySelectorAll(".side-nav .nav-item"));
    const sections = items
      .map((item) => document.getElementById(item.dataset.section))
      .filter(Boolean);
    if (!items.length || !sections.length) return;
    items.forEach((item) => {
      item.addEventListener("click", (event) => {
        event.preventDefault();
        const target = document.getElementById(item.dataset.section);
        if (!target) return;
        setActiveNav(item.dataset.section);
        const reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
        target.scrollIntoView({ behavior: reduceMotion ? "auto" : "smooth", block: "start" });
      });
    });
    let ticking = false;
    function syncFromScroll() {
      ticking = false;
      let current = sections[0].id;
      const threshold = Math.min(150, window.innerHeight * 0.24);
      for (const section of sections) {
        if (section.getBoundingClientRect().top <= threshold) current = section.id;
      }
      const root = document.documentElement;
      if (window.innerHeight + window.scrollY >= root.scrollHeight - 4) current = sections[sections.length - 1].id;
      setActiveNav(current);
    }
    function requestSync() {
      if (ticking) return;
      ticking = true;
      window.requestAnimationFrame(syncFromScroll);
    }
    window.addEventListener("scroll", requestSync, { passive: true });
    window.addEventListener("resize", requestSync);
    syncFromScroll();
  }

  async function start() {
    bindEvents();
    setActionButtonsDisabled(true);
    initialized = true;
    await loadAll(false);
    window.setInterval(pollStatus, 3000);
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", start, { once: true });
  } else {
    start();
  }
})();
