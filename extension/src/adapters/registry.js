// 0key Companion - 站点适配器注册表
// 后续适配其他供应商站点时，只需新增 src/adapters/<site>.js 并在 manifest.json 中引入即可自动注册。

(function (root) {
  "use strict";

  const Registry = {
    getAll() {
      return Array.isArray(root.__ZEROKEY_ADAPTERS__) ? root.__ZEROKEY_ADAPTERS__ : [];
    },

    getById(id) {
      return this.getAll().find((a) => a.id === id) || null;
    },

    async detectCurrentSite(options = {}) {
      const adapters = this.getAll();
      for (const adapter of adapters) {
        try {
          const result = await adapter.detect(options);
          if (result && result.matched) {
            return { adapter, detection: result };
          }
        } catch (err) {
          console.warn(`[0key] adapter ${adapter.id} detect failed:`, err);
        }
      }
      return { adapter: null, detection: { matched: false, reason: "no_adapter_matched" } };
    }
  };

  if (typeof module !== "undefined" && module.exports) {
    module.exports = Registry;
  } else {
    root.__ZEROKEY_REGISTRY__ = Registry;
  }
})(typeof globalThis !== "undefined" ? globalThis : window);
