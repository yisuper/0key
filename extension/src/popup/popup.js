// 0key Companion - Popup 面板（站点探测 + Native Messaging 一键导入）

(function () {
  "use strict";

  const contentEl = document.getElementById("content");
  const rescanBtn = document.getElementById("btn-rescan");

  let activeTabId = null;
  let lastScan = null;
  let nativeStatus = null; // { connected, version, extensionId, error }
  let batchSummaryMsg = null; // { ok, text }
  const tokenStates = new Map(); // tokenId -> { mode: 'preview'|'imported', ok, key, method, payload, importResult, error, showPlain }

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
            <span class="host-status"><span class="status-dot"></span>正在检测本机 0key 连接...</span>
          </div>
        </div>
      `;
    }

    if (nativeStatus.connected && nativeStatus.ok) {
      return `
        <div class="host-bar">
          <div class="host-bar-row">
            <span class="host-status"><span class="status-dot connected"></span>已连接本机 0key${nativeStatus.version ? ` <span class="muted mono">(${escapeHtml(nativeStatus.version)})</span>` : ""}</span>
            <span class="pill pill-green">Native Messaging</span>
          </div>
        </div>
      `;
    }

    const extId = nativeStatus.extensionId || chrome.runtime.id;
    const installCmd = `0key extension install-host --id ${extId}`;
    return `
      <div class="host-bar">
        <div class="host-bar-row">
          <span class="host-status"><span class="status-dot disconnected"></span>未连接本机 0key</span>
          <button id="btn-copy-install-cmd" class="link-btn">复制注册命令</button>
        </div>
        <div class="muted">首次使用请在终端运行一次以下命令注册 Native Host：</div>
        <div class="cmd-box">${escapeHtml(installCmd)}</div>
      </div>
    `;
  }

  function bindHostBarInteractions() {
    const copyCmdBtn = document.getElementById("btn-copy-install-cmd");
    if (copyCmdBtn) {
      const extId = (nativeStatus && nativeStatus.extensionId) || chrome.runtime.id;
      const installCmd = `0key extension install-host --id ${extId}`;
      copyCmdBtn.addEventListener("click", async () => {
        try {
          await navigator.clipboard.writeText(installCmd);
          copyCmdBtn.textContent = "已复制 ✓";
          setTimeout(() => {
            copyCmdBtn.textContent = "复制注册命令";
          }, 1500);
        } catch {
          copyCmdBtn.textContent = "复制失败";
        }
      });
    }
  }

  function renderNotSupported(reason, url) {
    contentEl.innerHTML =
      renderHostBar() +
      `
      <div class="card">
        <div class="card-title">
          <span>站点探测结果</span>
          <span class="pill pill-gray">未适配</span>
        </div>
        <div class="empty-state" style="padding: 12px 4px;">
          当前页面未识别为 <strong>New API</strong> 站点。<br/>
          <span class="muted">原因：${escapeHtml(reason || "not_supported")}</span><br/>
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
        <strong>无法扫描当前页面</strong><br/>
        ${escapeHtml(message)}<br/>
        <span class="muted">提示：请打开一个 http/https 页面，刷新后重试（chrome:// 等内置页面不支持注入）。</span>
      </div>
    `;
    bindHostBarInteractions();
  }

  function renderScanResult(scan) {
    const site = scan.siteInfo || {};
    const diag = site.diagnostics || {};
    const userCtx = scan.userContext || {};
    const tokens = Array.isArray(scan.tokens) ? scan.tokens : [];
    const hostConnected = Boolean(nativeStatus && nativeStatus.connected && nativeStatus.ok);

    const siteCard = `
      <div class="card">
        <div class="card-title">
          <span>站点信息（${escapeHtml(scan.adapterLabel || "New API")}）</span>
          <span class="pill pill-green">已识别</span>
        </div>
        <div class="kv-grid">
          <div class="kv-label">供应商名称</div>
          <div class="kv-value">${escapeHtml(site.providerName || "-")} <span class="muted">(${escapeHtml(diag.nameSource || "")})</span></div>

          <div class="kv-label">Base URL</div>
          <div class="kv-value mono">${escapeHtml(site.baseUrl || "-")} <span class="muted">(${escapeHtml(diag.urlSource || "")})</span></div>

          <div class="kv-label">站点版本</div>
          <div class="kv-value mono">${escapeHtml(site.version || "未返回")}</div>

          <div class="kv-label">登录用户</div>
          <div class="kv-value mono">${
            userCtx.id
              ? `ID=${escapeHtml(userCtx.id)}${userCtx.username ? ` (${escapeHtml(userCtx.username)})` : ""}${userCtx.group ? ` · 默认分组=${escapeHtml(userCtx.group)}` : ""} <span class="muted">(${escapeHtml(userCtx.source || "")})</span>`
              : '<span class="pill pill-amber">未检测到用户上下文</span>'
          }</div>

          ${
            userCtx.authMode
              ? `<div class="kv-label">鉴权方式</div><div class="kv-value mono">${escapeHtml(userCtx.authMode)}</div>`
              : ""
          }
        </div>
      </div>
    `;

    let tokenSection = "";
    if (scan.tokenError) {
      tokenSection = `
        <div class="alert-error">
          <strong>获取令牌列表失败</strong><br/>
          ${escapeHtml(scan.tokenError)}
          ${
            scan.needsPageReload
              ? `<div style="margin-top: 8px;"><button id="btn-reload-tab" class="btn btn-primary">刷新当前页面并捕获登录态</button></div>`
              : ""
          }
        </div>
      `;
    } else if (tokens.length === 0) {
      tokenSection = `
        <div class="card">
          <div class="empty-state" style="padding: 14px 4px;">
            已识别站点，但当前账号下没有查询到令牌（total=${escapeHtml(scan.total)}）。
          </div>
        </div>
      `;
    } else {
      const itemsHtml = tokens
        .map((t) => {
          const st = tokenStates.get(t.id);
          const statusClass = t.status === 1 ? "pill-green" : "pill-gray";

          let resultHtml = "";
          if (st) {
            if (!st.ok) {
              resultHtml = `<div class="alert-error">${escapeHtml(st.error)}</div>`;
            } else if (st.mode === "imported" && st.importResult) {
              const r = st.importResult;
              const verb = r.key_merged ? "已合并到 0key" : "已导入到 0key";
              resultHtml = `
                <div class="alert-success">
                  ✓ ${verb}：<strong>${escapeHtml(r.provider_name)} / ${escapeHtml(r.key_name)}</strong>（共 ${escapeHtml(r.models_total)} 个模型${r.models_added > 0 ? `，新增 ${escapeHtml(r.models_added)}` : ""}）
                </div>
              `;
            } else {
              const displayKey = st.showPlain ? st.key : t.maskedKey;
              resultHtml = `
                <div class="token-result">
                  <div class="token-result-row">
                    <span class="mono" style="word-break: break-all;">${escapeHtml(displayKey)}</span>
                    <button class="link-btn" data-action="toggle-plain" data-id="${escapeHtml(t.id)}">${st.showPlain ? "隐藏" : "明文"}</button>
                  </div>
                  <div class="token-result-row">
                    <span class="muted">提取方式：<span class="mono">${escapeHtml(st.method)}</span></span>
                    <button class="link-btn" data-action="copy-json" data-id="${escapeHtml(t.id)}">复制 0key JSON</button>
                  </div>
                </div>
              `;
            }
          }

          return `
            <div class="token-item">
              <div class="token-head">
                <div class="token-name" title="${escapeHtml(t.name)}">${escapeHtml(t.name)}</div>
                <div class="token-actions">
                  <button class="btn btn-secondary" data-action="preview-one" data-id="${escapeHtml(t.id)}">预览</button>
                  <button class="btn btn-primary" data-action="import-one" data-id="${escapeHtml(t.id)}" ${hostConnected ? "" : 'title="未连接本机 0key，点击将先提取并提示注册"'}>导入 0key</button>
                </div>
              </div>
              <div class="token-meta">
                <span class="pill pill-blue">分组: ${escapeHtml(t.group)}</span>
                <span class="pill ${statusClass}">${escapeHtml(t.statusLabel)}</span>
                <span class="mono">${escapeHtml(t.maskedKey)}</span>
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
          <div style="font-weight: 600; color: #334155;">令牌列表（${tokens.length} / ${escapeHtml(scan.total)}）</div>
          <button id="btn-import-all" class="btn btn-primary" ${hostConnected ? "" : "disabled"}>全部导入 0key</button>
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
        reloadTabBtn.textContent = "正在刷新页面...";
        chrome.tabs.reload(activeTabId, {}, () => {
          setTimeout(scanCurrentTab, 1800);
        });
      });
    }

    const importAllBtn = document.getElementById("btn-import-all");
    if (importAllBtn && lastScan && Array.isArray(lastScan.tokens)) {
      importAllBtn.addEventListener("click", async () => {
        const enabledTokens = lastScan.tokens.filter((t) => t.status === 1);
        const targets = enabledTokens.length > 0 ? enabledTokens : lastScan.tokens;

        importAllBtn.disabled = true;
        importAllBtn.textContent = "提取并导入中...";
        batchSummaryMsg = null;

        try {
          const revealResp = await sendToTab(activeTabId, {
            type: "ZEROKEY_REVEAL_ALL",
            tokens: targets
          });
          if (!revealResp || !revealResp.ok || !Array.isArray(revealResp.results)) {
            throw new Error((revealResp && revealResp.error) || "批量提取 Key 失败");
          }

          const payloads = [];
          const tokenByPayloadIdx = [];
          for (let i = 0; i < revealResp.results.length; i++) {
            const r = revealResp.results[i];
            if (r.ok && r.payload) {
              payloads.push(r.payload);
              tokenByPayloadIdx.push(r.id);
            } else {
              tokenStates.set(r.id, { mode: "imported", ok: false, error: r.error || "提取失败" });
            }
          }

          if (payloads.length === 0) {
            throw new Error("未能成功提取任何可用 Key");
          }

          const nativeResp = await sendRuntime({
            type: "ZEROKEY_NATIVE_IMPORT_BATCH",
            payloads
          });

          if (!nativeResp || !nativeResp.connected) {
            throw new Error((nativeResp && nativeResp.error) || "未连接本机 0key Native Host");
          }

          if (Array.isArray(nativeResp.results)) {
            for (const item of nativeResp.results) {
              const tid = tokenByPayloadIdx[item.index];
              if (tid == null) continue;
              if (item.ok && item.result) {
                tokenStates.set(tid, { mode: "imported", ok: true, importResult: item.result });
              } else {
                tokenStates.set(tid, { mode: "imported", ok: false, error: item.error || "导入失败" });
              }
            }
          }

          const s = nativeResp.summary || {};
          batchSummaryMsg = {
            ok: (s.failed || 0) === 0,
            text: `批量导入完成：新增 ${s.imported || 0}，合并 ${s.merged || 0}，失败 ${s.failed || 0}`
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
        const token = lastScan.tokens.find((t) => String(t.id) === String(idStr));
        if (!token) return;

        btn.disabled = true;
        btn.textContent = "导入中...";
        try {
          const revealResp = await sendToTab(activeTabId, {
            type: "ZEROKEY_REVEAL_TOKEN",
            token
          });
          if (!revealResp || !revealResp.ok) {
            throw new Error((revealResp && revealResp.error) || "提取 Key 失败");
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
            // 未注册 Native Host 时，展示预览信息方便核对或复制 JSON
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
              error: (nativeResp && nativeResp.error) || "导入失败"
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
        const token = lastScan.tokens.find((t) => String(t.id) === String(idStr));
        if (!token) return;

        btn.disabled = true;
        btn.textContent = "提取中...";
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
              error: (resp && resp.error) || "提取失败"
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
        const token = lastScan.tokens.find((t) => String(t.id) === String(idStr));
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
        const token = lastScan.tokens.find((t) => String(t.id) === String(idStr));
        if (!token) return;
        const entry = tokenStates.get(token.id);
        if (!entry || !entry.payload) return;
        try {
          await navigator.clipboard.writeText(JSON.stringify(entry.payload, null, 2));
          btn.textContent = "已复制 ✓";
          setTimeout(() => {
            btn.textContent = "复制 0key JSON";
          }, 1500);
        } catch {
          btn.textContent = "复制失败";
        }
      });
    });
  }

  async function scanCurrentTab() {
    contentEl.innerHTML = '<div class="loading">正在检测本机 0key 并扫描当前页面...</div>';
    tokenStates.clear();
    batchSummaryMsg = null;

    try {
      const [pingResp, tab] = await Promise.all([
        sendRuntime({ type: "ZEROKEY_NATIVE_PING" }),
        getActiveTab()
      ]);
      nativeStatus = pingResp;

      if (!tab || tab.id == null) {
        renderError("未找到活动标签页");
        return;
      }
      activeTabId = tab.id;
      const resp = await sendToTab(activeTabId, { type: "ZEROKEY_SCAN_SITE" });
      if (!resp || !resp.ok) {
        renderError((resp && resp.error) || "扫描返回异常");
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
