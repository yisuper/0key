// 0key Companion - MV3 Service Worker
// 负责：
// 1. 维护当前标签页的站点探测状态（更新扩展图标角标）
// 2. 通过 Chrome Native Messaging（dev.zerokey.host）与本机 0key 进程安全通信

const NATIVE_HOST_NAME = "dev.zerokey.host";
const tabStates = new Map();

function callNativeHost(message) {
  return new Promise((resolve) => {
    try {
      chrome.runtime.sendNativeMessage(NATIVE_HOST_NAME, message, (response) => {
        if (chrome.runtime.lastError) {
          resolve({
            ok: false,
            connected: false,
            extensionId: chrome.runtime.id,
            error: chrome.runtime.lastError.message || "Native host unavailable"
          });
          return;
        }
        resolve({
          ...(response || {}),
          connected: true,
          extensionId: chrome.runtime.id
        });
      });
    } catch (err) {
      resolve({
        ok: false,
        connected: false,
        extensionId: chrome.runtime.id,
        error: err && err.message ? err.message : String(err)
      });
    }
  });
}

chrome.runtime.onMessage.addListener((msg, sender, sendResponse) => {
  if (!msg || typeof msg !== "object") return false;

  if (msg.type === "ZEROKEY_SITE_DETECTED" && sender.tab && sender.tab.id != null) {
    const tabId = sender.tab.id;
    tabStates.set(tabId, {
      matched: Boolean(msg.matched),
      adapterId: msg.adapterId || "",
      adapterLabel: msg.adapterLabel || "",
      providerName: msg.providerName || "",
      updatedAt: Date.now()
    });

    if (msg.matched) {
      chrome.action.setBadgeText({ tabId, text: "0k" });
      chrome.action.setBadgeBackgroundColor({ tabId, color: "#4D9ABF" });
    } else {
      chrome.action.setBadgeText({ tabId, text: "" });
    }
    sendResponse({ ok: true });
    return false;
  }

  if (msg.type === "ZEROKEY_GET_TAB_STATE") {
    const tabId = msg.tabId;
    sendResponse({ ok: true, state: tabStates.get(tabId) || null });
    return false;
  }

  if (msg.type === "ZEROKEY_NATIVE_PING") {
    callNativeHost({ action: "ping" }).then(sendResponse);
    return true;
  }

  if (msg.type === "ZEROKEY_NATIVE_IMPORT") {
    callNativeHost({ action: "import_key", payload: msg.payload }).then(sendResponse);
    return true;
  }

  if (msg.type === "ZEROKEY_NATIVE_IMPORT_BATCH") {
    callNativeHost({ action: "import_batch", payloads: msg.payloads }).then(sendResponse);
    return true;
  }

  return false;
});

chrome.tabs.onRemoved.addListener((tabId) => {
  tabStates.delete(tabId);
});
