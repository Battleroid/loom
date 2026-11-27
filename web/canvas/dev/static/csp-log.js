/* Dev only. Counts and logs every CSP violation on the page (window.__csp) and reports it to the dev server. */
(function () {
  var box = (window.__csp = { count: 0, list: [] });
  document.addEventListener("securitypolicyviolation", function (e) {
    var info = {
      directive: e.effectiveDirective || e.violatedDirective,
      blocked: e.blockedURI,
      source: e.sourceFile,
      line: e.lineNumber,
      sample: e.sample,
    };
    box.count++;
    box.list.push(info);
    console.error("[csp] securitypolicyviolation " + JSON.stringify(info));
    try { navigator.sendBeacon("/dev/csp", JSON.stringify(info)); } catch (_) {}
  });
})();
