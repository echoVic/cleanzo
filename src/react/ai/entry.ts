// React AI 页与原生导航的桥接：main.ts 调这里的函数即可，不直接接触 React。
import { t } from "../../i18n";
import { mountAITool } from "./mount";
import { aiApi } from "./api";

/** 工具页的页内标签：空间、运行中。 */
export type AITab = "space" | "running";

/** 工具页的打开请求：tab 为 null 时开在「空间」；nonce 变了页面才照它开。 */
export interface AITabRequest {
  tab: AITab | null;
  nonce: number;
}

const RECENT_KEY = "cleanzo.aiToolsRecent";
const MAX_PRIMARY_AI_TOOLS = 4;

const containers = new Map<string, HTMLElement>();
/** 每个工具页最近一次显示时的名字和 visit：离开时照这个 visit 重新渲染，页面不当成又进来了一次。 */
const pages = new Map<string, { toolName: string; visit: number }>();
const requests = new Map<string, AITabRequest>();
const noRequest: AITabRequest = { tab: null, nonce: 0 };
/** 屏幕上的工具页；不在 AI 工具视图时为 null。 */
let current: string | null = null;
/** 显示过几次 AI 工具视图：每次显示都给页面一个新的 visit。 */
let visits = 0;

function readRecentAITools(): string[] {
  try {
    const raw = localStorage.getItem(RECENT_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed.filter((x): x is string => typeof x === "string") : [];
  } catch {
    return [];
  }
}

/** 记录最近打开过的 AI 工具顺序（最近优先），供下次启动置前展示。 */
export function recordRecentAITool(toolId: string) {
  if (!toolId) return;
  try {
    const next = [toolId, ...readRecentAITools().filter((x) => x !== toolId)].slice(0, 12);
    localStorage.setItem(RECENT_KEY, JSON.stringify(next));
  } catch { /* ignore */ }
}

/** 纯函数：按最近使用顺序切分首屏常驻（最多 maxPrimary 个）与折叠溢出的 AI 工具 ID。 */
export function partitionAITools(installedIds: readonly string[], recentIds: readonly string[], maxPrimary = MAX_PRIMARY_AI_TOOLS): {
  primary: string[];
  overflow: string[];
} {
  const rank = new Map<string, number>();
  recentIds.forEach((id, i) => { if (!rank.has(id)) rank.set(id, i); });
  const ordered = [...installedIds].sort((a, b) => {
    const ra = rank.get(a);
    const rb = rank.get(b);
    if (ra !== undefined && rb !== undefined) return ra - rb;
    if (ra !== undefined) return -1;
    if (rb !== undefined) return 1;
    return installedIds.indexOf(a) - installedIds.indexOf(b);
  });
  return {
    primary: ordered.slice(0, maxPrimary),
    overflow: ordered.slice(maxPrimary),
  };
}

/** 同步侧栏 AI「更多/收起」按钮文案（界面语言切换或展开态改变时调用）。 */
export function refreshAIToolsOverflowLabel() {
  const toggle = document.querySelector<HTMLButtonElement>(".nav-ai-toggle");
  const wrap = document.querySelector<HTMLElement>(".nav-ai-more-wrap");
  const drawer = document.querySelector<HTMLElement>(".nav-ai-more-in");
  if (!toggle || !wrap || !drawer) return;
  const hiddenCount = drawer.querySelectorAll('.nav-item[data-tool]:not(.hidden)').length;
  toggle.classList.toggle("hidden", hiddenCount === 0);
  if (hiddenCount === 0) return;
  const expanded = wrap.dataset.state === "open";
  toggle.setAttribute("aria-expanded", expanded ? "true" : "false");
  toggle.textContent = expanded ? t("nav.aiLess") : t("nav.aiMore", { n: hiddenCount });
}

/** 若目标 AI 工具当前被折叠在更多区里，自动展开该抽屉以免高亮底色失效。 */
export function ensureAIToolVisible(toolId: string) {
  const wrap = document.querySelector<HTMLElement>(".nav-ai-more-wrap");
  const drawer = document.querySelector<HTMLElement>(".nav-ai-more-in");
  if (!wrap || !drawer) return;
  const target = drawer.querySelector<HTMLElement>(`.nav-item[data-tool="${toolId}"]`);
  if (!target || wrap.dataset.state === "open") return;
  wrap.dataset.state = "open";
  refreshAIToolsOverflowLabel();
}

function wireOverflowToggle() {
  const toggle = document.querySelector<HTMLButtonElement>(".nav-ai-toggle");
  const wrap = document.querySelector<HTMLElement>(".nav-ai-more-wrap");
  if (!toggle || !wrap || toggle.dataset.wired === "1") return;
  toggle.dataset.wired = "1";
  toggle.addEventListener("click", () => {
    wrap.dataset.state = wrap.dataset.state === "open" ? "closed" : "open";
    refreshAIToolsOverflowLabel();
  });
}

function render(toolId: string, active: boolean) {
  const host = containers.get(toolId);
  const page = pages.get(toolId);
  if (host && page) mountAITool(host, toolId, page.toolName, page.visit, active, requests.get(toolId) ?? noRequest);
}

/** 启动时按安装情况显示侧栏「AI 工具」分组和各工具入口；超过 4 个时按最近使用置前并折叠其余项。 */
export async function initReactAITools() {
  let list: { id: string; installed: boolean }[] = [];
  try {
    list = await aiApi.listTools();
  } catch {
    list = [];
  }
  const installedSet = new Set<string>();
  for (const info of list) {
    const btn = document.querySelector<HTMLElement>(`.nav-item[data-tool="${info.id}"]`);
    if (btn) btn.classList.toggle("hidden", !info.installed);
    if (info.installed) installedSet.add(info.id);
  }

  const group = document.querySelector<HTMLElement>(".nav-ai-group");
  const wrap = document.querySelector<HTMLElement>(".nav-ai-more-wrap");
  const drawer = document.querySelector<HTMLElement>(".nav-ai-more-in");
  if (group && wrap && drawer) {
    const buttons = Array.from(document.querySelectorAll<HTMLElement>('.nav-ai-group .nav-item[data-tool]'));
    const byId = new Map(buttons.map((b) => [b.dataset.tool ?? "", b]));
    const installedInOrder = buttons
      .map((b) => b.dataset.tool ?? "")
      .filter((id) => id && installedSet.has(id));
    const { primary, overflow } = partitionAITools(installedInOrder, readRecentAITools());
    for (const id of primary) {
      const btn = byId.get(id);
      if (btn) group.insertBefore(btn, wrap);
    }
    for (const id of overflow) {
      const btn = byId.get(id);
      if (btn) drawer.appendChild(btn);
    }
    wrap.dataset.state = "closed";
    wireOverflowToggle();
    refreshAIToolsOverflowLabel();
  }
}

/** 显示一个工具页；之前显示着的另一个工具页随之按 active=false 重新渲染。 */
export function showReactAITool(toolId: string, toolName: string) {
  let host = containers.get(toolId);
  if (!host) {
    host = document.createElement("div");
    host.className = "cz-react-host";
    document.querySelector("#ai-react-root")?.appendChild(host);
    containers.set(toolId, host);
  }
  for (const [id, el] of containers) el.classList.toggle("hidden", id !== toolId);
  if (current !== null && current !== toolId) render(current, false);
  current = toolId;
  pages.set(toolId, { toolName, visit: ++visits });
  render(toolId, true);
}

/** 下次显示这个工具的页面时开在哪个标签；调用方随后切到这个工具的视图。 */
export function requestAITab(toolId: string, tab: AITab) {
  requests.set(toolId, { tab, nonce: (requests.get(toolId)?.nonce ?? 0) + 1 });
}

/** main.ts 切到 AI 工具之外的视图时调用：告诉正显示的工具页它已不在屏幕上。 */
export function leaveReactAITools() {
  if (current === null) return;
  const id = current;
  current = null;
  render(id, false);
}
