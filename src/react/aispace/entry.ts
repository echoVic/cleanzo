import { mountAISpace } from "./mount";

export type AISpaceFilter = "all" | "models" | "sessions" | "caches";
export interface AISpaceFocus {
  filter: AISpaceFilter;
  nonce: number;
}

let focus: AISpaceFocus = { filter: "all", nonce: 0 };

/** 下次进入 AI 空间页时切到指定筛选并开始扫描（如从状态页跳到 "models"）。 */
export function requestAISpaceFocus(filter: AISpaceFilter) {
  focus = { filter, nonce: focus.nonce + 1 };
}

/** 进入 AI 空间时挂载或更新 focus 参数；复用已有 React root 不丢失页面状态。 */
export function showReactAISpace() {
  const el = document.querySelector<HTMLElement>("#aispace-react-root");
  if (!el) return;
  mountAISpace(el, focus);
}
