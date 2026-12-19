// A context token lasts a few minutes, and a Home widget stays open much longer. The page
// asks the core frame for a fresh token (togavsu:context.refresh) every minute and
// whenever the page comes back into view, and writes it into every form's context field,
// so a note typed on a page left open still saves. It also writes it into the layout's
// Customize and Done links and each layout form's way back (the back field), so a layout
// change made on a page left open still opens and returns to the tab. Nothing waits on
// the answer: an unanswered request leaves the page as it was.
(function () {
  if (window.parent === window) return;
  var seq = 0;
  var asked = {};
  // withToken is address u with its context parameter set to token; an address with
  // no context parameter is left as it is.
  function withToken(u, token) {
    try {
      var x = new URL(u, window.location.href);
      if (x.origin !== window.location.origin || !x.searchParams.has("context")) return u;
      x.searchParams.set("context", token);
      return x.pathname + x.search + x.hash;
    } catch (e) {
      return u;
    }
  }
  function apply(token) {
    var fields = document.querySelectorAll("input[name=context]");
    for (var i = 0; i < fields.length; i++) fields[i].value = token;
    var backs = document.querySelectorAll("input[name=back]");
    for (var j = 0; j < backs.length; j++) backs[j].value = withToken(backs[j].value, token);
    var links = document.querySelectorAll("#page-setups a[href]");
    for (var k = 0; k < links.length; k++) links[k].setAttribute("href", withToken(links[k].getAttribute("href"), token));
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
