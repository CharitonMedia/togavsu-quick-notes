// A context token lasts a few minutes, and a Home widget stays open much longer. The page
// asks the core frame for a fresh token (togavsu:context.refresh) every minute and
// whenever the page comes back into view, and writes it into every form's context field,
// so a note typed on a page left open still saves. Nothing waits on the answer: an
// unanswered request leaves the page as it was.
(function () {
  if (window.parent === window) return;
  var seq = 0;
  var asked = {};
  function apply(token) {
    var fields = document.querySelectorAll("input[name=context]");
    for (var i = 0; i < fields.length; i++) fields[i].value = token;
  }
  function refresh() {
    seq++;
    var id = "quick-notes-" + seq;
    asked[id] = true;
    window.parent.postMessage({ type: "togavsu:context.refresh", request_id: id }, "*");
  }
  window.addEventListener("message", function (ev) {
    var d = ev.data;
    if (ev.source !== window.parent || !d || typeof d !== "object" || !asked[d.request_id]) return;
    delete asked[d.request_id];
    if (d.type === "togavsu:context.token" && typeof d.token === "string" && d.token !== "") apply(d.token);
  });
  setInterval(refresh, 60 * 1000);
  document.addEventListener("visibilitychange", function () {
    if (document.visibilityState === "visible") refresh();
  });
  window.addEventListener("focus", refresh);
})();
