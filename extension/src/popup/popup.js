// 0key Companion / 0key助手 - Popup 面板（Native Messaging 配对引导 + 一键导入 + 多语言）

(function () {
  "use strict";

  const contentEl = document.getElementById("content");
  const rescanBtn = document.getElementById("btn-rescan");
  const brandTitleEl = document.getElementById("brand-title");

  let activeTabId = null;
  let lastScan = null;
  let nativeStatus = null; // { connected, version, extensionId, error }
  let batchSummaryMsg = null; // { ok, text }
  const tokenStates = new Map(); // tokenId -> { mode: 'preview'|'imported', ok, key, method, payload, importResult, error, showPlain }

  function t(key, ...subs) {
    try {
      if (typeof chrome !== "undefined" && chrome.i18n && chrome.i18n.getMessage) {
        const msg = chrome.i18n.getMessage(key, subs.map((s) => String(s ?? "")));
        if (msg) return msg;
      }
    } catch {
      // ignore
    }
    return key;
  }

  // 初始化标题与按钮多语言
  document.title = t("extName");
  if (brandTitleEl) brandTitleEl.textContent = t("extName");
  if (rescanBtn) {
    rescanBtn.textContent = t("refresh");
    rescanBtn.title = t("refreshTitle");
  }

  function escapeHtml(str) {
    return String(str ?? "")
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  async function getActiveTab() {
    const tabs = await chrome.tabs.query({ active: true, currentWindow: true });
    return tabs && tabs[0] ? tabs[0] : null;
  }

  function sendToTab(tabId, message) {
    return new Promise((resolve, reject) => {
      chrome.tabs.sendMessage(tabId, message, (resp) => {
        if (chrome.runtime.lastError) {
          reject(new Error(chrome.runtime.lastError.message));
          return;
        }
        resolve(resp);
      });
    });
  }

  function sendRuntime(message) {
    return new Promise((resolve) => {
      chrome.runtime.sendMessage(message, (resp) => {
        if (chrome.runtime.lastError) {
          resolve({
            ok: false,
            connected: false,
            extensionId: chrome.runtime.id,
            error: chrome.runtime.lastError.message
          });
          return;
        }
        resolve(resp || { ok: false, connected: false, extensionId: chrome.runtime.id });
      });
    });
  }

  function renderHostBar() {
    if (!nativeStatus) {
      return `
        <div class="host-bar">
          <div class="host-bar-row">
            <span class="host-status"><span class="status-dot"></span>${escapeHtml(t("hostConnecting"))}</span>
          </div>
        </div>
      `;
    }

    if (nativeStatus.connected && nativeStatus.ok) {
      return `
        <div class="host-bar">
          <div class="host-bar-row">
            <span class="host-status">
              <span class="status-dot connected"></span>
              ${escapeHtml(t("hostConnected"))}${nativeStatus.version && nativeStatus.version !== "dev" ? ` <span class="muted mono">v${escapeHtml(nativeStatus.version)}</span>` : ""}
            </span>
            <span class="pill pill-green">${escapeHtml(t("pairedBadge"))}</span>
          </div>
        </div>
      `;
    }

    const extId = nativeStatus.extensionId || chrome.runtime.id;
    const installCmd = `0key extension install-host --id ${extId}`;
    const errDetail = nativeStatus.error
      ? `<div class="muted mono" style="margin-top: 6px; font-size: 11px; word-break: break-all;">${escapeHtml(nativeStatus.error)}</div>`
      : "";
    return `
      <div class="host-bar">
        <div class="host-bar-row">
          <span class="host-status"><span class="status-dot disconnected"></span>${escapeHtml(t("hostUnpaired"))}</span>
          <span class="pill pill-amber">${escapeHtml(t("unpairedBadge"))}</span>
        </div>
        <div class="pair-guide">${t("pairGuideHtml")}</div>
        <div class="pair-id-row">
          <span class="pair-id-text" title="${escapeHtml(extId)}">${escapeHtml(extId)}</span>
          <button id="btn-copy-ext-id" class="btn btn-primary">${escapeHtml(t("copyExtId"))}</button>
        </div>
        ${errDetail}
        <details class="cli-details">
          <summary>${escapeHtml(t("cliAdvanced"))}</summary>
          <div class="cmd-box">${escapeHtml(installCmd)}</div>
        </details>
      </div>
    `;
  }

  function bindHostBarInteractions() {
    const copyIdBtn = document.getElementById("btn-copy-ext-id");
    if (copyIdBtn) {
      const extId = (nativeStatus && nativeStatus.extensionId) || chrome.runtime.id;
      copyIdBtn.addEventListener("click", async () => {
        try {
          await navigator.clipboard.writeText(extId);
          copyIdBtn.textContent = t("copied");
          setTimeout(() => {
            copyIdBtn.textContent = t("copyExtId");
          }, 1600);
        } catch {
          copyIdBtn.textContent = t("copyFailed");
        }
      });
    }
  }

  function renderNotSupported(_reason, url) {
    contentEl.innerHTML =
      renderHostBar() +
      `
      <div class="card">
        <div class="card-title">
          <span>${escapeHtml(t("currentPage"))}</span>
          <span class="pill pill-gray">${escapeHtml(t("notSupportedBadge"))}</span>
        </div>
        <div class="empty-state" style="padding: 10px 4px;">
          ${t("notSupportedDesc")}<br/>
          <span class="muted mono">${escapeHtml(url || "")}</span>
        </div>
      </div>
    `;
    bindHostBarInteractions();
  }

  function renderError(message) {
    contentEl.innerHTML =
      renderHostBar() +
      `
      <div class="alert-error">
        <strong>${escapeHtml(t("cannotReadPage"))}</strong><br/>
        ${escapeHtml(message)}<br/>
        <span class="muted">${escapeHtml(t("cannotReadHint"))}</span>
      </div>
    `;
    bindHostBarInteractions();
  }

  function renderScanResult(scan) {
    const site = scan.siteInfo || {};
    const userCtx = scan.userContext || {};
    const tokens = Array.isArray(scan.tokens) ? scan.tokens : [];
    const hostConnected = Boolean(nativeStatus && nativeStatus.connected && nativeStatus.ok);

    const metaParts = [];
    if (scan.adapterLabel) metaParts.push(scan.adapterLabel);
    if (site.version) metaParts.push(site.version);
    if (userCtx.username) metaParts.push(`@${userCtx.username}`);

    const siteCard = `
      <div class="card">
        <div class="card-title">
          <div class="site-name">${escapeHtml(site.providerName || "New API")}</div>
          <span class="pill pill-blue">${escapeHtml(t("detectedBadge"))}</span>
        </div>
        <div class="site-url mono">${escapeHtml(site.baseUrl || "-")}</div>
        ${
          metaParts.length > 0
            ? `<div class="site-meta">${metaParts.map((m) => `<span class="pill pill-gray">${escapeHtml(m)}</span>`).join("")}</div>`
            : ""
        }
      </div>
    `;

    let tokenSection = "";
    if (scan.tokenError) {
      tokenSection = `
        <div class="alert-error">
          <strong>${escapeHtml(t("tokenListError"))}</strong><br/>
          ${escapeHtml(scan.tokenError)}
          ${
            scan.needsPageReload
              ? `<div style="margin-top: 8px;"><button id="btn-reload-tab" class="btn btn-primary">${escapeHtml(t("reloadToSyncAuth"))}</button></div>`
              : ""
          }
        </div>
      `;
    } else if (tokens.length === 0) {
      tokenSection = `
        <div class="card">
          <div class="empty-state" style="padding: 12px 4px;">
            ${escapeHtml(t("noTokens"))}
          </div>
        </div>
      `;
    } else {
      const itemsHtml = tokens
        .map((tok) => {
          const st = tokenStates.get(tok.id);
          const statusClass = tok.status === 1 ? "pill-green" : "pill-gray";
          const isImported = Boolean(st && st.ok && st.mode === "imported");

          let resultHtml = "";
          if (st) {
            if (!st.ok) {
              resultHtml = `<div class="alert-error">${escapeHtml(st.error)}</div>`;
            } else if (st.mode === "imported" && st.importResult) {
              const r = st.importResult;
              const msg = r.key_merged
                ? r.models_added > 0
                  ? t("mergedSuccessAdded", r.models_total, r.models_added)
                  : t("mergedSuccess", r.models_total)
                : r.models_added > 0
                ? t("importedSuccessAdded", r.models_total, r.models_added)
                : t("importedSuccess", r.models_total);
              resultHtml = `<div class="alert-success">${escapeHtml(msg)}</div>`;
            } else {
              const displayKey = st.showPlain ? st.key : tok.maskedKey;
              resultHtml = `
                <div class="token-result">
                  <div class="token-result-row">
                    <span class="mono" style="word-break: break-all;">${escapeHtml(displayKey)}</span>
                    <button class="link-btn" data-action="toggle-plain" data-id="${escapeHtml(tok.id)}">${escapeHtml(st.showPlain ? t("hidePlain") : t("showPlain"))}</button>
                  </div>
                  <div class="token-result-row">
                    <span class="muted">${escapeHtml(t("copyJsonHint"))}</span>
                    <button class="link-btn" data-action="copy-json" data-id="${escapeHtml(tok.id)}">${escapeHtml(t("copyJson"))}</button>
                  </div>
                </div>
              `;
            }
          }

          return `
            <div class="token-item">
              <div class="token-head">
                <div class="token-name" title="${escapeHtml(tok.name)}">${escapeHtml(tok.name)}</div>
                <div class="token-actions">
                  <button class="btn btn-secondary" data-action="preview-one" data-id="${escapeHtml(tok.id)}">${escapeHtml(t("previewBtn"))}</button>
                  <button class="btn ${isImported ? "btn-done" : "btn-primary"}" data-action="import-one" data-id="${escapeHtml(tok.id)}">${escapeHtml(isImported ? t("importedBtn") : t("importBtn"))}</button>
                </div>
              </div>
              <div class="token-meta">
                <span class="pill pill-blue">${escapeHtml(t("groupLabel", tok.group))}</span>
                <span class="pill ${statusClass}">${escapeHtml(tok.statusLabel)}</span>
                <span class="mono">${escapeHtml(tok.maskedKey)}</span>
              </div>
              ${resultHtml}
            </div>
          `;
        })
        .join("");

      const batchBanner = batchSummaryMsg
        ? `<div class="${batchSummaryMsg.ok ? "alert-success" : "alert-error"}">${escapeHtml(batchSummaryMsg.text)}</div>`
        : "";

      tokenSection = `
        <div class="toolbar">
          <div class="toolbar-title">${escapeHtml(t("availableTokens", tokens.length))}</div>
          <button id="btn-import-all" class="btn btn-primary" ${hostConnected ? "" : "disabled"}>${escapeHtml(t("importAll"))}</button>
        </div>
        ${batchBanner}
        <div class="token-list">${itemsHtml}</div>
      `;
    }

    contentEl.innerHTML = renderHostBar() + siteCard + tokenSection;
    bindHostBarInteractions();
    bindInteractions();
  }

  function bindInteractions() {
    const reloadTabBtn = document.getElementById("btn-reload-tab");
    if (reloadTabBtn && activeTabId != null) {
      reloadTabBtn.addEventListener("click", () => {
        reloadTabBtn.disabled = true;
        reloadTabBtn.textContent = t("reloading");
        chrome.tabs.reload(activeTabId, {}, () => {
          setTimeout(scanCurrentTab, 1800);
        });
      });
    }

    const importAllBtn = document.getElementById("btn-import-all");
    if (importAllBtn && lastScan && Array.isArray(lastScan.tokens)) {
      importAllBtn.addEventListener("click", async () => {
        const enabledTokens = lastScan.tokens.filter((tok) => tok.status === 1);
        const targets = enabledTokens.length > 0 ? enabledTokens : lastScan.tokens;

        importAllBtn.disabled = true;
        importAllBtn.textContent = t("importing");
        batchSummaryMsg = null;

        try {
          const revealResp = await sendToTab(activeTabId, {
            type: "ZEROKEY_REVEAL_ALL",
            tokens: targets
          });
          if (!revealResp || !revealResp.ok || !Array.isArray(revealResp.results)) {
            throw new Error((revealResp && revealResp.error) || t("errScanFailed"));
          }

          const payloads = [];
          const tokenByPayloadIdx = [];
          for (let i = 0; i < revealResp.results.length; i++) {
            const r = revealResp.results[i];
            if (r.ok && r.payload) {
              payloads.push(r.payload);
              tokenByPayloadIdx.push(r.id);
            } else {
              tokenStates.set(r.id, { mode: "imported", ok: false, error: r.error || t("errScanFailed") });
            }
          }

          if (payloads.length === 0) {
            throw new Error(t("noTokens"));
          }

          const nativeResp = await sendRuntime({
            type: "ZEROKEY_NATIVE_IMPORT_BATCH",
            payloads
          });

          if (!nativeResp || !nativeResp.connected) {
            throw new Error((nativeResp && nativeResp.error) || t("hostUnpaired"));
          }

          if (Array.isArray(nativeResp.results)) {
            for (const item of nativeResp.results) {
              const tid = tokenByPayloadIdx[item.index];
              if (tid == null) continue;
              if (item.ok && item.result) {
                tokenStates.set(tid, { mode: "imported", ok: true, importResult: item.result });
              } else {
                tokenStates.set(tid, { mode: "imported", ok: false, error: item.error || t("modalErrorTitle") });
              }
            }
          }

          const s = nativeResp.summary || {};
          batchSummaryMsg = {
            ok: (s.failed || 0) === 0,
            text: s.failed
              ? t("batchSummaryFailed", s.imported || 0, s.merged || 0, s.failed)
              : t("batchSummary", s.imported || 0, s.merged || 0)
          };
          renderScanResult(lastScan);
        } catch (err) {
          batchSummaryMsg = { ok: false, text: err && err.message ? err.message : String(err) };
          renderScanResult(lastScan);
        }
      });
    }

    contentEl.querySelectorAll("[data-action='import-one']").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const idStr = btn.getAttribute("data-id");
        const token = lastScan.tokens.find((tok) => String(tok.id) === String(idStr));
        if (!token) return;

        btn.disabled = true;
        btn.textContent = t("importing");
        try {
          const revealResp = await sendToTab(activeTabId, {
            type: "ZEROKEY_REVEAL_TOKEN",
            token
          });
          if (!revealResp || !revealResp.ok) {
            throw new Error((revealResp && revealResp.error) || t("errScanFailed"));
          }

          const nativeResp = await sendRuntime({
            type: "ZEROKEY_NATIVE_IMPORT",
            payload: revealResp.payload
          });

          if (nativeResp && nativeResp.ok && nativeResp.result) {
            tokenStates.set(token.id, {
              mode: "imported",
              ok: true,
              importResult: nativeResp.result
            });
          } else if (nativeResp && !nativeResp.connected) {
            tokenStates.set(token.id, {
              mode: "preview",
              ok: true,
              key: revealResp.key,
              method: revealResp.method,
              payload: revealResp.payload,
              showPlain: false
            });
          } else {
            tokenStates.set(token.id, {
              mode: "imported",
              ok: false,
              error: (nativeResp && nativeResp.error) || t("modalErrorTitle")
            });
          }
          renderScanResult(lastScan);
        } catch (err) {
          tokenStates.set(token.id, {
            mode: "imported",
            ok: false,
            error: err && err.message ? err.message : String(err)
          });
          renderScanResult(lastScan);
        }
      });
    });

    contentEl.querySelectorAll("[data-action='preview-one']").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const idStr = btn.getAttribute("data-id");
        const token = lastScan.tokens.find((tok) => String(tok.id) === String(idStr));
        if (!token) return;

        btn.disabled = true;
        btn.textContent = t("loading");
        try {
          const resp = await sendToTab(activeTabId, {
            type: "ZEROKEY_REVEAL_TOKEN",
            token
          });
          if (resp && resp.ok) {
            tokenStates.set(token.id, {
              mode: "preview",
              ok: true,
              key: resp.key,
              method: resp.method,
              payload: resp.payload,
              showPlain: false
            });
          } else {
            tokenStates.set(token.id, {
              mode: "preview",
              ok: false,
              error: (resp && resp.error) || t("errScanFailed")
            });
          }
          renderScanResult(lastScan);
        } catch (err) {
          tokenStates.set(token.id, { mode: "preview", ok: false, error: err.message });
          renderScanResult(lastScan);
        }
      });
    });

    contentEl.querySelectorAll("[data-action='toggle-plain']").forEach((btn) => {
      btn.addEventListener("click", () => {
        const idStr = btn.getAttribute("data-id");
        const token = lastScan.tokens.find((tok) => String(tok.id) === String(idStr));
        if (!token) return;
        const entry = tokenStates.get(token.id);
        if (!entry) return;
        entry.showPlain = !entry.showPlain;
        renderScanResult(lastScan);
      });
    });

    contentEl.querySelectorAll("[data-action='copy-json']").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const idStr = btn.getAttribute("data-id");
        const token = lastScan.tokens.find((tok) => String(tok.id) === String(idStr));
        if (!token) return;
        const entry = tokenStates.get(token.id);
        if (!entry || !entry.payload) return;
        try {
          await navigator.clipboard.writeText(JSON.stringify(entry.payload, null, 2));
          btn.textContent = t("copied");
          setTimeout(() => {
            btn.textContent = t("copyJson");
          }, 1500);
        } catch {
          btn.textContent = t("copyFailed");
        }
      });
    });
  }

  async function scanCurrentTab() {
    contentEl.innerHTML = `<div class="loading">${escapeHtml(t("connecting"))}</div>`;
    tokenStates.clear();
    batchSummaryMsg = null;

    try {
      const [pingResp, tab] = await Promise.all([
        sendRuntime({ type: "ZEROKEY_NATIVE_PING" }),
        getActiveTab()
      ]);
      nativeStatus = pingResp;

      if (!tab || tab.id == null) {
        renderError(t("errNoActiveTab"));
        return;
      }
      activeTabId = tab.id;
      const resp = await sendToTab(activeTabId, { type: "ZEROKEY_SCAN_SITE" });
      if (!resp || !resp.ok) {
        renderError((resp && resp.error) || t("errScanFailed"));
        return;
      }
      if (!resp.matched) {
        renderNotSupported(resp.reason, resp.url || tab.url);
        return;
      }
      lastScan = resp;
      renderScanResult(resp);
    } catch (err) {
      renderError(err && err.message ? err.message : String(err));
    }
  }

  rescanBtn.addEventListener("click", scanCurrentTab);
  scanCurrentTab();
})();
