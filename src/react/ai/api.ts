import { Cleaner } from "../../mygo";
import type { AIScanResult, ClaudeTarget } from "../../mygo";
import { callWithSignal } from "../cancellable";

export const aiApi = {
  listTools: () => Cleaner.listAITools(),
  scanTool: (id: string, signal?: AbortSignal): Promise<AIScanResult> => callWithSignal(Cleaner.scanAITool, signal, id),
  clean: (selections: { tool: string; part: string; groups: string[]; seen?: string[] }[]) => Cleaner.cleanAITools(selections),
  reveal: (path: string) => Cleaner.revealInFinder(path),
};

/** Claude Code 页「运行中」标签用到的 Cleaner 调用。 */
export const runningApi = {
  read: (signal?: AbortSignal) => callWithSignal(Cleaner.claudeRunning, signal),
  summary: () => Cleaner.claudeRunSummary(),
  endProcs: (session: string, targets: ClaudeTarget[]) => Cleaner.endClaudeProcesses(session, targets),
  endSession: (target: ClaudeTarget, session: string, status: string) => Cleaner.endClaudeSession(target, session, status),
};
