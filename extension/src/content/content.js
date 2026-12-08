// 0key Companion - Content Script
// 负责：
// 1. 被动检测当前页面是否为已适配站点（New API）并通知后台更新角标
// 2. 在令牌列表页的每一行注入「导入 0key」按钮（测试阶段点击后弹出提取结果验证浮层）
// 3. 响应 Popup 发来的站点探测、Token 列表拉取与明文 Key 提取测试指令

(function () {
  "use strict";

  const Registry = window.__ZEROKEY_REGISTRY__;
  if (!Registry) return;

  let activeAdapter = null;
  let activeDetection = null;
  let cachedTokens = null;
  let cachedTokensAt = 0;
  let lastPathname = window.location.pathname;
  let observer = null;
  let injectTimer = null;

  function notifyBackground(detection) {
    try {
      chrome.runtime.sendMessage({
        type: "ZEROKEY_SITE_DETECTED",
        matched: Boolean(detection && detection.matched),
        adapterId: (detection && detection.adapterId) || "",
        adapterLabel: (detection && detection.adapterLabel) || "",
        providerName: (detection && detection.siteInfo && detection.siteInfo.providerName) || ""
      });
    } catch {
      // ignore when extension context is invalidated
    }
  }

  async function ensureTokens(adapter, forceRefresh = false) {
    const now = Date.now();
    if (!forceRefresh && cachedTokens && now - cachedTokensAt < 15000) {
      return cachedTokens;
    }
    const result = await adapter.listTokens();
    cachedTokens = result;
    cachedTokensAt = now;
    return result;
  }

  function removeModal() {
    const existing = document.getElementById("zerokey-extract-modal-backdrop");
    if (existing) existing.remove();
  }

  function escapeHtml(str) {
    return String(str ?? "")
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function showToast(message, isError = false) {
    const existing = document.getElementById("zerokey-toast");
    if (existing) existing.remove();
    const toast = document.createElement("div");
    toast.id = "zerokey-toast";
    toast.className = "zerokey-toast" + (isError ? " zerokey-toast-error" : "");
    toast.textContent = message;
    document.body.appendChild(toast);
    setTimeout(() => {
      if (toast.parentNode) toast.remove();
    }, 3600);
  }

  function sendRuntimeMessage(message) {
    return new Promise((resolve, reject) => {
      try {
        chrome.runtime.sendMessage(message, (resp) => {
          if (chrome.runtime.lastError) {
            reject(new Error(chrome.runtime.lastError.message));
            return;
          }
          resolve(resp);
        });
      } catch (err) {
        reject(err);
      }
    });
  }

  function showExtractPreviewModal({ payload, method, token, siteInfo, error, nativeError, extensionId }) {
    removeModal();

    const backdrop = document.createElement("div");
    backdrop.id = "zerokey-extract-modal-backdrop";
    backdrop.className = "zerokey-modal-backdrop";

    const modal = document.createElement("div");
    modal.className = "zerokey-modal";

    if (error) {
      modal.innerHTML = `
        <div class="zerokey-modal-header">
          <div class="zerokey-modal-title">0key 导入失败</div>
          <button type="button" class="zerokey-modal-close" aria-label="关闭">×</button>
        </div>
        <div class="zerokey-modal-body">
          <div class="zerokey-alert zerokey-alert-error">${escapeHtml(error)}</div>
        </div>
        <div class="zerokey-modal-footer">
          <button type="button" class="zerokey-btn zerokey-btn-secondary zerokey-modal-close">关闭</button>
        </div>
      `;
    } else {
      const masked = token && token.maskedKey ? token.maskedKey : "sk-****";
      const jsonText = JSON.stringify(payload, null, 2);
      const installCmd = extensionId ? `0key extension install-host --id ${extensionId}` : "";
      const nativeNotice = nativeError
        ? `<div class="zerokey-note">
            <strong>未连接到本机 0key（Native Host）</strong>：${escapeHtml(nativeError)}<br/>
            ${
              installCmd
                ? `请在终端运行一次以下命令完成注册：<br/><code class="zerokey-code-inline">${escapeHtml(installCmd)}</code> <button type="button" id="zerokey-copy-cmd" class="zerokey-link-btn">复制命令</button>`
                : ""
            }
          </div>`
        : `<div class="zerokey-note">可点击下方按钮复制 0key 标准导入 JSON。</div>`;

      modal.innerHTML = `
        <div class="zerokey-modal-header">
          <div class="zerokey-modal-title">0key 信息提取预览</div>
          <button type="button" class="zerokey-modal-close" aria-label="关闭">×</button>
        </div>
        <div class="zerokey-modal-body">
          <div class="zerokey-kv-list">
            <div class="zerokey-kv"><span class="zerokey-k">供应商名称</span><span class="zerokey-v">${escapeHtml(payload.name)}</span></div>
            <div class="zerokey-kv"><span class="zerokey-k">Base URL</span><span class="zerokey-v zerokey-mono">${escapeHtml(payload.url)}</span></div>
            <div class="zerokey-kv"><span class="zerokey-k">Key 名称</span><span class="zerokey-v">${escapeHtml(payload.key_name)}</span></div>
            <div class="zerokey-kv"><span class="zerokey-k">分组</span><span class="zerokey-v"><span class="zerokey-badge">${escapeHtml(payload.group)}</span> <span class="zerokey-muted">(${escapeHtml(token.groupSource || "")})</span></span></div>
            <div class="zerokey-kv">
              <span class="zerokey-k">API Key</span>
              <span class="zerokey-v zerokey-mono">
                <span id="zerokey-secret-display">${escapeHtml(masked)}</span>
                <button type="button" id="zerokey-toggle-secret" class="zerokey-link-btn">显示明文</button>
              </span>
            </div>
            <div class="zerokey-kv"><span class="zerokey-k">提取方式</span><span class="zerokey-v zerokey-mono">${escapeHtml(method)}</span></div>
          </div>
          ${nativeNotice}
        </div>
        <div class="zerokey-modal-footer">
          <button type="button" id="zerokey-copy-json" class="zerokey-btn zerokey-btn-primary">复制 0key 导入 JSON</button>
          <button type="button" class="zerokey-btn zerokey-btn-secondary zerokey-modal-close">关闭</button>
        </div>
      `;

      let revealed = false;
      const toggleBtn = modal.querySelector("#zerokey-toggle-secret");
      const secretEl = modal.querySelector("#zerokey-secret-display");
      if (toggleBtn && secretEl) {
        toggleBtn.addEventListener("click", () => {
          revealed = !revealed;
          secretEl.textContent = revealed ? payload.key : masked;
          toggleBtn.textContent = revealed ? "隐藏明文" : "显示明文";
        });
      }

      const copyCmdBtn = modal.querySelector("#zerokey-copy-cmd");
      if (copyCmdBtn && installCmd) {
        copyCmdBtn.addEventListener("click", async () => {
          try {
            await navigator.clipboard.writeText(installCmd);
            copyCmdBtn.textContent = "已复制 ✓";
            setTimeout(() => {
              copyCmdBtn.textContent = "复制命令";
            }, 1500);
          } catch {
            copyCmdBtn.textContent = "复制失败";
          }
        });
      }

      const copyBtn = modal.querySelector("#zerokey-copy-json");
      if (copyBtn) {
        copyBtn.addEventListener("click", async () => {
          try {
            await navigator.clipboard.writeText(jsonText);
            copyBtn.textContent = "已复制 JSON ✓";
            setTimeout(() => {
              copyBtn.textContent = "复制 0key 导入 JSON";
            }, 1800);
          } catch {
            copyBtn.textContent = "复制失败（请检查剪贴板权限）";
          }
        });
      }
    }

    modal.querySelectorAll(".zerokey-modal-close").forEach((btn) => {
      btn.addEventListener("click", removeModal);
    });
    backdrop.addEventListener("click", (e) => {
      if (e.target === backdrop) removeModal();
    });

    backdrop.appendChild(modal);
    document.body.appendChild(backdrop);
  }

  function findActionContainer(row) {
    const cells = Array.from(row.querySelectorAll('td, [role="cell"]'));
    if (cells.length === 0) return null;
    // 通常操作列是最后一列；如果最后一列里有按钮容器，尽量插在按钮组内
    const lastCell = cells[cells.length - 1];
    const spaceContainer = lastCell.querySelector(".semi-space, .ant-space, .buttons, div");
    return spaceContainer || lastCell;
  }

  function injectButtonsIntoTable() {
    if (!activeAdapter || !activeAdapter.isTokenPage()) return;

    const rows = activeAdapter.findTokenTableRows();
    rows.forEach((row, rowIndex) => {
      // 检查实际按钮节点是否存在，避免 React 复用 <tr> 重绘子节点时把按钮清掉后无法补回
      if (row.querySelector(".zerokey-row-btn")) return;
      const container = findActionContainer(row);
      if (!container) return;

      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "zerokey-row-btn";
      btn.textContent = "导入 0key";
      btn.title = "测试提取该 Key 的完整信息并预览";

      btn.addEventListener("click", async (e) => {
        e.preventDefault();
        e.stopPropagation();

        const origText = btn.textContent;
        btn.disabled = true;
        btn.textContent = "导入中...";

        try {
          const [siteInfo, tokenList] = await Promise.all([
            activeAdapter.getSiteInfo(),
            ensureTokens(activeAdapter, true)
          ]);
          const matchedToken = activeAdapter.matchRowToToken(row, rowIndex, tokenList.tokens);
          if (!matchedToken) {
            throw new Error("未能将该表格行匹配到 /api/token/ 中的记录");
          }
          const revealed = await activeAdapter.revealTokenKey(matchedToken);
          const payload = activeAdapter.buildImportPayload(siteInfo, matchedToken, revealed.key);

          // 优先通过 Native Messaging 直接安全写入本机 0key
          const nativeResp = await sendRuntimeMessage({
            type: "ZEROKEY_NATIVE_IMPORT",
            payload
          });

          if (nativeResp && nativeResp.ok && nativeResp.result) {
            const r = nativeResp.result;
            const actionText = r.key_merged ? "已合并到 0key" : "已导入到 0key";
            showToast(`✓ ${actionText}：${r.provider_name} / ${r.key_name}（共 ${r.models_total} 个模型）`);
            btn.textContent = "已导入 ✓";
            setTimeout(() => {
              btn.disabled = false;
              btn.textContent = origText;
            }, 2200);
            return;
          }

          if (nativeResp && nativeResp.connected) {
            // Native Host 已连接，但上游验证或导入失败
            throw new Error(nativeResp.error || "导入失败");
          }

          // 未注册 Native Host 时回退到预览弹窗并给出注册命令
          showExtractPreviewModal({
            payload,
            method: revealed.method,
            token: matchedToken,
            siteInfo,
            nativeError: (nativeResp && nativeResp.error) || "未检测到本机 0key Native Host",
            extensionId: nativeResp && nativeResp.extensionId
          });
          btn.disabled = false;
          btn.textContent = origText;
        } catch (err) {
          showToast(`导入失败：${err && err.message ? err.message : String(err)}`, true);
          btn.disabled = false;
          btn.textContent = origText;
        }
      });

      container.appendChild(btn);
    });
  }

  function scheduleInject() {
    if (injectTimer) clearTimeout(injectTimer);
    injectTimer = setTimeout(() => {
      injectButtonsIntoTable();
    }, 250);
  }

  function startDomObserver() {
    if (observer) return;
    observer = new MutationObserver(() => {
      if (activeAdapter && activeAdapter.isTokenPage()) {
        scheduleInject();
      }
    });
    observer.observe(document.body, { childList: true, subtree: true });
  }

  async function initPassiveDetection() {
    const { adapter, detection } = await Registry.detectCurrentSite({ forceNetwork: false });
    activeAdapter = adapter;
    activeDetection = detection;
    notifyBackground(detection);

    if (adapter) {
      startDomObserver();
      if (adapter.isTokenPage()) {
        scheduleInject();
      }
    }
  }

  // 监听 SPA 路由切换（New API 是 React Router SPA），并兜底补回被框架重绘移除的按钮
  setInterval(() => {
    if (window.location.pathname !== lastPathname) {
      lastPathname = window.location.pathname;
      cachedTokens = null;
      if (activeAdapter && activeAdapter.isTokenPage()) {
        scheduleInject();
      } else if (!activeAdapter) {
        initPassiveDetection();
      }
      return;
    }
    if (activeAdapter && activeAdapter.isTokenPage()) {
      injectButtonsIntoTable();
    }
  }, 800);

  // 响应 Popup 的测试与探测请求
  chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
    if (!msg || typeof msg !== "object") return false;

    if (msg.type === "ZEROKEY_SCAN_SITE") {
      (async () => {
        try {
          const { adapter, detection } = await Registry.detectCurrentSite({ forceNetwork: true });
          activeAdapter = adapter;
          activeDetection = detection;
          notifyBackground(detection);

          if (!adapter || !detection.matched) {
            sendResponse({
              ok: true,
              matched: false,
              reason: (detection && detection.reason) || "not_supported",
              url: window.location.href
            });
            return;
          }

          startDomObserver();
          if (adapter.isTokenPage()) {
            scheduleInject();
          }

          const siteInfo = detection.siteInfo || (await adapter.getSiteInfo());
          let tokenResult = null;
          let tokenError = "";
          let needsPageReload = false;
          try {
            tokenResult = await ensureTokens(adapter, true);
          } catch (err) {
            tokenError = err && err.message ? err.message : String(err);
            needsPageReload = Boolean(err && err.needsPageReload);
          }

          sendResponse({
            ok: true,
            matched: true,
            adapterId: adapter.id,
            adapterLabel: adapter.label,
            detection,
            siteInfo,
            tokens: tokenResult ? tokenResult.tokens : [],
            total: tokenResult ? tokenResult.total : 0,
            userContext: tokenResult ? tokenResult.userContext : null,
            pageFormat: tokenResult ? tokenResult.pageFormat : "",
            tokenError,
            needsPageReload
          });
        } catch (err) {
          sendResponse({
            ok: false,
            error: err && err.message ? err.message : String(err)
          });
        }
      })();
      return true;
    }

    if (msg.type === "ZEROKEY_REVEAL_TOKEN") {
      (async () => {
        try {
          if (!activeAdapter) {
            const detected = await Registry.detectCurrentSite({ forceNetwork: true });
            activeAdapter = detected.adapter;
          }
          if (!activeAdapter) {
            throw new Error("当前页面未识别为已支持的站点");
          }
          const siteInfo = await activeAdapter.getSiteInfo();
          const token = msg.token;
          const revealed = await activeAdapter.revealTokenKey(token);
          const payload = activeAdapter.buildImportPayload(siteInfo, token, revealed.key);
          sendResponse({
            ok: true,
            key: revealed.key,
            method: revealed.method,
            payload
          });
        } catch (err) {
          sendResponse({
            ok: false,
            error: err && err.message ? err.message : String(err)
          });
        }
      })();
      return true;
    }

    if (msg.type === "ZEROKEY_REVEAL_ALL") {
      (async () => {
        try {
          if (!activeAdapter) {
            const detected = await Registry.detectCurrentSite({ forceNetwork: true });
            activeAdapter = detected.adapter;
          }
          if (!activeAdapter) {
            throw new Error("当前页面未识别为已支持的站点");
          }
          const siteInfo = await activeAdapter.getSiteInfo();
          const tokens = Array.isArray(msg.tokens) ? msg.tokens : [];
          const results = [];
          for (const token of tokens) {
            try {
              const revealed = await activeAdapter.revealTokenKey(token);
              const payload = activeAdapter.buildImportPayload(siteInfo, token, revealed.key);
              results.push({
                id: token.id,
                ok: true,
                method: revealed.method,
                payload
              });
            } catch (err) {
              results.push({
                id: token.id,
                ok: false,
                error: err && err.message ? err.message : String(err)
              });
            }
          }
          sendResponse({ ok: true, results });
        } catch (err) {
          sendResponse({
            ok: false,
            error: err && err.message ? err.message : String(err)
          });
        }
      })();
      return true;
    }

    return false;
  });

  // 启动被动探测
  initPassiveDetection();
})();
