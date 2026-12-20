(function () {
  // Start the two uncached reads before the deferred UI scripts execute.
  // A slow or missing translation bundle must not serialize these requests.
  function read(path) {
    return fetch(path, { cache: "no-store" }).then(function (r) {
      return r.ok ? r.json() : null;
    }).catch(function () { return null; });
  }
  window.__WT_PROFILE_LOAD = {
    snapshot: read("./profile.json"),
    presentation: read("./presentation.json")
  };
  var lang = "en";
  try {
    var q = new URLSearchParams(location.search).get("lang");
    function ok(v) { return v === "en" || v === "zh-CN"; }
    if (ok(q)) lang = q;
    else {
      var saved = localStorage.getItem("wt-lang");
      if (ok(saved)) lang = saved;
    }
  } catch (e) {}
  document.documentElement.lang = lang;
  if (lang !== "en") document.documentElement.setAttribute("data-i18n-pending", "1");
})();
