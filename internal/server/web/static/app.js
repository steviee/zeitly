// zeitly: refresh the overview periodically and confirm before deleting.
(function () {
  "use strict";

  function refresh(el) {
    var secs = parseInt(el.getAttribute("data-refresh"), 10) || 30;
    setInterval(function () {
      // Do not refresh while someone is editing a field.
      if (document.activeElement && el.contains(document.activeElement) &&
          /^(INPUT|SELECT|TEXTAREA)$/.test(document.activeElement.tagName)) {
        return;
      }
      var url = location.pathname + "?partial=1";
      fetch(url, { credentials: "same-origin" })
        .then(function (r) { return r.ok ? r.text() : null; })
        .then(function (html) {
          if (!html) return;
          var tmp = document.createElement("div");
          tmp.innerHTML = html;
          var fresh = tmp.querySelector("[data-refresh]");
          if (fresh) el.innerHTML = fresh.innerHTML;
        })
        .catch(function () {});
    }, secs * 1000);
  }

  document.addEventListener("DOMContentLoaded", function () {
    document.querySelectorAll("[data-refresh]").forEach(refresh);
    document.addEventListener("submit", function (ev) {
      var msg = ev.target.getAttribute("data-confirm");
      if (msg && !confirm(msg)) ev.preventDefault();
    });
    var flash = document.querySelector(".flash");
    if (flash && history.replaceState) {
      history.replaceState(null, "", location.pathname);
    }
  });
})();
