// 跨端统一的网关错误语义。浏览器会隐藏 DNS/拒绝连接/TLS 的具体原因，
// 所以 WebUI 只能把 fetch 网络失败归到 network；HTTP 状态和 server 机器码可以精确分类。
'use strict';

(function (root) {
  const KINDS = [
    'bad_url', 'dns', 'connection_refused', 'timeout', 'unauthorized',
    'tls', 'server', 'storage', 'network', 'contract',
  ];

  function serverCode(data) {
    const err = data && data.error;
    if (err && typeof err === 'object' && typeof err.code === 'string') return err.code;
    return '';
  }

  function classifyHttp(status, data) {
    const code = serverCode(data);
    if (status === 401 || status === 403) return 'unauthorized';
    if (code === 'storage_unavailable') return 'storage';
    if (status === 408 || status === 504) return 'timeout';
    if (status >= 500) return 'server';
    return '';
  }

  function classifyFetchError() {
    // Fetch API 出于安全原因不把 DNS、connection refused、TLS 细节暴露给页面。
    return 'network';
  }

  function message(t, kind, vars) {
    return t('err_' + kind, vars || {});
  }

  const api = {
    KINDS,
    serverCode,
    classifyHttp,
    classifyFetchError,
    message,
  };
  root.AgwErrors = api;
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
})(typeof globalThis !== 'undefined' ? globalThis : window);
