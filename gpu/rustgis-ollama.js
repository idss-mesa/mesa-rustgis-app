// Copyright The MESA RustGIS App authors
// SPDX-License-Identifier: Apache-2.0
//
// GPU image only. Points RustGIS's AI Assistant at the model in this analysis, before RustGIS reads
// its settings. What the user has chosen in the assistant's own settings is kept.
//
// It also lets the assistant's requests to this analysis through the DE's login. RustGIS sends all
// of the assistant's requests without cookies, and vice-proxy redirects a request without its
// session cookie to the login page, which the browser refuses to follow. Requests to any other
// address (a provider the user chose) are left as RustGIS makes them.
(function () {
  "use strict";
  const PRE = "rustgis.assistant_";
  const OURS = location.origin + "/ollama/v1/";
  const fetch = window.fetch;
  window.fetch = function (url, init) {
    if (typeof url === "string" && url.startsWith(OURS)) {
      return fetch.call(window, url, { ...init, credentials: "same-origin" });
    }
    return fetch.apply(window, arguments);
  };
  try {
    // Every analysis has its own address and so starts with no settings: the address written
    // here is never another analysis's.
    const defaults = {
      url_ollama: location.origin + "/ollama/v1",
      provider: "ollama",
      model_ollama: "@MODEL@",
      pause_ollama: "off",
    };
    for (const [k, v] of Object.entries(defaults)) {
      if (localStorage.getItem(PRE + k) === null) localStorage.setItem(PRE + k, v);
    }
  } catch (e) {
    console.warn("rgis-host: the browser keeps no settings; choose Ollama in the AI Assistant's settings", e);
  }
})();
