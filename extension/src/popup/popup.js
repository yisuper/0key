// 0key Companion - Popup 面板（Native Messaging 配对引导 + 一键导入）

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
            <span class="host-status"><span class="status-dot"></span>正在连接本机 0key...</span>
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
              已连接 0key${nativeStatus.version && nativeStatus.version !== "dev" ? ` <span class="muted mono">v${escapeHtml(nativeStatus.version)}</span>` : ""}
            </span>
            <span class="pill pill-green">已配对</span>
          </div>
        </div>
      `;
    }

    const extId = nativeStatus.extensionId || chrome.runtime.id;
    const installCmd = `0key extension install-host --id ${extId}`;
    return `
      <div class="host-bar">
        <div class="host-bar-row">
          <span class="host-status"><span class="status-dot disconnected"></span>尚未与本机 0key 配对</span>
          <span class="pill pill-amber">需配对</span>
        </div>
        <div class="pair-guide">
          复制下方扩展 ID，在 <strong>0key</strong> 的「供应商」或「设置」页点击 <strong>配对插件</strong> 并粘贴，完成后点右上角刷新即可一键导入。
        </div>
        <div class="pair-id-row">
          <span class="pair-id-text" title="${escapeHtml(extId)}">${escapeHtml(extId)}</span>
          <button id="btn-copy-ext-id" class="btn btn-primary">复制扩展 ID</button>
        </div>
        <details class="cli-details">
          <summary>或使用命令行注册（高级）</summary>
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
          copyIdBtn.textContent = "已复制 ✓";
          setTimeout(() => {
            copyIdBtn.textContent = "复制扩展 ID";
          }, 1600);
        } catch {
          copyIdBtn.textContent = "复制失败";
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
          <span>当前页面</span>
          <span class="pill pill-gray">暂未适配</span>
        </div>
        <div class="empty-state" style="padding: 10px 4px;">
          打开并登录 <strong>New API</strong> 站点后，即可在这里或令牌列表页一键导入 Key。<br/>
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
        <strong>无法读取当前页面</strong><br/>
        ${escapeHtml(message)}<br/>
        <span class="muted">请切换到已打开的供应商网页并刷新后重试。</span>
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
          <span class="pill pill-blue">已识别</span>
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
          <strong>无法获取令牌列表</strong><br/>
          ${escapeHtml(scan.tokenError)}
          ${
            scan.needsPageReload
              ? `<div style="margin-top: 8px;"><button id="btn-reload-tab" class="btn btn-primary">刷新页面以同步登录态</button></div>`
              : ""
          }
        </div>
      `;
    } else if (tokens.length === 0) {
      tokenSection = `
        <div class="card">
          <div class="empty-state" style="padding: 12px 4px;">
            当前账号下还没有 API Key，请先在站点中创建一个令牌。
          </div>
        </div>
      `;
    } else {
      const itemsHtml = tokens
        .map((t) => {
          const st = tokenStates.get(t.id);
          const statusClass = t.status === 1 ? "pill-green" : "pill-gray";
          const isImported = Boolean(st && st.ok && st.mode === "imported");

          let resultHtml = "";
          if (st) {
            if (!st.ok) {
              resultHtml = `<div class="alert-error">${escapeHtml(st.error)}</div>`;
            } else if (st.mode === "imported" && st.importResult) {
              const r = st.importResult;
              const verb = r.key_merged ? "已更新到 0key" : "已导入到 0key";
              resultHtml = `
                <div class="alert-success">
                  ✓ ${verb} · 共 ${escapeHtml(r.models_total)} 个模型${r.models_added > 0 ? `（新增 ${escapeHtml(r.models_added)}）` : ""}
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
                    <span class="muted">可直接粘贴到 0key 剪贴板导入</span>
                    <button class="link-btn" data-action="copy-json" data-id="${escapeHtml(t.id)}">复制 JSON</button>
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
                  <button class="btn btn-secondary" data-action="preview-one" data-id="${escapeHtml(t.id)}">查看</button>
                  <button class="btn ${isImported ? "btn-done" : "btn-primary"}" data-action="import-one" data-id="${escapeHtml(t.id)}" ${hostConnected ? "" : 'title="请先在 0key 中完成插件配对"'}>${isImported ? "已导入 ✓" : "导入 0key"}</button>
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
          <div class="toolbar-title">可用令牌（${tokens.length}）</div>
          <button id="btn-import-all" class="btn btn-primary" ${hostConnected ? "" : "disabled"}>全部导入</button>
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
        importAllBtn.textContent = "导入中...";
        batchSummaryMsg = null;

        try {
          const revealResp = await sendToTab(activeTabId, {
            type: "ZEROKEY_REVEAL_ALL",
            tokens: targets
          });
          if (!revealResp || !revealResp.ok || !Array.isArray(revealResp.results)) {
            throw new Error((revealResp && revealResp.error) || "批量读取 Key 失败");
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
            throw new Error("未能读取到可用的 Key");
          }

          const nativeResp = await sendRuntime({
            type: "ZEROKEY_NATIVE_IMPORT_BATCH",
            payloads
          });

          if (!nativeResp || !nativeResp.connected) {
            throw new Error((nativeResp && nativeResp.error) || "尚未与本机 0key 配对");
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
            text: `批量导入完成：新增 ${s.imported || 0}，更新 ${s.merged || 0}${s.failed ? `，失败 ${s.failed}` : ""}`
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
            throw new Error((revealResp && revealResp.error) || "读取 Key 失败");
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
        btn.textContent = "读取中...";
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
              error: (resp && resp.error) || "读取失败"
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
            btn.textContent = "复制 JSON";
          }, 1500);
        } catch {
          btn.textContent = "复制失败";
        }
      });
    });
  }

  async function scanCurrentTab() {
    contentEl.innerHTML = '<div class="loading">正在连接 0key 并识别当前站点...</div>';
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
