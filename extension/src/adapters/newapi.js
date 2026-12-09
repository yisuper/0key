// 0key Companion - New API / One API 站点适配器
// 负责：站点识别、站点信息提取、Token 列表拉取、明文 Key 获取、表格行匹配

(function (root) {
  "use strict";

  function msg(key, fallback) {
    try {
      if (typeof chrome !== "undefined" && chrome.i18n && chrome.i18n.getMessage) {
        const v = chrome.i18n.getMessage(key);
        if (v) return v;
      }
    } catch {
      // ignore
    }
    return fallback;
  }

  function tokenStatusLabel(status) {
    switch (status) {
      case 1:
        return msg("statusEnabled", "Enabled");
      case 2:
        return msg("statusDisabled", "Disabled");
      case 3:
        return msg("statusExpired", "Expired");
      case 4:
        return msg("statusExhausted", "Exhausted");
      default:
        return String(status ?? msg("statusUnknown", "Unknown"));
    }
  }

  function safeJsonParse(raw) {
    if (!raw || typeof raw !== "string") return null;
    try {
      return JSON.parse(raw);
    } catch {
      return null;
    }
  }

  function normalizeBaseUrl(rawUrl, fallbackOrigin) {
    const candidate = typeof rawUrl === "string" ? rawUrl.trim() : "";
    if (candidate) {
      try {
        const parsed = new URL(candidate);
        if (parsed.protocol === "http:" || parsed.protocol === "https:") {
          const isLocalCandidate =
            parsed.hostname === "localhost" ||
            parsed.hostname === "127.0.0.1" ||
            parsed.hostname === "::1";
          const currentHost =
            (fallbackOrigin && new URL(fallbackOrigin).hostname) || "";
          const isLocalCurrent =
            currentHost === "localhost" ||
            currentHost === "127.0.0.1" ||
            currentHost === "::1";

          // 很多自建 New API 站点未修改默认的 http://localhost:3000，忽略这种情况并回退到当前 origin
          if (!isLocalCandidate || isLocalCurrent) {
            let clean = parsed.origin + parsed.pathname;
            clean = clean.replace(/\/+$/, "");
            clean = clean.replace(/\/v1$/i, "");
            return { url: clean, source: "api/status:server_address" };
          }
        }
      } catch {
        // ignore invalid server_address
      }
    }

    const fallback = (fallbackOrigin || "").replace(/\/+$/, "");
    return { url: fallback, source: "location.origin" };
  }

  function normalizeSecretKey(rawKey) {
    if (typeof rawKey !== "string") return "";
    const trimmed = rawKey.trim();
    if (!trimmed) return "";
    if (trimmed.startsWith("sk-")) return trimmed;
    return "sk-" + trimmed;
  }

  function isCompleteSecretKey(rawKey) {
    if (typeof rawKey !== "string") return false;
    const trimmed = rawKey.trim();
    if (!trimmed || trimmed.length < 20) return false;
    if (trimmed.includes("*")) return false;
    return true;
  }

  function maskSecretKey(rawKey) {
    if (typeof rawKey !== "string" || !rawKey.trim()) return "sk-****";
    const trimmed = rawKey.trim();
    if (trimmed.includes("*")) {
      return trimmed.startsWith("sk-") ? trimmed : "sk-" + trimmed;
    }
    const normalized = normalizeSecretKey(trimmed);
    if (normalized.length <= 10) return normalized;
    return normalized.slice(0, 6) + "****" + normalized.slice(-4);
  }

  function isTokenPagePath(pathname) {
    if (!pathname) return false;
    return /^\/(console\/)?(tokens?|(api[-_]?)?keys?)\/?$/i.test(pathname);
  }

  function readLocalStorageUser() {
    try {
      const parsed = safeJsonParse(window.localStorage.getItem("user"));
      if (parsed && typeof parsed === "object" && (parsed.id != null || parsed.username)) {
        return {
          id: parsed.id != null ? String(parsed.id) : "",
          username: parsed.username || "",
          group: parsed.group || "",
          source: "localStorage:user"
        };
      }
    } catch {
      // ignore storage errors
    }
    return null;
  }

  function readLocalStorageStatus() {
    try {
      const parsed = safeJsonParse(window.localStorage.getItem("status"));
      if (parsed && typeof parsed === "object") {
        return parsed;
      }
    } catch {
      // ignore storage errors
    }
    return null;
  }

  let bridgeSeq = 0;

  function postToPageHook(type, payload = {}, timeoutMs = 4000) {
    return new Promise((resolve) => {
      const id = `zk_${Date.now()}_${++bridgeSeq}`;
      let settled = false;

      const timer = setTimeout(() => {
        if (settled) return;
        settled = true;
        window.removeEventListener("message", onMessage);
        resolve({ ok: false, timeout: true, error: "page_hook_timeout" });
      }, timeoutMs);

      function onMessage(event) {
        if (event.source !== window) return;
        const msg = event.data;
        if (!msg || msg.source !== "0key-main" || msg.id !== id) return;
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        window.removeEventListener("message", onMessage);
        resolve(msg);
      }

      window.addEventListener("message", onMessage);
      window.postMessage(
        {
          source: "0key-isolated",
          id,
          type,
          ...payload
        },
        window.location.origin
      );
    });
  }

  async function getPageHookAuthState() {
    const res = await postToPageHook("GET_AUTH_STATE", {}, 600);
    if (!res || !res.ok) {
      return {
        hookActive: false,
        hasBearer: false,
        newApiUser: "",
        headerNames: []
      };
    }
    return {
      hookActive: true,
      hasBearer: Boolean(res.hasBearer),
      newApiUser: res.newApiUser || "",
      headerNames: Array.isArray(res.headerNames) ? res.headerNames : []
    };
  }

  function hasSessionHintCookie() {
    try {
      return /(?:^|;\s*)new_api_has_session=1(?:;|$)/.test(document.cookie || "");
    } catch {
      return false;
    }
  }

  async function fetchJson(path, options) {
    const method = (options && options.method) || "GET";
    const extraHeaders = (options && options.headers) || {};

    // 优先通过 MAIN world page_hook 发起 /api/* 请求，自动带上页面内存中的 Authorization: Bearer JWT
    if (typeof path === "string" && path.startsWith("/api/")) {
      const hookState = await getPageHookAuthState();
      if (hookState.hookActive && (hookState.hasBearer || hookState.newApiUser)) {
        const res = await postToPageHook("API_FETCH", {
          path,
          method,
          headers: extraHeaders
        });
        if (!res.timeout) {
          const text = typeof res.text === "string" ? res.text : "";
          return {
            ok: Boolean(res.ok),
            status: res.status || 0,
            json: safeJsonParse(text),
            text,
            viaPageHook: true,
            authHeaders: hookState.headerNames
          };
        }
      }
    }

    const resp = await fetch(path, {
      credentials: "include",
      ...options,
      headers: {
        Accept: "application/json",
        ...extraHeaders
      }
    });
    const text = await resp.text();
    const json = safeJsonParse(text);
    return {
      ok: resp.ok,
      status: resp.status,
      json,
      text,
      viaPageHook: false,
      authHeaders: []
    };
  }

  async function getUserContext() {
    const hookState = await getPageHookAuthState();
    const authMode = hookState.hasBearer
      ? "Bearer JWT (内存捕获)"
      : hookState.newApiUser
      ? "New-Api-User (请求头捕获)"
      : "Cookie";

    const localUser = readLocalStorageUser();
    if (localUser && localUser.id) {
      return {
        ...localUser,
        authMode,
        hasBearer: hookState.hasBearer,
        hookActive: hookState.hookActive,
        hasSessionHint: hasSessionHintCookie()
      };
    }

    // 回退：通过 /api/user/self 获取当前登录用户信息（New API v1.0 下会自动通过 page_hook 携带 Bearer JWT）
    try {
      const res = await fetchJson("/api/user/self", { method: "GET" });
      if (res.ok && res.json && res.json.success && res.json.data) {
        const d = res.json.data;
        return {
          id: d.id != null ? String(d.id) : hookState.newApiUser || "",
          username: d.username || "",
          group: d.group || "",
          source: res.viaPageHook ? "api/user/self (Bearer JWT)" : "api/user/self",
          authMode,
          hasBearer: hookState.hasBearer,
          hookActive: hookState.hookActive,
          hasSessionHint: hasSessionHintCookie()
        };
      }
    } catch {
      // ignore
    }

    return {
      id: hookState.newApiUser || "",
      username: "",
      group: "",
      source: "none",
      authMode,
      hasBearer: hookState.hasBearer,
      hookActive: hookState.hookActive,
      hasSessionHint: hasSessionHintCookie()
    };
  }

  function buildAuthHeaders(userCtx) {
    const headers = { Accept: "application/json" };
    if (userCtx && userCtx.id) {
      // New API 核心鉴权头：防止 CSRF 与多账号会话错乱
      headers["New-Api-User"] = String(userCtx.id);
    }
    return headers;
  }

  function hasPassiveSignals() {
    if (hasSessionHintCookie()) {
      return { hit: true, reason: "cookie:new_api_has_session" };
    }
    const localUser = readLocalStorageUser();
    const localStatus = readLocalStorageStatus();
    if (localStatus && ("system_name" in localStatus || "quota_per_unit" in localStatus || "server_address" in localStatus)) {
      return { hit: true, reason: "localStorage:status" };
    }
    if (localUser && localUser.id) {
      return { hit: true, reason: "localStorage:user" };
    }
    if (isTokenPagePath(window.location.pathname)) {
      const hasSemiTable = Boolean(document.querySelector(".semi-table, .semi-layout"));
      if (hasSemiTable) {
        return { hit: true, reason: "dom:semi-table" };
      }
    }
    return { hit: false, reason: "" };
  }

  function looksLikeNewApiStatus(statusData) {
    if (!statusData || typeof statusData !== "object") return false;
    const knownKeys = [
      "system_name",
      "server_address",
      "quota_per_unit",
      "display_in_currency",
      "version",
      "start_time",
      "api_info_enabled",
      "quota_display_type"
    ];
    let matches = 0;
    for (const k of knownKeys) {
      if (k in statusData) matches++;
    }
    return matches >= 2;
  }

  function parseTokenListResponse(json) {
    if (!json || typeof json !== "object") {
      return { ok: false, error: "响应不是合法的 JSON", items: [], total: 0 };
    }
    if (json.success === false) {
      return {
        ok: false,
        error: json.message || "服务端返回 success=false",
        items: [],
        total: 0
      };
    }

    const data = json.data;
    if (Array.isArray(data)) {
      return {
        ok: true,
        items: data,
        total: data.length,
        pageFormat: "array"
      };
    }
    if (data && typeof data === "object" && Array.isArray(data.items)) {
      return {
        ok: true,
        items: data.items,
        total: typeof data.total === "number" ? data.total : data.items.length,
        page: data.page,
        pageSize: data.page_size,
        pageFormat: "paginated_items"
      };
    }
    return { ok: false, error: "未识别的 /api/token/ 返回格式", items: [], total: 0 };
  }

  function normalizeToken(item, userCtx) {
    const rawKey = typeof item.key === "string" ? item.key : "";
    const complete = isCompleteSecretKey(rawKey);
    const rawGroup = typeof item.group === "string" ? item.group.trim() : "";
    let group = rawGroup;
    let groupSource = "token.group";
    if (!group) {
      if (userCtx && userCtx.group) {
        group = userCtx.group;
        groupSource = "user.group";
      } else {
        group = "default";
        groupSource = "fallback:default";
      }
    }

    let models = [];
    if (item.model_limits_enabled && typeof item.model_limits === "string" && item.model_limits.trim()) {
      models = item.model_limits
        .split(",")
        .map((m) => m.trim())
        .filter(Boolean);
    }

    return {
      id: item.id,
      name: (item.name && String(item.name).trim()) || msg("unnamedToken", "(Unnamed)"),
      group,
      rawGroup,
      groupSource,
      status: item.status,
      statusLabel: tokenStatusLabel(item.status),
      rawKey,
      keyIsComplete: complete,
      maskedKey: maskSecretKey(rawKey),
      models,
      remainQuota: item.remain_quota,
      unlimitedQuota: Boolean(item.unlimited_quota),
      expiredTime: item.expired_time,
      createdTime: item.created_time
    };
  }

  function extractKeyFromRevealResponse(json) {
    if (!json || typeof json !== "object") return "";
    if (json.success === false) return "";
    const data = json.data;
    if (typeof data === "string" && data.trim()) {
      return data.trim();
    }
    if (data && typeof data === "object" && typeof data.key === "string" && data.key.trim()) {
      return data.key.trim();
    }
    return "";
  }

  const NewApiAdapter = {
    id: "newapi",
    label: "New API",

    isTokenPage() {
      return isTokenPagePath(window.location.pathname);
    },

    hasPassiveSignals,

    async detect(options = {}) {
      const forceNetwork = Boolean(options.forceNetwork);
      const passive = hasPassiveSignals();
      const onTokenPage = isTokenPagePath(window.location.pathname);

      if (!forceNetwork && !passive.hit && !onTokenPage) {
        return { matched: false, reason: "no_passive_signal" };
      }

      try {
        const res = await fetchJson("/api/status", { method: "GET" });
        if (res.ok && res.json && res.json.success && looksLikeNewApiStatus(res.json.data)) {
          const siteInfo = this._buildSiteInfo(res.json.data, "api/status");
          return {
            matched: true,
            adapterId: this.id,
            adapterLabel: this.label,
            reason: "api/status",
            passiveSignal: passive.reason || "",
            onTokenPage,
            siteInfo
          };
        }
      } catch {
        // fallback to localStorage status check if network failed
      }

      const localStatus = readLocalStorageStatus();
      if (looksLikeNewApiStatus(localStatus)) {
        const siteInfo = this._buildSiteInfo(localStatus, "localStorage:status");
        return {
          matched: true,
          adapterId: this.id,
          adapterLabel: this.label,
          reason: "localStorage:status",
          passiveSignal: passive.reason || "",
          onTokenPage,
          siteInfo
        };
      }

      return { matched: false, reason: "status_mismatch" };
    },

    _detectIconUrl(statusData, origin) {
      const candidates = [];
      if (statusData && typeof statusData.logo === "string" && statusData.logo.trim()) {
        candidates.push(statusData.logo.trim());
      }
      try {
        const links = document.querySelectorAll('link[rel*="icon"]');
        for (const el of links) {
          const href = (el.getAttribute("href") || "").trim();
          if (href) candidates.push(href);
        }
      } catch {
        // ignore DOM access errors
      }
      for (const raw of candidates) {
        if (/^data:image\//i.test(raw)) {
          if (raw.length <= 256 * 1024) return raw;
          continue;
        }
        try {
          const resolved = new URL(raw, origin).href;
          if (/^https?:\/\//i.test(resolved)) return resolved;
        } catch {
          // ignore invalid URL
        }
      }
      return "";
    },

    _buildSiteInfo(statusData, statusSource) {
      const origin = window.location.origin;
      const urlResult = normalizeBaseUrl(statusData && statusData.server_address, origin);
      const rawName = statusData && typeof statusData.system_name === "string" ? statusData.system_name.trim() : "";
      const providerName = rawName || window.location.hostname;
      const nameSource = rawName ? `${statusSource}:system_name` : "location.hostname";
      const iconUrl = this._detectIconUrl(statusData, origin);

      return {
        providerName,
        baseUrl: urlResult.url,
        siteUrl: origin,
        iconUrl,
        version: (statusData && statusData.version) || "",
        sourceUrl: window.location.href,
        diagnostics: {
          statusSource,
          nameSource,
          urlSource: urlResult.source,
          rawServerAddress: (statusData && statusData.server_address) || ""
        }
      };
    },

    async getSiteInfo() {
      try {
        const res = await fetchJson("/api/status", { method: "GET" });
        if (res.ok && res.json && res.json.success && res.json.data) {
          return this._buildSiteInfo(res.json.data, "api/status");
        }
      } catch {
        // ignore
      }
      const localStatus = readLocalStorageStatus();
      return this._buildSiteInfo(localStatus || {}, localStatus ? "localStorage:status" : "fallback");
    },

    async listTokens() {
      const userCtx = await getUserContext();
      const headers = buildAuthHeaders(userCtx);
      const pageSize = 100;
      const maxPages = 10;

      // 先请求 p=0，兼容 0-indexed 旧版和 1-indexed 新版
      let firstPage = 0;
      let res = await fetchJson(`/api/token/?p=${firstPage}&size=${pageSize}`, {
        method: "GET",
        headers
      });

      if (!res.ok) {
        const msg = (res.json && res.json.message) || `HTTP ${res.status}`;
        const err = new Error(`拉取 /api/token/ 失败（${msg}），请确认已登录该站点`);
        if (res.status === 401 && !userCtx.hasBearer && (userCtx.hasSessionHint || !userCtx.hookActive)) {
          err.needsPageReload = true;
          err.message = msg(
            "errNeedsReload",
            "Detected New API v1.0 in-memory JWT auth, but no Bearer token was captured yet. Refresh this page once and try again."
          );
        }
        throw err;
      }

      let parsed = parseTokenListResponse(res.json);
      if (!parsed.ok) {
        throw new Error(`解析 /api/token/ 失败：${parsed.error}`);
      }

      // 如果 p=0 返回空数组但 total > 0，说明是严格 1-indexed 分页，重试 p=1
      if (parsed.items.length === 0 && parsed.total > 0) {
        firstPage = 1;
        res = await fetchJson(`/api/token/?p=1&size=${pageSize}`, {
          method: "GET",
          headers
        });
        parsed = parseTokenListResponse(res.json);
      }

      const allRawItems = [...parsed.items];
      const total = parsed.total || allRawItems.length;
      const isOneIndexed = firstPage === 1 || parsed.page === 1;

      let fetchedPages = 1;
      while (allRawItems.length < total && fetchedPages < maxPages) {
        const nextPage = isOneIndexed ? fetchedPages + 1 : fetchedPages;
        const nextRes = await fetchJson(`/api/token/?p=${nextPage}&size=${pageSize}`, {
          method: "GET",
          headers
        });
        if (!nextRes.ok) break;
        const nextParsed = parseTokenListResponse(nextRes.json);
        if (!nextParsed.ok || nextParsed.items.length === 0) break;
        allRawItems.push(...nextParsed.items);
        fetchedPages++;
      }

      // 按 id 去重
      const seenIds = new Set();
      const deduped = [];
      for (const item of allRawItems) {
        if (item && item.id != null) {
          if (seenIds.has(item.id)) continue;
          seenIds.add(item.id);
        }
        deduped.push(normalizeToken(item, userCtx));
      }

      return {
        tokens: deduped,
        total,
        userContext: userCtx,
        pageFormat: parsed.pageFormat
      };
    },

    async revealTokenKey(token) {
      if (!token) {
        throw new Error("缺少 token 对象");
      }

      // 策略 1：列表接口已经直接返回完整明文 Key（旧版 New API / One API）
      if (isCompleteSecretKey(token.rawKey)) {
        return {
          key: normalizeSecretKey(token.rawKey),
          method: "list_api_inline"
        };
      }

      const userCtx = await getUserContext();
      const headers = buildAuthHeaders(userCtx);
      const attempts = [];

      // 策略 2：新版 New API 的专用获取 Key 接口 POST /api/token/:id/key
      try {
        const postRes = await fetchJson(`/api/token/${encodeURIComponent(token.id)}/key`, {
          method: "POST",
          headers
        });
        const extracted = extractKeyFromRevealResponse(postRes.json);
        if (postRes.ok && isCompleteSecretKey(extracted)) {
          return {
            key: normalizeSecretKey(extracted),
            method: "post_token_key_api"
          };
        }
        attempts.push(
          `POST /api/token/${token.id}/key -> HTTP ${postRes.status}` +
            (postRes.json && postRes.json.message ? ` (${postRes.json.message})` : "")
        );
      } catch (err) {
        attempts.push(`POST /api/token/${token.id}/key -> ${err.message}`);
      }

      // 策略 3：回退尝试单条详情接口 GET /api/token/:id
      try {
        const getRes = await fetchJson(`/api/token/${encodeURIComponent(token.id)}`, {
          method: "GET",
          headers
        });
        const extracted = extractKeyFromRevealResponse(getRes.json);
        if (getRes.ok && isCompleteSecretKey(extracted)) {
          return {
            key: normalizeSecretKey(extracted),
            method: "get_token_detail_api"
          };
        }
        attempts.push(
          `GET /api/token/${token.id} -> HTTP ${getRes.status}` +
            (getRes.json && getRes.json.message ? ` (${getRes.json.message})` : "")
        );
      } catch (err) {
        attempts.push(`GET /api/token/${token.id} -> ${err.message}`);
      }

      throw new Error(`无法获取明文 Key：${attempts.join("；")}`);
    },

    buildImportPayload(siteInfo, token, revealedKey) {
      const payload = {
        name: siteInfo.providerName,
        url: siteInfo.baseUrl,
        key_name: token.name,
        group: token.group,
        key: revealedKey
      };
      if (siteInfo.siteUrl) payload.site_url = siteInfo.siteUrl;
      if (siteInfo.iconUrl) payload.icon_url = siteInfo.iconUrl;
      return payload;
    },

    findTokenTableRows() {
      // 新版 New API（Semi Design）
      const semiRows = Array.from(document.querySelectorAll(".semi-table-tbody tr.semi-table-row"));
      if (semiRows.length > 0) return semiRows;

      // 标准 HTML 表格（New API v1.0 shadcn/TanStack Table、One API Semantic UI / Ant Design）
      const genericRows = Array.from(document.querySelectorAll("table tbody tr")).filter((tr) => {
        const cells = tr.querySelectorAll("td");
        return cells.length >= 3;
      });
      if (genericRows.length > 0) return genericRows;

      // ARIA Grid / Flex 表格回退
      const ariaRows = Array.from(document.querySelectorAll('[role="row"]')).filter((row) => {
        return row.querySelectorAll('[role="cell"]').length >= 3;
      });
      return ariaRows;
    },

    matchRowToToken(row, rowIndex, tokens) {
      if (!Array.isArray(tokens) || tokens.length === 0) return null;
      const cellEls = Array.from(row.querySelectorAll('td, [role="cell"]'));
      const cells = cellEls.map((td) => (td.innerText || td.textContent || "").trim());
      const fullRowText = cells.join(" ");

      // 1. 优先精确匹配名称（且如果存在同名，结合分组文本区分）
      const nameMatches = tokens.filter((t) =>
        cells.some((cellText) => cellText === t.name || cellText.startsWith(t.name + "\n"))
      );
      if (nameMatches.length === 1) {
        return nameMatches[0];
      }
      if (nameMatches.length > 1) {
        const groupMatch = nameMatches.find((t) => t.group && fullRowText.includes(t.group));
        if (groupMatch) return groupMatch;
      }

      // 2. 次选：在整行文本中模糊匹配名称
      const looseMatches = tokens.filter((t) => t.name && t.name !== "(未命名)" && fullRowText.includes(t.name));
      if (looseMatches.length === 1) {
        return looseMatches[0];
      }

      // 3. 回退：按当前页行索引匹配
      return tokens[rowIndex] || null;
    },

    // 导出内部辅助函数便于单测
    _internals: {
      normalizeBaseUrl,
      normalizeSecretKey,
      isCompleteSecretKey,
      maskSecretKey,
      isTokenPagePath,
      looksLikeNewApiStatus,
      parseTokenListResponse,
      normalizeToken,
      extractKeyFromRevealResponse
    }
  };

  if (typeof module !== "undefined" && module.exports) {
    module.exports = NewApiAdapter;
  } else {
    root.__ZEROKEY_ADAPTERS__ = root.__ZEROKEY_ADAPTERS__ || [];
    root.__ZEROKEY_ADAPTERS__.push(NewApiAdapter);
  }
})(typeof globalThis !== "undefined" ? globalThis : window);
