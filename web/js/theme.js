const THEME_KEY = "wschat-theme";
const root = document.documentElement;
const toggle = document.getElementById("theme-toggle");
const metaThemeColor = document.querySelector('meta[name="theme-color"]');

function applyTheme(theme) {
  const dark = theme === "dark";
  root.dataset.theme = dark ? "dark" : "light";
  if (toggle) {
    toggle.textContent = dark ? "☀ Light mode" : "☾ Dark mode";
    toggle.setAttribute("aria-label", dark ? "Switch to light mode" : "Switch to dark mode");
    toggle.setAttribute("aria-pressed", String(dark));
  }
  metaThemeColor?.setAttribute("content", dark ? "#111522" : "#f7f8fc");
}

let savedTheme = "light";
try {
  const stored = localStorage.getItem(THEME_KEY);
  if (stored === "dark" || stored === "light") savedTheme = stored;
} catch {
  // Theme still works for this page even if storage is unavailable.
}
applyTheme(savedTheme);

toggle?.addEventListener("click", () => {
  const nextTheme = root.dataset.theme === "dark" ? "light" : "dark";
  applyTheme(nextTheme);
  try {
    localStorage.setItem(THEME_KEY, nextTheme);
  } catch {
    // Keep the selected theme for the current page.
  }
});
