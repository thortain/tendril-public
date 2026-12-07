"use strict";

// Only this appearance preference is persistent. No credentials or job content.
function setTendrilTheme(theme) {
  if (theme !== "dark" && theme !== "light") return;
  document.documentElement.dataset.theme = theme;
  try { localStorage.setItem("tendril.theme", theme); } catch (_) { /* Storage may be disabled. */ }
  const button = document.getElementById("theme-toggle");
  if (button) {
    const next = theme === "dark" ? "light" : "dark";
    button.querySelector("use")?.setAttribute("href", "#i-" + (next === "light" ? "sun" : "moon"));
    button.title = "Use " + next + " theme";
    button.setAttribute("aria-label", button.title);
  }
}
let savedTheme = "dark";
try { if (localStorage.getItem("tendril.theme") === "light") savedTheme = "light"; } catch (_) { }
setTendrilTheme(savedTheme);
document.addEventListener("DOMContentLoaded", () => {
  setTendrilTheme(document.documentElement.dataset.theme);
  document.getElementById("theme-toggle")?.addEventListener("click", () =>
    setTendrilTheme(document.documentElement.dataset.theme === "dark" ? "light" : "dark"));
});
