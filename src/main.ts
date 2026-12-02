import { ensureAIToolVisible, initReactAITools, leaveReactAITools, recordRecentAITool, refreshAIToolsOverflowLabel, requestAITab, showReactAITool } from "./react/ai/entry";
import { requestAISpaceFocus, showReactAISpace } from "./react/aispace/entry";
import { initReactSkills, showReactSkills } from "./react/skills/entry";
import { requestSettingsSection, setSettingsLangHandler, showReactSettings } from "./react/settings/entry";
import { showReactLarge } from "./react/large/entry";
import { showReactPhotos } from "./react/photos/entry";
import { showReactApps, requestAppsFilter, requestAppsUninstall } from "./react/apps/entry";
import { showReactProcess, openReactProcess, setProcessHandlers } from "./react/process/entry";
import { isWindows } from "./platform";
import { showReactFullScan } from "./react/fullscan/entry";
import { requestCleanFocus, showReactClean } from "./react/clean/entry";
import { setGoAISpaceHandler, setGoCleanHandler, setGoProcessHandler, showReactStatus } from "./react/status/entry";
import { setCrashGoClean } from "./react/list/crash-dumps";
import { bumpLang } from "./ui/i18n-react";
import { $, toast, VIEWS, type View } from "./shared";
// Services and types are generated from the Go code by `mygo generate`.
import { isMyGo, locale, onLocaleChange } from "mygo-runtime";
import { Cleaner, LanguageSettings, events } from "./mygo";
import { t, currentLang, type LangPref } from "./i18n";
import { connectLanguage } from "./language";

const navItems = Array.from(document.querySelectorAll<HTMLButtonElement>(".nav-item"));

// ---- 侧栏选中底色（设计 6.1）：切换时滑到新项；AI 入口显隐导致位置变化时直接跟上 ----
const navPills = Array.from(document.querySelectorAll<HTMLElement>(".nav-pill"));
let pillReady = false;
let pillTop = -1;
function placePill(animate: boolean) {
  const active = navItems.find((b) => b.classList.contains("active"));
  const navPill = active?.offsetParent ? active.closest("[data-nav-region]")?.querySelector<HTMLElement>(".nav-pill") : undefined;
  navPills.forEach((pill) => {
    if (pill !== navPill && pill.classList.contains("placed")) pill.classList.remove("placed");
  });
  if (!navPill || !active || active.offsetParent === null) return;
  if (!animate) navPill.style.transition = "none";
  pillTop = active.offsetTop;
  navPill.style.height = `${active.offsetHeight}px`;
  navPill.style.transform = `translateY(${pillTop}px)`;
  navPill.classList.add("placed");
  if (!animate) { void navPill.offsetHeight; navPill.style.transition = ""; }
}
const navEl = document.querySelector<HTMLElement>(".nav");
if (navEl && typeof MutationObserver !== "undefined") {
  new MutationObserver((records) => {
    // Ignore the highlight's own class changes; hidden groups still need a sync.
    if (!records.some((record) => !navPills.includes(record.target as HTMLElement))) return;
    const active = navItems.find((b) => b.classList.contains("active"));
    const regionPill = active?.offsetParent ? active.closest("[data-nav-region]")?.querySelector(".nav-pill") : undefined;
    const placed = navPills.find((pill) => pill.classList.contains("placed"));
    if (active?.offsetTop !== pillTop || placed !== regionPill) placePill(false);
  }).observe(navEl, { subtree: true, attributes: true, attributeFilter: ["class"] });
}
// 文字放大或文案换行会改变导航项高度；按新布局重定位，避免选中底色停在旧位置。
if (typeof ResizeObserver !== "undefined") {
  const observer = new ResizeObserver(() => placePill(false));
  navItems.forEach((item) => observer.observe(item));
  const aiMore = document.querySelector<HTMLElement>(".nav-ai-more-wrap");
  if (aiMore) observer.observe(aiMore);
}
document.querySelector<HTMLElement>(".nav-ai-more-wrap")?.addEventListener("transitionend", () => placePill(false));

// ---- i18n ----

function applyStaticI18n() {
  document.documentElement.lang = currentLang() === "zh" ? "zh-CN" : "en";
  document.querySelectorAll<HTMLElement>("[data-i18n]").forEach((el) => {
    el.textContent = t(el.dataset.i18n as never);
  });
  refreshAIToolsOverflowLabel();
}

/** Re-render the current view so all dynamic text follows the new language. */
function refreshI18n() {
  applyStaticI18n();
  // 各 React 页面经 bumpLang 重渲染。
  bumpLang();
}

const language = connectLanguage(isMyGo() ? {
  locale: locale(),
  setLanguage: preference => LanguageSettings.setLanguage(preference),
  onLocaleChange: listener => onLocaleChange(tag => listener(tag)),
} : undefined, refreshI18n);

// 语言切换由 React 设置页的 <select> 触发，统一走这里：成功/失败 toast 与旧页一致。
async function changeLanguage(pref: LangPref): Promise<void> {
  try {
    await language.change(pref);
    toast(t("settings.languageChanged"));
  } catch {
    toast(t("settings.languageFailed"));
    throw new Error("language change failed");
  }
}
setSettingsLangHandler(changeLanguage);

// ---- 视图切换 ----

function switchView(v: View, tool?: string) {
  if (v === "aitools" && tool) {
    ensureAIToolVisible(tool);
    recordRecentAITool(tool);
  }
  // AI 工具的几个侧栏项共用一个视图，按 data-tool 区分高亮。
  navItems.forEach((b) => {
    const active = b.dataset.view === v && (v !== "aitools" || b.dataset.tool === tool);
    b.classList.toggle("active", active);
    if (active) b.setAttribute("aria-current", "page");
    else b.removeAttribute("aria-current");
  });
  placePill(pillReady); pillReady = true;
  VIEWS.forEach((k) => $(`#view-${k}`).classList.toggle("hidden", k !== v));
  if (v === "status") showReactStatus(true);
  else showReactStatus(false);
  if (v === "clean") showReactClean();
  if (v === "aitools" && tool) {
    const names: Record<string, string> = {
      claude: "Claude Code", codex: "Codex", trae: "TRAE", orca: "Orca", zcode: "ZCode",
      opencode: "OpenCode", agy: "Antigravity CLI",
    };
    showReactAITool(tool, names[tool] ?? tool);
  }
  // 切到别的视图：告诉 AI 工具页它已不在屏幕上，「运行中」停止读取。
  if (v !== "aitools") leaveReactAITools();
  if (v === "aispace") showReactAISpace();
  if (v === "skills") showReactSkills();
  if (v === "fullscan") showReactFullScan();
  showReactProcess(v === "process"); showReactApps(v === "apps");
  if (v === "settings") showReactSettings();
  if (v === "large") showReactLarge();
  if (v === "photos") showReactPhotos();
}
navItems.forEach((b) => b.addEventListener("click", () => switchView(b.dataset.view as View, b.dataset.tool)));

applyStaticI18n();
// AI 工具页是 React 挂载的，无需原生初始化；侧栏显隐由后端 listAITools 决定，启动时已安装即可见。
// 默认落在「系统状态」（HTML 初始高亮已同步），switchView("status") 即开采样。
void initReactAITools().then(initReactSkills);
// 状态页的增长提示和内存提示：先记下要打开的标签和要定位的行，再切过去。
setGoProcessHandler((tab, key) => { openReactProcess(tab, key ?? null); switchView("process"); });
switchView("status");
setGoCleanHandler((focusGroup) => {
  if (focusGroup) requestCleanFocus(focusGroup);
  switchView("clean");
});
setGoAISpaceHandler((focusFilter) => {
  if (focusFilter) requestAISpaceFocus(focusFilter);
  switchView("aispace");
});
setCrashGoClean(() => switchView("clean"));
setProcessHandlers({
  goLeftovers: () => { requestAppsFilter("leftovers"); switchView("apps"); },
  goUninstall: (appPath) => { requestAppsUninstall(appPath); switchView("apps"); },
  goRunning: () => { requestAITab("claude", "running"); switchView("aitools", "claude"); },
});
// 通知 / 菜单栏点进来：打开进程页的磁盘占用标签并定位那一行。
if (window.mygo) events.growthFocus.on((key) => { openReactProcess("disk", key); switchView("process"); });
// 菜单栏面板的链接、Cleanzo 图标菜单的「菜单栏设置…」：切到那一页；进程页按标签打开，key 是要定位的行。
if (window.mygo) events.menuBarGo.on((g) => {
  if (g.page === "process") {
    openReactProcess(g.tab === "mem" || g.tab === "disk" ? g.tab : "cpu", g.key || null);
    switchView("process");
  } else if (g.page === "clean" || g.page === "settings") {
    if (g.page === "settings" && g.tab === "menubar") requestSettingsSection("menubar");
    switchView(g.page);
  } else {
    switchView("status");
  }
});
// 进程页第一版只做 macOS：Windows 上隐藏入口。
if (isWindows()) document.querySelector<HTMLElement>('.nav-item[data-view="process"]')?.classList.add("hidden");
// 版本号以应用自己为准，不写死在页面里
Cleaner.info()
  .then((i) => {
    if (i.version) $("#app-version").textContent = `Cleanzo v${i.version}`;
  })
  .catch(() => {});

void language.initialize()
  .catch(() => toast(t("settings.languageFailed")));

// 只响应 Go 在 smoke 模式下注入的钩子。
if ("__cleanzoSmoke" in window) window.dispatchEvent(new Event("cleanzo:ready"));
