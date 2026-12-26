// Runs before first paint so the page never flashes the wrong theme. A file, not inline: the CSP forbids inline scripts.
(function () {
  var t = null;
  try { t = localStorage.getItem("amc.theme"); } catch { /* storage may be blocked */ }
  if (t !== "dark" && t !== "light") t = matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark";
  document.documentElement.dataset.theme = t;
})();
