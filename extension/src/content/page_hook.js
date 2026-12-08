// 0key Companion - MAIN World Passive Auth Hook (run_at: document_start)
// 目的：适配 New API v1.0+ 的内存 JWT 鉴权模型（Access Token 仅存在内存并通过 Authorization: Bearer 发送，不落盘）。
// 安全设计：
// 1. 被动观察同源 /api/* 请求头，绝不主动调用 refresh 接口，避免触发 Refresh Token 轮换冲突。
// 2. 捕获到的 Authorization 仅保存在闭包私有变量中，绝不写入 localStorage / sessionStorage / window。
// 3. 仅响应同源 /api/* 的桥接请求，不向消息总线暴露明文 Bearer Token。

(function () {
  "use strict";

  if (window.__zerokeyPageHookInstalled) return;
  window.__zerokeyPageHookInstalled = true;

  const captured = {
    authorization: "",
    newApiUser: "",
    veloeraUser: "",
    rixApiUser: "",
    updatedAt: 0
  };

  function isSameOriginApiUrl(rawUrl) {
    if (!rawUrl) return false;
    try {
      const u = new URL(String(rawUrl), window.location.origin);
      return u.origin === window.location.origin && u.pathname.startsWith("/api/");
    } catch {
      return false;
    }
  }

  function recordHeader(name, value) {
    if (!name || value == null) return;
    const lower = String(name).toLowerCase();
    const val = String(value).trim();
    if (!val) return;

    if (lower === "authorization" && /^bearer\s+\S+/i.test(val)) {
      captured.authorization = val;
      captured.updatedAt = Date.now();
    } else if (lower === "new-api-user") {
      captured.newApiUser = val;
      captured.updatedAt = Date.now();
    } else if (lower === "veloera-user") {
      captured.veloeraUser = val;
      captured.updatedAt = Date.now();
    } else if (lower === "rix-api-user") {
      captured.rixApiUser = val;
      captured.updatedAt = Date.now();
    }
  }

  function inspectHeaders(headersLike) {
    if (!headersLike) return;
    try {
      if (typeof Headers !== "undefined" && headersLike instanceof Headers) {
        headersLike.forEach((v, k) => recordHeader(k, v));
      } else if (Array.isArray(headersLike)) {
        for (const pair of headersLike) {
          if (Array.isArray(pair) && pair.length >= 2) {
            recordHeader(pair[0], pair[1]);
          }
        }
      } else if (typeof headersLike === "object") {
        for (const [k, v] of Object.entries(headersLike)) {
          recordHeader(k, v);
        }
      }
    } catch {
      // ignore malformed headers
    }
  }

  // 1. Hook window.fetch
  const origFetch = window.fetch.bind(window);
  window.fetch = function (input, init) {
    try {
      const url = typeof input === "string" ? input : input && input.url ? input.url : "";
      if (isSameOriginApiUrl(url)) {
        if (input && typeof input === "object" && input.headers) {
          inspectHeaders(input.headers);
        }
        if (init && init.headers) {
          inspectHeaders(init.headers);
        }
      }
    } catch {
      // never interfere with page fetch
    }
    return origFetch(input, init);
  };

  // 2. Hook XMLHttpRequest (axios 等库在浏览器默认使用 XHR)
  const XHRProto = window.XMLHttpRequest && window.XMLHttpRequest.prototype;
  if (XHRProto) {
    const origOpen = XHRProto.open;
    const origSetHeader = XHRProto.setRequestHeader;

    XHRProto.open = function (method, url) {
      try {
        this.__zkApiUrl = isSameOriginApiUrl(url);
      } catch {
        this.__zkApiUrl = false;
      }
      return origOpen.apply(this, arguments);
    };

    XHRProto.setRequestHeader = function (name, value) {
      try {
        if (this.__zkApiUrl) {
          recordHeader(name, value);
        }
      } catch {
        // ignore
      }
      return origSetHeader.apply(this, arguments);
    };
  }

  // 3. 响应 ISOLATED world content script 的桥接请求
  window.addEventListener("message", async (event) => {
    if (event.source !== window) return;
    const msg = event.data;
    if (!msg || msg.source !== "0key-isolated" || !msg.id) return;

    if (msg.type === "GET_AUTH_STATE") {
      const headerNames = [];
      if (captured.authorization) headerNames.push("Authorization");
      if (captured.newApiUser) headerNames.push("New-Api-User");
      if (captured.veloeraUser) headerNames.push("Veloera-User");
      if (captured.rixApiUser) headerNames.push("Rix-Api-User");

      window.postMessage(
        {
          source: "0key-main",
          id: msg.id,
          ok: true,
          hasBearer: Boolean(captured.authorization),
          newApiUser: captured.newApiUser || "",
          headerNames,
          updatedAt: captured.updatedAt
        },
        window.location.origin
      );
      return;
    }

    if (msg.type === "API_FETCH") {
      const path = typeof msg.path === "string" ? msg.path : "";
      if (!path.startsWith("/api/")) {
        window.postMessage(
          { source: "0key-main", id: msg.id, ok: false, status: 400, text: "", error: "invalid api path" },
          window.location.origin
        );
        return;
      }

      const headers = {
        Accept: "application/json",
        ...(msg.headers && typeof msg.headers === "object" ? msg.headers : {})
      };
      if (captured.authorization && !headers.Authorization && !headers.authorization) {
        headers.Authorization = captured.authorization;
      }
      if (captured.newApiUser && !headers["New-Api-User"]) {
        headers["New-Api-User"] = captured.newApiUser;
      }
      if (captured.veloeraUser && !headers["Veloera-User"]) {
        headers["Veloera-User"] = captured.veloeraUser;
      }
      if (captured.rixApiUser && !headers["Rix-Api-User"]) {
        headers["Rix-Api-User"] = captured.rixApiUser;
      }

      try {
        const resp = await origFetch(path, {
          method: msg.method || "GET",
          credentials: "include",
          headers
        });
        const text = await resp.text();
        window.postMessage(
          {
            source: "0key-main",
            id: msg.id,
            ok: resp.ok,
            status: resp.status,
            text
          },
          window.location.origin
        );
      } catch (err) {
        window.postMessage(
          {
            source: "0key-main",
            id: msg.id,
            ok: false,
            status: 0,
            text: "",
            error: err && err.message ? err.message : String(err)
          },
          window.location.origin
        );
      }
    }
  });
})();
