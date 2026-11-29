// Shared page behavior: viewer identity, actor headers on htmx requests,
// error toasts, copy buttons and relative times.
(function () {
  "use strict";

  function store(k, v) {
    try { if (v === undefined) return localStorage.getItem(k); localStorage.setItem(k, v); } catch (e) { return null; }
  }
  function randomId(n) {
    const a = new Uint8Array(n); crypto.getRandomValues(a);
    return Array.from(a, (b) => b.toString(16).padStart(2, "0")).join("");
  }
  const CW = (window.CW = window.CW || {});
  CW.clientId = (function () {
    // one id per tab (sessionStorage), so two tabs are two cursors
    try {
      let id = sessionStorage.getItem("cw-client");
      if (!id) { id = randomId(8); sessionStorage.setItem("cw-client", id); }
      return id;
    } catch (e) { return randomId(8); }
  })();
  CW.name = function () {
    let n = store("cw-name");
    if (!n) { n = "guest-" + randomId(2); store("cw-name", n); }
    return n;
  };
  CW.setName = function (n) { n = (n || "").trim().slice(0, 40); if (n) store("cw-name", n); return CW.name(); };
  CW.headers = function () { return { "X-Actor-Name": CW.name(), "X-Actor-Kind": "human" }; };

  CW.toast = function (msg, kind, ms) {
    const box = document.getElementById("toasts");
    if (!box) { if (kind === "error") alert(msg); return; }
    const el = document.createElement("div");
    el.className = "toast " + (kind || "");
    el.textContent = msg;
    box.appendChild(el);
    setTimeout(() => el.remove(), ms || 3500);
  };

  CW.copy = async function (text) {
    try { await navigator.clipboard.writeText(text); return true; } catch (e) {
      const ta = document.createElement("textarea");
      ta.value = text; document.body.appendChild(ta); ta.select();
      let ok = false; try { ok = document.execCommand("copy"); } catch (e2) {}
      ta.remove(); return ok;
    }
  };

  document.addEventListener("htmx:configRequest", (e) => {
    Object.assign(e.detail.headers, CW.headers());
  });
  document.addEventListener("cw:error", (e) => CW.toast((e.detail && e.detail.value) || "Error", "error"));
  document.addEventListener("htmx:responseError", (e) => {
    CW.toast("Request failed: " + (e.detail.xhr.responseText || e.detail.xhr.status).toString().slice(0, 200), "error");
  });

  document.addEventListener("click", async (e) => {
    const b = e.target.closest("[data-copy]");
    if (!b) return;
    const ok = await CW.copy(b.dataset.copy);
    const old = b.textContent;
    b.textContent = ok ? "Copied" : "Copy failed";
    setTimeout(() => (b.textContent = old), 1500);
  });

  function relTimes(root) {
    const rtf = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });
    (root || document).querySelectorAll("time.reltime").forEach((t) => {
      const d = new Date(t.getAttribute("datetime"));
      if (isNaN(d)) return;
      const s = (d - Date.now()) / 1000;
      const abs = Math.abs(s);
      let txt;
      if (abs < 60) txt = rtf.format(Math.round(s), "second");
      else if (abs < 3600) txt = rtf.format(Math.round(s / 60), "minute");
      else if (abs < 86400) txt = rtf.format(Math.round(s / 3600), "hour");
      else txt = rtf.format(Math.round(s / 86400), "day");
      t.textContent = txt;
      t.title = d.toLocaleString();
    });
  }
  document.addEventListener("DOMContentLoaded", () => relTimes());
  document.addEventListener("htmx:afterSwap", (e) => relTimes(e.target));
})();
