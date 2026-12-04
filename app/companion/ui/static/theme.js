// Applied before first paint so the saved theme never flashes.
(function () {
  var pref = localStorage.getItem("badger-theme") || "auto";
  var dark = pref === "dark" || (pref === "auto" && matchMedia("(prefers-color-scheme: dark)").matches);
  document.documentElement.dataset.themePref = pref;
  document.documentElement.dataset.theme = dark ? "dark" : "light";
})();
