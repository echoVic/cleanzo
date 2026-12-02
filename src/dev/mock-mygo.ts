import type { CallOptions, Channel, Runtime, Source } from "mygo-runtime";
import type {
  Cleaner, LanguageSettings, ThemeSettings, AppInfo, AppUpdate, AwakeState, BigItem, CleanResult, DirItem,
  DiskStat, JunkItem, JunkCleanEvent, LargeFile, OrphanItem, PhotoCluster, PhotoItem, Settings, CleanRecord,
  MachineInfo, StatusSample, SubItem, SystemInfo, UninstallDetail, GrowthApp, GrowthConfig, GrowthSummary,
  ProcessRow, ProcessSample, TrashReminderConfig,
  Skill, SkillCopy, SkillOrigin, SkillRoot, SkillScanResult, SkillSource, SkillUpdate, MCPConfig,
  AIGroup, AIPart, AIScanResult, AITool, AIToolInfo,
  AIModelEntry, AIModelSource, AIModelSourceInfo, AIModelsResult,
  ClaudeEndResult, ClaudeProc, ClaudeRunning, ClaudeSession, ClaudeTarget,
} from "../mygo";

class MockChannel<V> implements AsyncIterable<V> {
  onmessage: ((value: V) => void) | null;
  onclose: (() => void) | null = null;
  closed = false;
  private queue: V[] = [];
  private waiters: ((r: IteratorResult<V>) => void)[] = [];
  constructor(onmessage?: (value: V) => void) { this.onmessage = onmessage ?? null; }
  /** 后端侧发送；页面已关闭通道时返回 false，流应停止。 */
  send(value: V): boolean {
    if (this.closed) return false;
    if (this.onmessage) { this.onmessage(value); return true; }
    const w = this.waiters.shift();
    if (w) w({ value, done: false }); else this.queue.push(value);
    return true;
  }
  close(): void {
    if (this.closed) return;
    this.closed = true;
    this.waiters.splice(0).forEach((w) => w({ value: undefined as never, done: true }));
    this.onclose?.();
  }
  [Symbol.asyncIterator](): AsyncIterator<V> {
    return {
      next: () => {
        if (this.queue.length) return Promise.resolve({ value: this.queue.shift()!, done: false });
        if (this.closed) return Promise.resolve({ value: undefined as never, done: true });
        return new Promise((r) => this.waiters.push(r));
      },
      return: () => { this.close(); return Promise.resolve({ value: undefined as never, done: true }); },
    };
  }
}

class MockSource<V> implements Source<V> {
  closed = false;
  async send(_value: V): Promise<void> {
    if (this.closed) throw new Error("mygo: source closed");
  }
  close(): void {
    this.closed = true;
  }
}

const GB = 1024 ** 3;
const MB = 1024 ** 2;
const home = (path: string) => path.replace(/^~/, "/Users/demo");
const wait = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms));
const sum = (items: readonly { size: number }[]) => items.reduce((n, it) => n + it.size, 0);

// 事件先检查取消；正常结束和异常都由后端侧关通道，页面关闭则返回 Go 相同的错误。
async function stream<T>(channel: Channel<T>, run: (emit: (value: T, ms?: number) => Promise<void>) => Promise<void>): Promise<void> {
  const ch = channel as MockChannel<T>;
  const emit = async (value: T, ms = 0) => {
    if (ms) await wait(ms);
    if (ch.closed || !ch.send(value)) throw new Error("context canceled");
  };
  try {
    await run(emit);
    if (ch.closed) throw new Error("context canceled");
  } finally {
    ch.close();
  }
}

// 每次加载页面重新开始，所有写操作只改内存中的示例数据。
function createRuntime(): Runtime {
  // ?mock&lang=en renders the mock in English for docs screenshots.
  const mockLocale = new URLSearchParams(location.search).get("lang") === "en" ? "en" : "zh-Hans";
  const now = Math.floor(Date.now() / 1000);
  let settings: Settings = { disabledGroups: [], ignored: [], custom: [], modelFolders: [] };
  let theme = "system";
  // 占用增长：ToDesk（/Library 下的 dumps 在涨）和飞书（LarkShell）
  let growthConfig: GrowthConfig = { enabled: true, openAtLogin: false, dailyGB: 2, weeklyGB: 10, ignored: [] as string[], asked: true };
  let menuBarItems: string[] = ["cpu", "mem"];
  let awakeState: AwakeState = { supported: true, active: false, until: 0 };
  // 废纸篓提醒：和 Go 的默认一样，打开、超过 1 GB 提醒、在刘海处显示。
  let trashReminder: TrashReminderConfig = { enabled: true, thresholdGB: 1, island: true };
  const nowSec = () => Math.floor(Date.now() / 1000);
  const growthApps = (): GrowthApp[] => [
    { key: "app:com.youqu.todesk.mac", name: "ToDesk", kind: "app", orphan: false, appPath: "/Applications/ToDesk.app",
      size: 152 * GB, partial: false, ignored: growthConfig.ignored.includes("app:com.youqu.todesk.mac"),
      day: { bytes: 5.6 * GB, atLeast: false }, week: { bytes: 38 * GB, atLeast: false }, month: { bytes: 140 * GB, atLeast: false },
      spark: Array.from({ length: 30 }, (_, i) => (i < 6 ? -1 : (i - 5) * 5.6 * GB)),
      folders: [
        { path: "/Library/Application Support/ToDesk/dumps", size: 150 * GB, complete: true, denied: false, outside: true, week: { bytes: 38 * GB, atLeast: false } },
        { path: "/Users/mock/Library/Caches/ToDesk", size: 2 * GB, complete: true, denied: false, outside: false, week: null },
      ] },
    { key: "app:com.electron.lark", name: "飞书", kind: "app", orphan: false, appPath: "/Applications/Lark.app",
      size: 27.8 * GB, partial: false, ignored: growthConfig.ignored.includes("app:com.electron.lark"),
      day: { bytes: 0.2 * GB, atLeast: false }, week: { bytes: 1.1 * GB, atLeast: false }, month: null,
      spark: Array.from({ length: 30 }, (_, i) => 26 * GB + i * 0.06 * GB),
      folders: [{ path: "/Users/mock/Library/Application Support/LarkShell", size: 25.1 * GB, complete: true, denied: false, outside: false, week: { bytes: GB, atLeast: false } }] },
  ];
  const growthSummary = (): GrowthSummary => ({
    supported: true, config: growthConfig,
    status: { running: false, lastAt: nowSec() - 3600, nextAt: nowSec() + 82800, fda: true, notifications: "allowed" },
    alerts: [{ key: "app:com.youqu.todesk.mac", name: "ToDesk", window: "day", days: 1, bytes: 5.6 * GB, atLeast: false,
      folder: "/Library/Application Support/ToDesk/dumps", total: 152 * GB, at: nowSec() - 3600 }],
  });
  const info: SystemInfo = {
    version: "0.7.0", chip: "Apple M2 Pro", memory: 32 * GB, cores: 12, osVersion: "26.6.2", bootTime: now - 4 * 86400,
  };
  const machineInfo: MachineInfo = {
    model: "MacBook Pro (16-inch, 2023)", modelId: "Mac14,10", perfCores: 8, effCores: 4, gpuCores: 19,
    displays: [
      { id: 1, name: "Built-in Retina Display", builtin: true, width: 1728, height: 1117, hz: 120 },
      { id: 2, name: "LS27D80xU", builtin: false, width: 1920, height: 1080, hz: 60 },
    ],
    displaySig: "1,2",
    ssd: { model: "APPLE SSD AP0512Z", capacity: 500_277_792_768, smart: true, warning: 0, tempC: 33, spare: 100, used: 26, written: 624.5e12 },
  };
  // ?mock=lowdisk：磁盘只剩十几 GB，用来看首页的磁盘不足提示。
  const lowDisk = new URLSearchParams(location.search).get("mock") === "lowdisk";
  const disk: DiskStat = lowDisk ? { total: 460 * GB, used: 446 * GB, free: 14 * GB } : { total: 460 * GB, used: 369 * GB, free: 91 * GB };
  const gone = new Set<string>();
  const sizes = new Map<string, number>();
  const isGone = (path: string) => [...gone].some((p) => path === p || path.startsWith(p + "/"));
  const freedDisk = (bytes: number) => { disk.used -= bytes; disk.free += bytes; };
  const sizeOf = (path: string) => isGone(path) ? 0 : sizes.get(path) ?? GB;
  const remove = (paths: string[]) => {
    let freed = 0;
    const removed = [...new Set(paths)].filter((p, _, all) => !all.some((parent) => parent !== p && p.startsWith(parent + "/")));
    for (const path of removed) {
      const bytes = sizeOf(path);
      freed += bytes;
      gone.add(path);
      for (const [parent, size] of sizes) {
        if (path.startsWith(parent + "/")) sizes.set(parent, Math.max(0, size - bytes));
      }
    }
    freedDisk(freed);
    return { freed, removed };
  };

  const installers: SubItem[] = [
    { path: home("~/Downloads/Xcode_26.xip"), name: "Xcode_26.xip", detail: "~/Downloads", size: 2.9 * GB, default: true, ageDays: 41 },
    { path: home("~/Downloads/Docker.dmg"), name: "Docker.dmg", detail: "~/Downloads", size: 486 * MB, default: true, ageDays: 12 },
    { path: home("~/Desktop/Cleanzo 0.2.3 arm64.dmg"), name: "Cleanzo 0.2.3 arm64.dmg", detail: "~/Desktop", size: 18 * MB, default: true, ageDays: 0 },
  ];
  // nvm 的默认版本不列出；其余每个版本是一个子项，子项默认勾上，整行不预选。
  const nodeVersions: SubItem[] = [
    { path: home("~/.nvm/versions/node/v18.20.4"), name: "v18.20.4", detail: "2025-03-14", size: 186 * MB, default: true },
    { path: home("~/.nvm/versions/node/v20.11.0"), name: "v20.11.0", detail: "2025-06-02", size: 203 * MB, default: true },
  ];
  // 清掉以后靠什么回来：和后端 rules.go 的分类一致。
  const recoveryOf = (id: string) => (
    ["sys.logs", "sys.temp"].includes(id) ? "leftover"
      : ["sys.apple", "dev.xcode"].includes(id) ? "rebuild"
        : id === "sys.trash" || id.startsWith("review.") || id.startsWith("custom:") ? "gone" : "download");
  const junk = (id: string, group: string, name: string, size: number, path: string, extra: Partial<JunkItem> = {}): JunkItem => ({
    id, group, name, size, files: size > 0 ? 240 : 0, default: true, trash: false,
    running: false, inUse: 0, denied: false, estimate: false, paths: [home(path)], top: [], subs: [], recovery: recoveryOf(id), ...extra,
  });
  const junkItems: JunkItem[] = [
    junk("sys.logs", "system", "用户日志", 1.3 * GB, "~/Library/Logs", { top: [
      { name: "DiagnosticReports", path: home("~/Library/Logs/DiagnosticReports"), size: 486 * MB },
      { name: "JetBrains", path: home("~/Library/Logs/JetBrains"), size: 312 * MB },
      { name: "com.apple.xpc.launchd", path: home("~/Library/Logs/com.apple.xpc.launchd"), size: 205 * MB },
    ] }),
    junk("sys.temp", "system", "临时文件", 860 * MB, "/private/var/folders/demo/T/TemporaryItems"),
    junk("sys.apple", "system", "系统服务缓存", 2.4 * GB, "~/Library/Caches/com.apple.Music"),
    junk("sys.trash", "system", "废纸篓", 1.8 * GB, "~/.Trash", { default: false }),
    junk("app:com.microsoft.vscode", "apps", "Visual Studio Code", 740 * MB, "~/Library/Application Support/Code/Cache"),
    junk("app:com.tencent.xinwechat", "apps", "微信", 1.9 * GB, "~/Library/Containers/com.tencent.xinWeChat/Data/Library/Caches"),
    junk("app:com.bytedance.lark", "apps", "飞书", 3.1 * GB, "~/Library/Caches/com.bytedance.lark"),
    junk("app:com.netease.163music", "apps", "网易云音乐", 2.6 * GB, "~/Library/Caches/com.netease.163music", { default: false }),
    // 飞书正在运行：行留着、不能选，提示先退出它。
    junk("app.lark", "apps", "飞书日志与缓存", 640 * MB, "~/Library/Application Support/LarkShell/sdk_storage/log", { default: false, running: true }),
    junk("browser.chrome", "browsers", "Chrome 缓存", 1.1 * GB, "~/Library/Caches/Google/Chrome"),
    junk("browser.safari", "browsers", "Safari 缓存", 420 * MB, "~/Library/Caches/com.apple.Safari"),
    junk("browser.firefox", "browsers", "Firefox / Zen 缓存", 0, "~/Library/Caches/Firefox"),
    junk("dev.npm", "dev", "npm 缓存", 2.9 * GB, "~/.npm/_cacache"),
    junk("dev.xcode", "dev", "Xcode 构建缓存", 7.4 * GB, "~/Library/Developer/Xcode/DerivedData"),
    junk("dev.playwright", "dev", "Playwright 浏览器", 1.6 * GB, "~/Library/Caches/ms-playwright", { default: false }),
    // pnpm 装着但跑不起来（corepack 载入不了它）：行留着、不能选。真实输出以堆栈和
    // 「Node.js v22.23.1」结尾，展开看到的是其中点名错误的那一行。
    junk("dev.pnpm-store", "dev", "pnpm 存储", 0, "", { paths: [], problem: "tool-failed", problemDetail: "Error: Cannot find module '/Users/demo/.cache/node/corepack/v1/pnpm/12.0.0/bin/pnpm.cjs'" }),
    junk("project:" + home("~/Documents/Projects/old-site"), "projects", "old-site", 1.2 * GB, "~/Documents/Projects/old-site/node_modules", {
      default: false, trash: true, idleDays: 37,
      paths: [home("~/Documents/Projects/old-site/node_modules"), home("~/Documents/Projects/old-site/.next")],
    }),
    junk("review.installers", "review", "安装包", sum(installers), "~/Downloads", { files: 3, default: false, trash: true, subs: installers }),
    junk("review.node-versions", "review", "旧的 Node 版本", sum(nodeVersions), "~/.nvm/versions/node", {
      default: false, trash: true, paths: nodeVersions.map((s) => s.path), subs: nodeVersions,
    }),
  ];
  // 清理记录（旧的在前）：几天前清过的行，扫描后会写「N 天前清过」。
  const cleanup = (daysAgo: number, source: string, rows: CleanRecord["rows"]): CleanRecord => ({
    at: Math.floor(Date.now() / 1000) - daysAgo * 86400, source, rows,
    freed: rows.reduce((n, r) => n + r.freed, 0), trashed: rows.reduce((n, r) => n + r.trashed, 0),
  });
  const cleanups: CleanRecord[] = [
    cleanup(20, "clean", [{ id: "dev.xcode", freed: 9.8 * GB, trashed: 0 }, { id: "review.installers", freed: 0, trashed: 1.1 * GB }]),
    cleanup(12, "trash-reminder", [{ id: "sys.trash", freed: 6.2 * GB, trashed: 0 }]),
    cleanup(3, "clean", [
      { id: "dev.npm", freed: 3.1 * GB, trashed: 0 }, { id: "browser.chrome", freed: 2.4 * GB, trashed: 0 },
      { id: "app:com.bytedance.lark", name: "飞书", freed: 2.8 * GB, trashed: 0 }, { id: "sys.logs", freed: 400 * MB, trashed: 0 },
    ]),
  ];
  // 清理流：垃圾清理页和首页磁盘不足提示共用，结束时记进清理记录。
  const cleanJunkMock = (selections: { id: string; paths?: string[] }[], ch: Channel<JunkCleanEvent>, source: string) => stream(ch, async (emit) => {
    let bytes = 0;
    const rows: CleanRecord["rows"] = [];
    for (const [i, sel] of selections.entries()) {
      const item = junkItems.find((it) => it.id === sel.id);
      if (!item) throw new Error(`mock: unknown junk id ${sel.id}`);
      const subs = item.subs.filter((sub) => sel.paths?.includes(sub.path));
      const size = item.subs.length ? sum(subs) : item.size;
      await emit({ kind: "start", id: sel.id });
      for (let j = 0; j < 2; j++) await emit({ kind: "checking", id: sel.id, path: subs[j]?.path ?? item.paths[0] }, 90);
      await emit({ kind: "removed", id: sel.id, bytes: bytes + size, path: item.paths[0] }, 70 + (i % 3) * 100);
      bytes += size;
      const result: CleanResult = { name: item.name, freed: item.trash ? 0 : size, trashed: item.trash ? size : 0, files: subs.length || item.files, inUse: 0, failed: [] };
      item.size = Math.max(0, item.size - size);
      item.subs = item.subs.filter((sub) => !sel.paths?.includes(sub.path));
      freedDisk(size);
      rows.push({ id: sel.id, name: /^(app|custom|project):/.test(sel.id) ? item.name : undefined, freed: result.freed, trashed: result.trashed });
      await emit({ kind: "done", id: sel.id, bytes, result });
    }
    if (rows.length) cleanups.push(cleanup(0, source, rows));
  });
  const big = (path: string, size: number, trashable = true): BigItem => ({ path: home(path), size, trashable });
  const bigItems: BigItem[] = [
    big("~/Downloads", 22.4 * GB), big("~/Library/Caches", 6.4 * GB), big("~/Movies", 37.9 * GB),
    big("~/.cache", 9.6 * GB), big("~/Library/Containers", 31.2 * GB), big("~/Library/Developer/Xcode", 48.6 * GB),
    big("/Applications", 19.8 * GB, false), big("~/Library/Application Support", 17.5 * GB), big("~/Documents/Projects", 8.1 * GB),
  ];
  const largeFiles: LargeFile[] = [
    big("~/Downloads/Xcode_26.xip", 7.9 * GB),
    big("~/Library/Containers/com.docker.docker/Data/vms/0/data/Docker.raw", 6.2 * GB, false),
    big("~/Movies/2025 东京 4K 母版.mov", 8.4 * GB), big("~/Downloads/ubuntu-24.04-desktop-arm64.iso", 5.7 * GB),
    big("~/Documents/备份/iPhone-2024.zip", 4.3 * GB), big("~/Movies/屏幕录制 2026-04-18.mov", 2.2 * GB),
    big("~/Downloads/Figma-Agent.dmg", 620 * MB), big("~/Desktop/发布会素材.zip", 1.4 * GB),
    big("~/Library/Application Support/Steam/steamapps/common/Hades/Content.pak", 3.6 * GB),
  ];
  const xcodePath = home("~/Library/Developer/Xcode");
  const xcodeChildren: DirItem[] = [
    { name: "DerivedData", path: xcodePath + "/DerivedData", size: 21.3 * GB, isDir: true, trashable: true },
    { name: "iOS DeviceSupport", path: xcodePath + "/iOS DeviceSupport", size: -1, isDir: true, trashable: true },
    { name: "Archives", path: xcodePath + "/Archives", size: -1, isDir: true, trashable: true },
    { name: "Products", path: xcodePath + "/Products", size: 2.6 * GB, isDir: true, trashable: true },
  ];
  const orphans: OrphanItem[] = [
    { ...big("~/Library/Application Support/Sketch", 1.2 * GB), kind: "support", isDir: true },
    { ...big("~/Library/Containers/com.evernote.Evernote", 640 * MB), kind: "container", isDir: true },
    { ...big("~/Library/Caches/com.spotify.client", 96 * MB), kind: "cache", isDir: true },
  ];
  const app = (name: string, bundleId: string, size: number, version: string, days: number, running = false, file = name): AppInfo => ({
    id: `/Applications/${file}.app`, publisher: "", name, path: `/Applications/${file}.app`, bundleId, size, version,
    lastOpened: days < 0 ? 0 : now - days * 86400, running,
  });
  const apps: AppInfo[] = [
    app("ToDesk", "com.youqu.todesk.mac", 180 * MB, "4.8", 1),
    app("Xcode", "com.apple.dt.Xcode", 12.4 * GB, "26.0", 3),
    app("Docker", "com.docker.docker", 2.1 * GB, "4.43.1", 48),
    app("Visual Studio Code", "com.microsoft.VSCode", 640 * MB, "1.105", 1),
    app("Blender", "org.blenderfoundation.blender", 1.6 * GB, "4.5", 120),
    app("IINA", "com.colliderli.iina", 180 * MB, "1.4", 9),
    app("飞书", "com.bytedance.lark", 1.2 * GB, "7.52", 0, true, "Lark"),
    app("微信", "com.tencent.xinWeChat", 980 * MB, "4.1", 0, true, "WeChat"),
    app("OBS Studio", "com.obsproject.obs-studio", 720 * MB, "31.1", -1, false, "OBS"),
  ];
  // 应用页：每个来源一个、每种状态一个；Xcode 走 brew 且会失败（看「复制命令」），Docker 升级成功。
  const appUpdates: Record<string, Omit<AppUpdate, "id">> = {
    "/Applications/Docker.app": { source: "brew", current: "4.43.1", latest: "4.44.0", state: "update", reason: "", notesUrl: "", action: "brew" },
    "/Applications/Xcode.app": { source: "brew", current: "26.0", latest: "26.1", state: "update", reason: "", notesUrl: "", action: "brew" },
    "/Applications/IINA.app": { source: "sparkle", current: "1.4", latest: "1.4.1", state: "update", reason: "", notesUrl: "https://iina.io/release-note/", action: "open-app" },
    "/Applications/WeChat.app": { source: "mas", current: "4.1", latest: "4.2.0", state: "update", reason: "", notesUrl: "https://apps.apple.com/cn/app/id836500024", action: "open-store" },
    "/Applications/Visual Studio Code.app": { source: "electron", current: "1.105", latest: "1.105", state: "current", reason: "", notesUrl: "", action: "" },
    "/Applications/Lark.app": { source: "electron", current: "7.52", latest: "", state: "unknown", reason: "bad-url", notesUrl: "", action: "" },
    "/Applications/ToDesk.app": { source: "sparkle", current: "4.8", latest: "", state: "error", reason: "network", notesUrl: "", action: "" },
    "/Applications/Blender.app": { source: "", current: "4.5", latest: "", state: "unknown", reason: "no-source", notesUrl: "", action: "" },
    "/Applications/OBS.app": { source: "brew", current: "31.1", latest: "31.1", state: "current", reason: "", notesUrl: "", action: "" },
  };
  const quitted = new Set<string>();
  // 进程页：数字每次抖一点；ToDesk 的 bundle ID 对上 growthSummary 里的提醒，挂「磁盘一天」小标签；系统进程是估算值。
  const jitter = (v: number) => Math.max(0, v * (0.85 + Math.random() * 0.3));
  const procRow = (p: Partial<ProcessRow> & Pick<ProcessRow, "key" | "name">): ProcessRow => {
    const r: ProcessRow = { kind: "app", path: "", bundleId: "", cpu: 0, memory: 0, procs: 1, estimated: false, quit: false, children: [], ...p };
    return r.children.length ? r : { ...r, children: [{ name: r.name, count: r.procs, cpu: r.cpu, memory: r.memory, estimated: r.estimated }] };
  };
  const processSample = (): ProcessSample => ({
    cpu: jitter(62), pressure: 2, own: 454, others: 285,
    rows: [
      procRow({
        key: "app:/applications/google chrome.app", name: "Google Chrome", path: "/Applications/Google Chrome.app", bundleId: "com.google.chrome",
        cpu: jitter(53.8), memory: 31.5 * GB, procs: 88, quit: true, children: [
          { name: "Google Chrome", count: 1, cpu: jitter(4), memory: 0.9 * GB, estimated: false },
          { name: "Google Chrome Helper", count: 25, cpu: jitter(5.5), memory: 5.3 * GB, estimated: false },
          { name: "Google Chrome Helper (GPU)", count: 1, cpu: jitter(6.1), memory: 1.2 * GB, estimated: false },
          { name: "Google Chrome Helper (Renderer)", count: 61, cpu: jitter(38.2), memory: 24.1 * GB, estimated: false },
        ],
      }),
      procRow({ key: "app:/applications/doubaowork.app", name: "DoubaoWork", path: "/Applications/DoubaoWork.app", cpu: jitter(40.9), memory: 6.96 * GB, procs: 38, quit: true }),
      procRow({ key: "sys:WindowServer", name: "WindowServer", kind: "system", cpu: jitter(40.2), memory: 135 * MB, estimated: true }),
      procRow({ key: "app:/applications/todesk.app", name: "ToDesk", path: "/Applications/ToDesk.app", bundleId: "com.youqu.todesk.mac", cpu: jitter(3.1), memory: 180 * MB, procs: 4, quit: true }),
      procRow({ key: "cli:claude", name: "claude", kind: "cli", cpu: jitter(4.3), memory: 1.4 * GB, procs: 7 }),
      procRow({ key: "cli:node", name: "node", kind: "cli", cpu: jitter(12.6), memory: 2.9 * GB, procs: 8 }),
      procRow({ key: "sys:mdworker_shared", name: "mdworker_shared", kind: "system", cpu: jitter(1.2), memory: 60 * MB, procs: 6 }),
    ].filter((r) => !quitted.has(r.path)),
  });
  let sampleIndex = 0;
  const sample = (): StatusSample => {
    const n = sampleIndex++;
    const drift = (offset: number) => n === 0 ? 0 : Math.sin(n * 0.8 + offset);
    const app = (19.4 + drift(0) * 0.3) * GB;
    const wired = (3.1 + drift(1) * 0.3) * GB;
    const compressed = (4.7 + drift(2) * 0.3) * GB;
    return {
      memory: { total: 32 * GB, used: app + wired + compressed, app, wired, compressed, cached: 3.6 * GB, pressure: 2, swapUsed: 6.2 * GB, swapTotal: 8 * GB },
      cpu: { usage: 39 + Math.sin(n * 0.7) * 31, load1: 2.8 + drift(1), load5: 2.4, load15: 2.1 },
      disk: { ...disk }, battery: { percent: 100, charging: false, full: true, plugged: true, cycles: 170, maxCapacity: 83, condition: "Normal", temperature: 30.6, adapterWatts: 90 },
      apps: [],
      procs: 0,
      machine: {
        thermal: 0, chipTemp: 48 + drift(4) * 4, fanCount: 2, fans: [1333, 1464], power: 36 + drift(5) * 6,
        perfCpu: 31 + drift(6) * 20, effCpu: 58 + drift(7) * 20, gpu: 8 + Math.abs(drift(8)) * 20, gpuMemory: 1.1 * GB,
        diskRead: 10.3e6 * (1 + drift(9)), diskWrite: 9.6e6 * (1 + drift(10)), diskTemp: 36,
        netDown: 120_000 * (1 + drift(11)), netUp: 110_000 * (1 + drift(12)), netKind: "wifi", displaySig: "1,2",
      },
    };
  };

  // 缩略图和大图共用构图，只改变 SVG 像素尺寸；不请求外部图片。
  const svg = (cluster: number, variant: number, width: number, height: number): string => {
    const hue = [24, 210, 270, 100][cluster - 1] ?? 24;
    const shift = variant * 7;
    return "data:image/svg+xml;charset=utf-8," + encodeURIComponent(`<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}" viewBox="0 0 300 225"><defs><linearGradient id="sky" x2="0.4" y2="1"><stop stop-color="hsl(${hue + shift},65%,72%)"/><stop offset="1" stop-color="hsl(${hue + 45},60%,30%)"/></linearGradient><linearGradient id="land" x2="1" y2="1"><stop stop-color="hsl(${hue + 90},35%,42%)"/><stop offset="1" stop-color="hsl(${hue + 120},50%,15%)"/></linearGradient></defs><rect width="300" height="225" fill="url(#sky)"/><circle cx="${210 + shift}" cy="${65 + variant * 3}" r="28" fill="#ffe8ac"/><path d="M0 160L80 ${95 + shift}L160 160L230 115L300 170V225H0Z" fill="url(#land)"/></svg>`);
  };
  const photos: PhotoCluster[] = [
    { id: 1, kind: "exact", names: ["IMG_4821.HEIC", "IMG_4821.HEIC", "IMG_4821 (1).HEIC"], dirs: ["~/Pictures/导出", "~/Downloads", "~/Desktop"], sizes: [3.1, 3.1, 3.1] },
    { id: 2, kind: "similar", names: ["IMG_5102.HEIC", "IMG_5103.HEIC", "IMG_5104.HEIC", "IMG_5105.HEIC"], dirs: ["~/Pictures/雪山"], sizes: [4.4, 4.2, 4.3, 4.1] },
    { id: 3, kind: "similar", names: ["截屏 2026-10-12 10.24.31.png", "截屏 2026-10-12 10.24.40.png", "截屏 2026-10-12 10.25.02.png"], dirs: ["~/Desktop"], sizes: [1.9, 1.9, 2] },
    { id: 4, kind: "exact", names: ["DSC_0918.JPG", "DSC_0918 拷贝.JPG"], dirs: ["~/Pictures/郊外"], sizes: [11.8, 11.8] },
  ].map((cl) => {
    const items: PhotoItem[] = cl.names.map((name, i) => ({
      path: home(`${cl.dirs[i] ?? cl.dirs[0]}/${name}`), size: cl.sizes[i]! * MB,
      width: 4032, height: 3024, thumb: svg(cl.id, cl.kind === "exact" ? 0 : i, 300, 225), keep: i === 0,
    }));
    return { id: cl.id, kind: cl.kind, items, totalSize: sum(items), waste: sum(items.slice(1)) };
  });
  for (const it of [...bigItems, ...installers, ...largeFiles, ...orphans, ...apps, ...photos.flatMap((cl) => cl.items)]) sizes.set(it.path, it.size);
  for (const it of xcodeChildren) sizes.set(it.path, it.size >= 0 ? it.size : it.name === "Archives" ? 8.2 * GB : 14.9 * GB);

  // ── 技能页：常用、久未用、可合并重复、失效/缺文件、有更新、无记录，各状态都给到 ──
  const DAY = 86400;
  const skillPath = (tool: string, name: string) =>
    home(`~/${tool === "agents" ? ".agents" : tool === "claude" ? ".claude" : ".codex"}/skills/${name}`);
  const mkCopy = (name: string, c: Partial<SkillCopy> & Pick<SkillCopy, "tool" | "kind" | "size">): SkillCopy => {
    const path = c.path ?? skillPath(c.tool, name);
    const real = c.kind === "broken" ? "" : c.real ?? (c.kind === "link" ? (c.target ?? "") : path);
    return {
      path, tool: c.tool, kind: c.kind, size: c.size, real,
      target: c.target ?? "", hash: c.hash ?? "", modified: c.modified ?? 0,
      linkedBy: c.linkedBy ?? [], removable: c.removable ?? true,
    };
  };
  const mkSkill = (s: Partial<Skill> & Pick<Skill, "name" | "description" | "copies">): Skill => ({
    installed: now - 200 * DAY, uses: [], size: 0, last: 0, count: 0,
    observed: true, since: 0, idle: false, issues: [], ...s,
  });
  const skills: Skill[] = [
    mkSkill({
      name: "commit-writer", description: "按仓库规范生成提交信息",
      copies: [
        mkCopy("commit-writer", { tool: "agents", kind: "dir", size: 1.4 * MB, hash: "cw-v2", modified: now - 30 * DAY, linkedBy: [skillPath("claude", "commit-writer")] }),
        mkCopy("commit-writer", { tool: "claude", kind: "link", size: 0, target: skillPath("agents", "commit-writer") }),
      ],
      size: 1.4 * MB,
      uses: [{ tool: "agents", count: 21, last: now - 2 * DAY }, { tool: "claude", count: 6, last: now - 5 * DAY }],
      count: 27, last: now - 2 * DAY, observed: true, since: now - 120 * DAY,
    }),
    mkSkill({
      name: "pr-reviewer", description: "审查 diff 并给出可执行的修改意见",
      copies: [mkCopy("pr-reviewer", { tool: "agents", kind: "dir", size: 2.8 * MB, hash: "pr-v1", modified: now - 4 * DAY })],
      size: 2.8 * MB,
      uses: [{ tool: "agents", count: 9, last: now - 15 * DAY }],
      count: 9, last: now - 15 * DAY, observed: true, since: now - 160 * DAY,
    }),
    mkSkill({
      name: "db-migrate", description: "生成并核对数据库迁移脚本",
      copies: [mkCopy("db-migrate", { tool: "claude", kind: "dir", size: 0.9 * MB, hash: "db-v1", modified: now - 170 * DAY })],
      size: 0.9 * MB,
      observed: true, since: now - 180 * DAY, count: 0, idle: true,
    }),
    mkSkill({
      name: "api-scaffold", description: "按 OpenAPI 描述生成接口骨架",
      copies: [
        mkCopy("api-scaffold", { tool: "agents", kind: "dir", size: 1.1 * MB, hash: "as-v3" }),
        mkCopy("api-scaffold", { tool: "codex", kind: "dir", size: 1.1 * MB, hash: "as-v3" }),
      ],
      size: 2.2 * MB,
      uses: [{ tool: "agents", count: 4, last: now - 44 * DAY }],
      count: 4, last: now - 44 * DAY, observed: true, since: now - 90 * DAY,
    }),
    mkSkill({
      name: "deploy-helper", description: "整理发布步骤和回滚命令",
      copies: [
        mkCopy("deploy-helper", { tool: "agents", kind: "dir", size: 2.2 * MB, hash: "dh-a" }),
        mkCopy("deploy-helper", { tool: "claude", kind: "dir", size: 2.6 * MB, hash: "dh-b" }),
      ],
      size: 4.8 * MB,
      uses: [{ tool: "claude", count: 2, last: now - 80 * DAY }],
      count: 2, last: now - 80 * DAY, observed: true, since: now - 150 * DAY, issues: ["duplicate", "diverged"],
    }),
    mkSkill({
      name: "broken-sync", description: "同步会话到归档盘",
      copies: [mkCopy("broken-sync", { tool: "claude", kind: "broken", size: 0, target: "/Volumes/Archive/skills/broken-sync" })],
      size: 0, observed: false, count: 0, issues: ["broken"],
    }),
    mkSkill({
      name: "draft-notes", description: "会议纪要草稿",
      copies: [mkCopy("draft-notes", { tool: "agents", kind: "invalid", size: 0.3 * MB })],
      size: 0.3 * MB, observed: false, count: 0, issues: ["invalid"],
    }),
  ];
  for (const s of skills) for (const c of s.copies) sizes.set(c.real || c.path, c.kind === "dir" || c.kind === "invalid" ? c.size : 0);
  const skillCopies = new Map<string, SkillCopy>();
  for (const s of skills) for (const c of s.copies) skillCopies.set(c.path, c);
  const skillRoots: SkillRoot[] = [
    { tool: "agents", name: "~/.agents", path: home("~/.agents/skills"), count: 5 },
    { tool: "claude", name: "Claude Code", path: home("~/.claude/skills"), count: 4 },
    { tool: "codex", name: "Codex", path: home("~/.codex/skills"), count: 1 },
    { tool: "agy", name: "Antigravity CLI", path: home("~/.gemini/antigravity-cli/skills"), count: 0 },
    { tool: "zcode", name: "ZCode", path: home("~/.zcode/skills"), count: 0 },
    { tool: "trae", name: "TRAE", path: home("~/.trae/skills"), count: 0 },
  ];
  let mockMCPRevision = 1;
  const mockMCPConfigs: MCPConfig[] = [
    { tool: "codex", path: home("~/.codex/config.toml"), revision: "1", exists: true, readOnly: false, canToggle: true, hasBackup: false, error: "",
      servers: [{ name: "docs", transport: "http", endpoint: "https://example.com", enabled: true, issue: "", alsoIn: ["claude"] }] },
    { tool: "claude", path: home("~/.claude.json"), revision: "1", exists: true, readOnly: false, canToggle: false, hasBackup: false, error: "",
      servers: [{ name: "docs", transport: "http", endpoint: "https://example.com", enabled: true, issue: "", alsoIn: ["codex"] }] },
    { tool: "agy", path: home("~/.gemini/antigravity-cli/mcp_config.json"), revision: "1", exists: true, readOnly: false, canToggle: false, hasBackup: false, error: "",
      servers: [{ name: "cleanzo", transport: "stdio", endpoint: "cleanzo", enabled: true, issue: "", alsoIn: [] }] },
    { tool: "zcode", path: home("~/.zcode/cli/config.json"), revision: "1", exists: true, readOnly: false, canToggle: true, hasBackup: false, error: "",
      servers: [] },
  ];
  const mockMCPBackups = new Map<string, MCPConfig["servers"]>();

  const skillSources: SkillSource[] = [
    { tool: "agents", name: "~/.agents", status: "ok", since: now - 120 * DAY, records: 132 },
    { tool: "claude", name: "Claude Code", status: "ok", since: now - 180 * DAY, records: 84 },
    { tool: "codex", name: "Codex", status: "none", since: 0, records: 0 },
  ];
  const scanSkills = (): SkillScanResult => ({
    roots: skillRoots, skills: structuredClone(skills), sources: skillSources, scannedAt: nowSec(),
  });
  const origin = (o: Partial<SkillOrigin> & Pick<SkillOrigin, "kind">): SkillOrigin =>
    ({ repo: "", ref: "", path: "", remote: "", tree: "", ...o });
  const skillOrigins = (): SkillUpdate[] => [
    { path: skillPath("agents", "pr-reviewer"), name: "pr-reviewer",
      origin: origin({ kind: "git", repo: "acme/skill-pr-reviewer", remote: "git@github.com:acme/skill-pr-reviewer.git", tree: "t-pr-base" }),
      local: "t-pr-local", remote: "", status: "unknown", modified: true, error: "", checkedAt: 0 },
    { path: skillPath("agents", "commit-writer"), name: "commit-writer",
      origin: origin({ kind: "skills-cli", repo: "cleanzo/skills", tree: "t-cw-base" }),
      local: "t-cw", remote: "", status: "unknown", modified: false, error: "", checkedAt: 0 },
    { path: skillPath("agents", "api-scaffold"), name: "api-scaffold",
      origin: origin({ kind: "git", repo: "old/api-scaffold", remote: "git@github.com:old/api-scaffold.git", tree: "t-as-base" }),
      local: "t-as", remote: "", status: "unknown", modified: false, error: "", checkedAt: 0 },
  ];
  const skillCheckUpdates = (): SkillUpdate[] => [
    { ...skillOrigins()[0]!, status: "update", remote: "t-pr-new", checkedAt: nowSec() },
    { ...skillOrigins()[1]!, status: "current", remote: "t-cw", checkedAt: nowSec() },
    { ...skillOrigins()[2]!, status: "missing", remote: "", checkedAt: nowSec() },
  ];

  // ── AI 工具：Claude Code 未运行，部件覆盖安全/可选/敏感/受保护；Codex 正在运行演示「先退出」 ──
  const mkGroup = (g: Partial<AIGroup> & Pick<AIGroup, "key" | "label" | "size" | "count"> & { ageDays: number }): AIGroup => {
    const { ageDays, ...rest } = g;
    return { recent: 0, gone: false, path: g.key, ...rest, last: now - ageDays * DAY };
  };
  const mkPart = (p: Partial<AIPart> & Pick<AIPart, "id" | "path" | "level" | "size">): AIPart => ({
    name: "", files: 0, last: now - 10 * DAY, groups: [], top: [], more: 0, keep: "", runSafe: false, running: false, ...p,
  });
  // Agent worktree 的一组：key 和 path 是它的文件夹，名字是文件夹名；认不出的不知道仓库和分支。
  const mkWorktree = (path: string, w: { repo: string; branch: string; state: string; size: number; ageDays: number; changes?: number }): AIGroup => {
    const { repo, branch, ...rest } = w;
    return mkGroup({ key: home(path), label: path.slice(path.lastIndexOf("/") + 1), path: home(path), count: 1, ...rest, ...(repo ? { repo: home(repo) } : {}), ...(branch ? { branch } : {}) });
  };
  // 工具的 Agent worktree 那一项：一个 worktree 一组，大的在前；Claude Code 的分散在各个仓库里，没有自己的文件夹，边跑边清。
  const mkWorktreePart = (tool: "claude" | "codex", groups: AIGroup[]): AIPart => mkPart({
    id: `${tool}.worktrees`, path: tool === "codex" ? home("~/.codex/worktrees") : "", level: "sensitive", worktrees: true, runSafe: tool === "claude",
    size: sum(groups), files: groups.length, last: Math.max(...groups.map((g) => g.last)), groups: [...groups].sort((a, b) => b.size - a.size),
  });
  // 每种状态各一个。移走 web-shop 的 search-filters 时演示 git 没能清掉记录；hero-copy 里有「运行中」那个占着 8000 端口的命令。
  const wtGitFails = "~/Documents/Projects/web-shop/.claude/worktrees/search-filters";
  const claudeWorktrees = [
    mkWorktree(wtGitFails, { repo: "~/Documents/Projects/web-shop", branch: "feat/search-filters", state: "clean", size: 640 * MB, ageDays: 12 }),
    mkWorktree("~/Documents/Projects/landing-page/.claude/worktrees/pricing-table", { repo: "~/Documents/Projects/landing-page", branch: "feat/pricing-table", state: "dirty", changes: 7, size: 410 * MB, ageDays: 5 }),
    mkWorktree("~/Documents/Projects/landing-page/.claude/worktrees/hero-copy", { repo: "~/Documents/Projects/landing-page", branch: "copy/hero", state: "in-use", size: 380 * MB, ageDays: 0 }),
    mkWorktree("~/Documents/Projects/api-gateway/.claude/worktrees/rate-limit", { repo: "~/Documents/Projects/api-gateway", branch: "feat/rate-limit", state: "holds-worktrees", size: 520 * MB, ageDays: 9 }),
    mkWorktree("~/Documents/Projects/mobile-app/.claude/worktrees/push-setup", { repo: "~/Documents/Projects/mobile-app", branch: "feat/push-setup", state: "submodules", size: 1.1 * GB, ageDays: 21 }),
    mkWorktree("~/Documents/Projects/web-shop/.claude/worktrees/router-upgrade", { repo: "~/Documents/Projects/web-shop", branch: "chore/router-upgrade", state: "mid-operation", size: 590 * MB, ageDays: 3 }),
    mkWorktree("~/Documents/Projects/api-gateway/.claude/worktrees/grpc-spike", { repo: "~/Documents/Projects/api-gateway", branch: "", state: "unbranched-commits", size: 260 * MB, ageDays: 40 }),
    mkWorktree("~/Desktop/试验项目/.claude/worktrees/新首页", { repo: "~/Desktop/试验项目", branch: "试验/首页", state: "git-unavailable", size: 96 * MB, ageDays: 18 }),
    mkWorktree("~/Documents/Projects/mobile-app/.claude/worktrees/dark-mode", { repo: "~/Documents/Projects/mobile-app", branch: "feat/dark-mode", state: "index-only", size: 700 * MB, ageDays: 2 }),
    mkWorktree("~/Documents/Projects/web-shop/.claude/worktrees/old-notes", { repo: "", branch: "", state: "unrecognized", size: 12 * MB, ageDays: 90 }),
  ];
  // Codex 的在 ~/.codex/worktrees/<id>/<仓库名>；Codex 在运行，这一项整个显示「先退出」。
  const codexWorktrees = [
    mkWorktree("~/.codex/worktrees/1a2b/web-shop", { repo: "~/Documents/Projects/web-shop", branch: "codex/cart-badge", state: "clean", size: 610 * MB, ageDays: 6 }),
    mkWorktree("~/.codex/worktrees/3c4d/landing-page", { repo: "~/Documents/Projects/landing-page", branch: "codex/footer-links", state: "dirty", changes: 4, size: 350 * MB, ageDays: 2 }),
    mkWorktree("~/.codex/worktrees/5e6f/api-gateway", { repo: "~/Documents/Projects/api-gateway", branch: "codex/retry-budget", state: "in-use", size: 300 * MB, ageDays: 0 }),
    mkWorktree("~/.codex/worktrees/7a8b/mobile-app", { repo: "~/Documents/Projects/mobile-app", branch: "codex/onboarding", state: "holds-worktrees", size: 880 * MB, ageDays: 8 }),
    mkWorktree("~/.codex/worktrees/9c0d/firmware", { repo: "/Volumes/Work/firmware", branch: "codex/boot-log", state: "repository-outside-home", size: 300 * MB, ageDays: 6 }),
    mkWorktree("~/.codex/worktrees/9c0d/mobile-app", { repo: "~/Documents/Projects/mobile-app", branch: "codex/widgets", state: "submodules", size: 920 * MB, ageDays: 15 }),
    mkWorktree("~/.codex/worktrees/b1c2/web-shop", { repo: "~/Documents/Projects/web-shop", branch: "codex/checkout-copy", state: "mid-operation", size: 600 * MB, ageDays: 4 }),
    mkWorktree("~/.codex/worktrees/d3e4/api-gateway", { repo: "~/Documents/Projects/api-gateway", branch: "", state: "unbranched-commits", size: 280 * MB, ageDays: 33 }),
    mkWorktree("~/.codex/worktrees/f5a6/试验项目", { repo: "~/Desktop/试验项目", branch: "codex/草稿", state: "git-unavailable", size: 90 * MB, ageDays: 11 }),
    mkWorktree("~/.codex/worktrees/0b1c/landing-page", { repo: "~/Documents/Projects/landing-page", branch: "codex/form-validation", state: "index-only", size: 330 * MB, ageDays: 1 }),
    mkWorktree("~/.codex/worktrees/2d3e/scratch", { repo: "", branch: "", state: "unrecognized", size: 8 * MB, ageDays: 60 }),
  ];
  // 一个工具的「运行中」落到它的每一项上（后端按应用分别判断，TRAE 的 IDE 和 CLI 各算各的）。
  const mkTool = (t: Omit<AITool, "runningApps"> & { runningApps?: string[] }): AITool => ({
    ...t,
    runningApps: t.runningApps ?? (t.running ? ["cli"] : []),
    parts: t.parts.map((p) => ({ ...p, running: p.running || (t.running && !t.runningApps) })),
  });
  const aiTools: AITool[] = [
    mkTool({
      id: "claude", name: "Claude Code", path: home("~/.claude"), installed: true, running: false,
      size: 6.4 * GB,
      parts: [
        mkPart({
          id: "claude.sessions", path: home("~/.claude/projects"), level: "sensitive", size: 1470 * MB, files: 94, runSafe: true,
          groups: [
            mkGroup({ key: home("~/Documents/Projects/web-shop"), label: home("~/Documents/Projects/web-shop"), size: 620 * MB, count: 34, ageDays: 65 }),
            mkGroup({ key: home("~/Documents/Projects/cleanzo"), label: home("~/Documents/Projects/cleanzo"), size: 380 * MB, count: 21, ageDays: 41 }),
            mkGroup({ key: home("~/Documents/Projects/api-gateway"), label: home("~/Documents/Projects/api-gateway"), size: 90 * MB, count: 9, ageDays: 1, recent: 9 }),
            mkGroup({ key: home("~/Desktop/试验项目"), label: home("~/Desktop/试验项目"), size: 120 * MB, count: 12, ageDays: 8 }),
            mkGroup({ key: home("~/Documents/Archive/old-site"), label: home("~/Documents/Archive/old-site"), size: 260 * MB, count: 18, ageDays: 120, gone: true }),
          ],
        }),
        mkPart({
          id: "claude.cache", path: home("~/.claude/Cache"), level: "safe", size: 880 * MB, files: 1240, runSafe: true,
          top: [
            { name: "Cache_Data", path: home("~/.claude/Cache/Cache_Data"), size: 420 * MB, isDir: true, last: now - 2 * DAY },
            { name: "Code Cache", path: home("~/.claude/Cache/Code Cache"), size: 210 * MB, isDir: true, last: now - 3 * DAY },
            { name: "GPUCache", path: home("~/.claude/Cache/GPUCache"), size: 90 * MB, isDir: true, last: now - 5 * DAY },
          ],
          more: 12,
        }),
        mkPart({ id: "claude.shellSnapshots", path: home("~/.claude/shell-snapshots"), level: "safe", size: 64 * MB, files: 320 }),
        mkPart({ id: "claude.telemetry", path: home("~/.claude/telemetry"), level: "safe", size: 38 * MB, files: 56 }),
        mkPart({
          id: "claude.debug", path: home("~/.claude/debug"), level: "safe", size: 240 * MB, files: 41,
          top: [{ name: "host-2026-09-12.log", path: home("~/.claude/debug/host-2026-09-12.log"), size: 88 * MB, isDir: false, last: now - 48 * DAY }],
          more: 6,
        }),
        mkPart({ id: "claude.fileHistory", path: home("~/.claude/file-history"), level: "optional", size: 520 * MB, files: 870 }),
        mkWorktreePart("claude", claudeWorktrees),
        mkPart({ id: "claude.plugins", path: home("~/.claude/plugins"), level: "protected", size: 1.2 * GB, files: 210 }),
        mkPart({ id: "claude.credentials", path: home("~/.claude/credentials"), level: "protected", size: 2 * MB, files: 4 }),
        mkPart({ id: "unknown:legacy-cache", name: "legacy-cache", path: home("~/.claude/legacy"), level: "unknown", size: 70 * MB, files: 12 }),
      ],
    }),
    mkTool({
      id: "codex", name: "Codex", path: home("~/.codex"), installed: true, running: true,
      size: 3.7 * GB,
      parts: [
        mkPart({
          id: "codex.sessions", path: home("~/.codex/sessions"), level: "sensitive", size: 1750 * MB, files: 140, runSafe: true,
          groups: [
            mkGroup({ key: "2026/05", label: "2026-05", path: home("~/.codex/sessions/2026/05"), size: 740 * MB, count: 52, ageDays: 150 }),
            mkGroup({ key: "2026/07", label: "2026-07", path: home("~/.codex/sessions/2026/07"), size: 520 * MB, count: 40, ageDays: 95 }),
            mkGroup({ key: "2026/09", label: "2026-09", path: home("~/.codex/sessions/2026/09"), size: 310 * MB, count: 26, ageDays: 40 }),
            mkGroup({ key: "2026/10", label: "2026-10", path: home("~/.codex/sessions/2026/10"), size: 180 * MB, count: 22, ageDays: 12, recent: 4 }),
          ],
        }),
        mkPart({
          id: "codex.oldReleases", path: home("~/.codex/releases"), level: "safe", size: 860 * MB, files: 2, keep: "2.1.0", runSafe: true,
          groups: [
            mkGroup({ key: "1.9.0", label: "1.9.0", path: home("~/.codex/releases/1.9.0"), size: 420 * MB, count: 1, ageDays: 120 }),
            mkGroup({ key: "2.0.0", label: "2.0.0", path: home("~/.codex/releases/2.0.0"), size: 440 * MB, count: 1, ageDays: 60 }),
          ],
        }),
        mkPart({ id: "codex.cache", path: home("~/.codex/cache"), level: "safe", size: 640 * MB, files: 980, runSafe: true }),
        mkPart({ id: "codex.tmp", path: home("~/.codex/tmp"), level: "safe", size: 96 * MB, files: 23, runSafe: true }),
        mkPart({ id: "codex.logs", path: home("~/.codex/log"), level: "safe", size: 55 * MB, files: 18 }),
        mkPart({ id: "codex.computerUse", path: home("~/.codex/computer-use"), level: "optional", size: 320 * MB, files: 260 }),
        mkWorktreePart("codex", codexWorktrees),
        mkPart({ id: "codex.packages", path: home("~/.codex/packages"), level: "protected", size: 880 * MB, files: 90 }),
      ],
    }),
    // TRAE：IDE 在运行、CLI 没在运行，演示只锁 IDE 那几项。
    mkTool({
      id: "trae", name: "TRAE", path: home("~/.trae"), installed: true, running: true, runningApps: ["ide"],
      size: 31 * GB,
      parts: [
        mkPart({ id: "trae.ide.logs", path: home("~/Library/Application Support/Trae CN/logs"), level: "safe", size: 2.3 * GB, files: 1473, runSafe: true, running: true }),
        mkPart({ id: "trae.ide.update", path: home("~/Library/Caches/Trae CN/update.zip"), level: "safe", size: 602 * MB, files: 1, running: true }),
        mkPart({ id: "trae.ide.cachedData", path: home("~/Library/Application Support/Trae CN/CachedData"), level: "safe", size: 1 * GB, files: 3134, running: true }),
        mkPart({ id: "trae.tmpAlt", path: home("~/.trae/tmp"), level: "safe", size: 315 * MB, files: 40 }),
        mkPart({ id: "trae.logs", path: home("~/.trae/cli/log"), level: "safe", size: 54 * MB, files: 2 }),
        mkPart({ id: "trae.ide.webWorkers", path: home("~/Library/Application Support/Trae CN/Partitions/trae-webview/Service Worker/CacheStorage"), level: "optional", size: 2.7 * GB, files: 12248, running: true }),
        mkPart({ id: "trae.ide.snapshots", path: home("~/Library/Application Support/Trae CN/ModularData/ai-agent/snapshot"), level: "optional", size: 894 * MB, files: 113780, running: true }),
        mkPart({
          id: "trae.sessions", path: home("~/.trae/cli/sessions"), level: "sensitive", size: 3 * GB, files: 774, runSafe: true,
          groups: [
            mkGroup({ key: home("~/Documents/GitHub/Blade"), label: home("~/Documents/GitHub/Blade"), size: 2.5 * GB, count: 688, ageDays: 3, recent: 6 }),
            mkGroup({ key: home("~/Documents/GitHub/cleanzo"), label: home("~/Documents/GitHub/cleanzo"), size: 65 * MB, count: 49, ageDays: 40 }),
          ],
        }),
        mkPart({ id: "trae.ide.chats", path: home("~/Library/Application Support/Trae CN/ModularData/ai-agent/database.db*"), level: "sensitive", size: 12 * GB, files: 3, running: true }),
        mkPart({ id: "trae.ide.extensions", path: home("~/.trae-cn/extensions"), level: "protected", size: 887 * MB, files: 9000, running: true }),
      ],
    }),
    // Orca：没在运行；对话按月份分组（和 Codex 同一种目录结构），任务对话逐个清。
    mkTool({
      id: "orca", name: "Orca", path: home("~/.orca"), installed: true, running: false,
      size: 2.45 * GB,
      parts: [
        mkPart({ id: "orca.logs", path: home("~/.orca/logs"), level: "safe", size: 38 * MB, files: 120 }),
        mkPart({ id: "orca.summaryCache", path: home("~/.orca/summary_cache"), level: "safe", size: 12 * MB, files: 340 }),
        mkPart({ id: "orca.pricingCache", path: home("~/.orca/pricing-cache.json"), level: "safe", size: 200 * 1024, files: 1 }),
        mkPart({
          id: "orca.taskSessions", path: home("~/.orca/task-sessions"), level: "optional", size: 110 * MB, files: 860,
          top: [
            { name: "5d1c0f3e-6a1b-4c39-9b0e-2f7a8c41d9e2", path: home("~/.orca/task-sessions/5d1c0f3e-6a1b-4c39-9b0e-2f7a8c41d9e2"), size: 24 * MB, isDir: true, last: now - 30 * DAY },
            { name: "a87e2b90-3f4d-4e6a-8c1b-7d5e9f0a2b3c", path: home("~/.orca/task-sessions/a87e2b90-3f4d-4e6a-8c1b-7d5e9f0a2b3c"), size: 9 * MB, isDir: true, last: now - 3 * DAY },
          ],
          more: 41,
        }),
        mkPart({
          id: "orca.sessions", path: home("~/.orca/sessions"), level: "sensitive", size: 2.2 * GB, files: 1310, runSafe: true,
          groups: [
            mkGroup({ key: "2026/06", label: "2026-06", path: home("~/.orca/sessions/2026/06"), size: 300 * MB, count: 160, ageDays: 140 }),
            mkGroup({ key: "2026/07", label: "2026-07", path: home("~/.orca/sessions/2026/07"), size: 420 * MB, count: 230, ageDays: 110 }),
            mkGroup({ key: "2026/08", label: "2026-08", path: home("~/.orca/sessions/2026/08"), size: 380 * MB, count: 240, ageDays: 80 }),
            mkGroup({ key: "2026/09", label: "2026-09", path: home("~/.orca/sessions/2026/09"), size: 460 * MB, count: 260, ageDays: 50 }),
            mkGroup({ key: "2026/10", label: "2026-10", path: home("~/.orca/sessions/2026/10"), size: 520 * MB, count: 290, ageDays: 20 }),
            mkGroup({ key: "2026/11", label: "2026-11", path: home("~/.orca/sessions/2026/11"), size: 170 * MB, count: 130, ageDays: 0, recent: 6 }),
          ],
        }),
        mkPart({ id: "orca.memory", path: home("~/.orca/memory"), level: "protected", size: 1 * MB, files: 14 }),
        mkPart({ id: "orca.config", path: home("~/.orca/config.toml"), level: "protected", size: 4096, files: 1 }),
        mkPart({ id: "orca.auth", path: home("~/.orca/auth.json"), level: "protected", size: 4096, files: 1 }),
        mkPart({ id: "unknown:rewind", name: "rewind", path: home("~/.orca/rewind"), level: "unknown", size: 64 * MB, files: 210 }),
      ],
    }),
    // ZCode：桌面端与 CLI 共用 ~/.zcode，另有桌面端 Electron 缓存。
    mkTool({
      id: "zcode", name: "ZCode", path: home("~/.zcode"), installed: true, running: false,
      size: 6.4 * GB,
      parts: [
        mkPart({
          id: "zcode.oldReleases", path: home("~/.zcode/lite/releases"), level: "safe", size: 840 * MB, files: 2, keep: "0.9.1", runSafe: true,
          groups: [
            mkGroup({ key: "0.8.0", label: "0.8.0", path: home("~/.zcode/lite/releases/0.8.0"), size: 410 * MB, count: 1, ageDays: 45 }),
            mkGroup({ key: "0.8.5", label: "0.8.5", path: home("~/.zcode/lite/releases/0.8.5"), size: 430 * MB, count: 1, ageDays: 20 }),
          ],
        }),
        mkPart({ id: "zcode.modelRollout", path: home("~/.zcode/cli/rollout"), level: "safe", size: 920 * MB, files: 185 }),
        mkPart({ id: "zcode.stdioTraffic", path: home("~/.zcode/v2/dev/stdio-traffic"), level: "safe", size: 640 * MB, files: 92 }),
        mkPart({ id: "zcode.v2Logs", path: home("~/.zcode/v2/logs"), level: "safe", size: 78 * MB, files: 24 }),
        mkPart({ id: "zcode.desktop.cache", path: home("~/Library/Application Support/ZCode/session/Cache"), level: "safe", size: 310 * MB, files: 1420 }),
        mkPart({ id: "zcode.desktop.webCache", path: home("~/Library/Application Support/ZCode/session/Partitions/zcode-embedded-browser/Cache"), level: "safe", size: 190 * MB, files: 680 }),
        mkPart({
          id: "zcode.subagentTranscripts", path: home("~/.zcode/cli/agents/*/*/transcript.jsonl"), level: "optional", size: 540 * MB, files: 28, runSafe: true,
          top: [
            { name: "transcript.jsonl", path: home("~/.zcode/cli/agents/sess_1/agent_a/transcript.jsonl"), size: 48 * MB, isDir: false, last: now - 12 * DAY },
            { name: "transcript.jsonl", path: home("~/.zcode/cli/agents/sess_2/agent_b/transcript.jsonl"), size: 22 * MB, isDir: false, last: now - 5 * DAY },
          ],
          more: 26,
        }),
        mkPart({ id: "zcode.backups", path: home("~/.zcode/backup"), level: "optional", size: 1.4 * GB, files: 640 }),
        mkPart({ id: "zcode.cliDb", path: home("~/.zcode/cli/db/db.sqlite"), level: "protected", size: 680 * MB, files: 1 }),
        mkPart({ id: "zcode.credentials", path: home("~/.zcode/v2/credentials.json"), level: "protected", size: 4096, files: 1 }),
        mkPart({ id: "zcode.cliPlugins", path: home("~/.zcode/cli/plugins"), level: "protected", size: 420 * MB, files: 1800 }),
        mkPart({ id: "unknown:agent", name: "agent", path: home("~/.zcode/agent"), level: "unknown", size: 42 * MB, files: 85 }),
      ],
    }),
    // OpenCode：~/.local/share/opencode, ~/.cache/opencode, ~/.config/opencode
    mkTool({
      id: "opencode", name: "OpenCode", path: home("~/.local/share/opencode"), installed: true, running: false,
      size: 980 * MB,
      parts: [
        mkPart({ id: "opencode.toolOutput", path: home("~/.local/share/opencode/tool-output"), level: "safe", size: 410 * MB, files: 140, runSafe: true }),
        mkPart({ id: "opencode.logs", path: home("~/.local/share/opencode/log"), level: "safe", size: 84 * MB, files: 18, runSafe: true }),
        mkPart({ id: "opencode.snapshots", path: home("~/.local/share/opencode/snapshot"), level: "optional", size: 280 * MB, files: 360 }),
        mkPart({ id: "opencode.database", path: home("~/.local/share/opencode/opencode.db"), level: "protected", size: 196 * MB, files: 1 }),
        mkPart({ id: "opencode.config", path: home("~/.config/opencode/opencode.json"), level: "protected", size: 10 * 1024, files: 1 }),
      ],
    }),
    // Antigravity CLI：~/.gemini/antigravity-cli
    mkTool({
      id: "agy", name: "Antigravity CLI", path: home("~/.gemini/antigravity-cli"), installed: true, running: false,
      size: 1.8 * GB,
      parts: [
        mkPart({
          id: "agy.conversations", path: home("~/.gemini/antigravity-cli/brain"), level: "sensitive", size: 1.4 * GB, files: 280, runSafe: true,
          groups: [
            mkGroup({ key: "2026/08", label: "2026-08", path: home("~/.gemini/antigravity-cli/brain"), size: 520 * MB, count: 9, ageDays: 65 }),
            mkGroup({ key: "2026/09", label: "2026-09", path: home("~/.gemini/antigravity-cli/brain"), size: 610 * MB, count: 11, ageDays: 35 }),
            mkGroup({ key: "2026/10", label: "2026-10", path: home("~/.gemini/antigravity-cli/brain"), size: 270 * MB, count: 5, ageDays: 0, recent: 1 }),
          ],
        }),
        mkPart({ id: "agy.logs", path: home("~/.gemini/antigravity-cli/logs"), level: "safe", size: 190 * MB, files: 45, runSafe: true }),
        mkPart({ id: "agy.mcpCache", path: home("~/.gemini/antigravity-cli/mcp"), level: "safe", size: 42 * MB, files: 68 }),
        mkPart({ id: "agy.settings", path: home("~/.gemini/antigravity-cli/settings.json"), level: "protected", size: 8192, files: 1 }),
      ],
    }),
  ];
  const aiToolInfos: AIToolInfo[] = aiTools.map(({ id, name, installed }) => ({ id, name, installed }));
  const scanAITool = async (id: string): Promise<AIScanResult> => {
    await wait(700);
    const tool = aiTools.find((t) => t.id === id);
    if (!tool) throw new Error(`mock: unknown AI tool ${id}`);
    return { tools: [structuredClone(tool)], scannedAt: nowSec() };
  };

  // 「AI 空间」的扫描和后端一样不带 Agent worktree：它们只在各工具自己的页面上。
  const scanAITools = async (): Promise<AIScanResult> => {
    await wait(800);
    return { tools: structuredClone(aiTools).map((t) => ({ ...t, parts: t.parts.filter((p) => !p.worktrees) })), scannedAt: nowSec() };
  };

  // ── Claude Code「运行中」：一个在 T3 Code 里干活的会话、三个空闲的（一个满 2 小时，带两条有端口的命令）、
  //    Cleanzo 自己所在的会话，两个已关闭的会话留下的三行（一行并着包命令的 shell） ──
  const usec = (sec: number) => sec * 1_000_000;
  const claudeProc = (p: Partial<ClaudeProc> & Pick<ClaudeProc, "pid" | "command" | "cwd">, ageSec: number): ClaudeProc => ({
    start: usec(now - ageSec), worktree: "", ports: [], memory: 40 * MB, folded: [], ...p,
  });
  const claudeSession = (s: Omit<ClaudeSession, "start" | "cwd" | "commands"> & Partial<Pick<ClaudeSession, "commands">>): ClaudeSession => ({
    start: usec(now - 9 * DAY), cwd: home(`~/Documents/Projects/${s.project}`), commands: [], ...s,
  });
  /** 结束时一直「还在运行」：用来看错误提示。 */
  const claudeStuckPid = 39377;
  const claudeRunning: ClaudeRunning = {
    sessions: [
      claudeSession({
        id: "5f0c2a91-3b7e-4d2a-9c61-2e8b7a4d0f13", pid: 48213, project: "web-shop", title: "重做结算页",
        status: "idle", since: now - 7 * DAY, host: "Ghostty", entry: "cli", memory: 240 * MB, own: false,
        commands: [
          claudeProc({ pid: 48390, command: "node node_modules/.bin/vite", cwd: home("~/Documents/Projects/web-shop"), ports: [5173], memory: 380 * MB }, 3 * DAY),
          claudeProc({ pid: 48412, command: "node server/mock-api.js", cwd: home("~/Documents/Projects/web-shop"), ports: [4010], memory: 96 * MB }, 3 * DAY - 600),
        ],
      }),
      claudeSession({
        id: "0b6e3d27-91c4-4a8f-a2d5-c7f81e09b4a6", pid: 51877, project: "data-pipeline", title: "",
        status: "idle", since: now - 75 * 60, host: "Ghostty", entry: "cli", memory: 150 * MB, own: false,
      }),
      claudeSession({
        id: "7d2f9a64-e5b1-4c03-8f7a-3a6c0b2e1d95", pid: 51022, project: "notes-app", title: "整理同步逻辑",
        status: "idle", since: now - 40 * 60, host: "Ghostty", entry: "cli", memory: 180 * MB, own: false,
      }),
      claudeSession({
        id: "e41a8c0f-2d7b-4b95-9e36-8f5d2c1a7b40", pid: 52340, project: "toolbox", title: "整理发布脚本",
        status: "", since: 0, host: "Ghostty", entry: "cli", memory: 210 * MB, own: true,
      }),
      claudeSession({
        id: "a9c35e18-7f6d-4e2b-b1c0-4d8e6f9a2c57", pid: 53101, project: "api-gateway", title: "接入限流中间件",
        status: "busy", since: now - 30, host: "T3 Code", entry: "sdk-ts", memory: 410 * MB, own: false,
      }),
    ],
    left: [
      {
        id: "9a1d7e40-6c2b-4f8e-b3a5-71c0d9e2f684", project: "landing-page", title: "改版首页",
        procs: [
          claudeProc({
            pid: 39120, command: "node node_modules/.bin/next dev", cwd: home("~/Documents/Projects/landing-page"), ports: [3000], memory: 410 * MB,
            folded: [{ pid: 39118, start: usec(now - 2 * DAY) - 2000 }],
          }, 2 * DAY),
          claudeProc({
            pid: claudeStuckPid, command: "python3 -m http.server 8000", cwd: home("~/Documents/Projects/landing-page/.claude/worktrees/hero-copy"),
            worktree: "hero-copy", ports: [8000], memory: 22 * MB,
          }, 5 * 3600),
        ],
      },
      {
        id: "c3e8f215-0a4b-4c7d-8e96-5b2f1a7d3c08", project: "api-mock", title: "",
        procs: [claudeProc({ pid: 41562, command: "node json-server --port 4100 db.json", cwd: home("~/Documents/Projects/api-mock"), ports: [4100], memory: 64 * MB }, 26 * 3600)],
      },
    ],
    uncertain: 2, noRecords: false, at: now,
  };
  /** 结束几个目标：除了那个固定的 pid，都结束，对应的行从样例里去掉；腾出的是去掉的行的占用。 */
  const endClaudeTargets = (targets: ClaudeTarget[]): ClaudeEndResult => {
    const ending = new Set(targets.map((t) => t.pid).filter((pid) => pid !== claudeStuckPid));
    let freed = 0;
    const keep = (rows: ClaudeProc[]) => rows.filter((p) => {
      if (!ending.has(p.pid)) return true;
      freed += p.memory;
      return false;
    });
    for (const s of claudeRunning.sessions) s.commands = keep(s.commands);
    for (const g of claudeRunning.left) g.procs = keep(g.procs);
    claudeRunning.left = claudeRunning.left.filter((g) => g.procs.length > 0);
    return { procs: targets.map(({ pid }) => ({ pid, result: ending.has(pid) ? "ended" : "running" })), freed };
  };

  // ── 本地模型：Ollama 共享 blob、HuggingFace 目录、LM Studio 目录各来一份 ──
  const mkModel = (name: string, path: string, size: number, ageDays: number): AIModelEntry => ({
    name, path, size, last: now - ageDays * DAY,
  });
  const modelSources: AIModelSource[] = [
    {
      id: "ollama", name: "Ollama", path: home("~/.ollama/models"), installed: true,
      size: 42.6 * GB, files: 31, last: now - 2 * DAY,
      models: [
        mkModel("qwen3-coder:30b", home("~/.ollama/models/manifests/registry.ollama.ai/library/qwen3-coder/30b"), 18.2 * GB, 2),
        mkModel("llama4:scout", home("~/.ollama/models/manifests/registry.ollama.ai/library/llama4/scout"), 12.4 * GB, 8),
        mkModel("gemma3:27b", home("~/.ollama/models/manifests/registry.ollama.ai/library/gemma3/27b"), 8.6 * GB, 41),
        mkModel("phi4:14b", home("~/.ollama/models/manifests/registry.ollama.ai/library/phi4/14b"), 2.1 * GB, 62),
        mkModel("qwen2.5-coder:7b", home("~/.ollama/models/manifests/registry.ollama.ai/library/qwen2.5-coder/7b"), 1.0 * GB, 96),
        mkModel("nomic-embed-text", home("~/.ollama/models/manifests/registry.ollama.ai/library/nomic-embed-text/latest"), 274 * MB, 0),
      ],
    },
    {
      id: "huggingface", name: "HuggingFace", path: home("~/.cache/huggingface/hub"), installed: true,
      size: 18.9 * GB, files: 128, last: now - 14 * DAY,
      models: [
        mkModel("Qwen/Qwen3-Coder-30B", home("~/.cache/huggingface/hub/models--Qwen--Qwen3-Coder-30B"), 12.1 * GB, 14),
        mkModel("sentence-transformers/all-MiniLM-L6-v2", home("~/.cache/huggingface/hub/models--sentence-transformers--all-MiniLM-L6-v2"), 6.8 * GB, 47),
      ],
    },
    {
      id: "lmstudio", name: "LM Studio", path: home("~/.lmstudio/models"), installed: true,
      size: 0.9 * GB, files: 4, last: now - 74 * DAY,
      models: [mkModel("lmstudio-community/Qwen2.5-7B-GGUF", home("~/.lmstudio/models/lmstudio-community/Qwen2.5-7B-GGUF"), 0.9 * GB, 74)],
    },
    {
      id: "llamacpp", name: "llama.cpp", path: home("~/Library/Caches/llama.cpp"), installed: true,
      size: 4.8 * GB, files: 1, last: now - 19 * DAY,
      models: [mkModel("ggml-org_Qwen3-8B-Q4_K_M.gguf", home("~/Library/Caches/llama.cpp/ggml-org_Qwen3-8B-Q4_K_M.gguf"), 4.8 * GB, 19)],
    },
    {
      id: "comfyui", name: "ComfyUI", path: home("~/Documents/ComfyUI/models"), installed: true,
      size: 6.5 * GB, files: 2, last: now - 52 * DAY,
      models: [
        mkModel("checkpoints/flux1-dev-fp8.safetensors", home("~/Documents/ComfyUI/models/checkpoints/flux1-dev-fp8.safetensors"), 5.9 * GB, 52),
        mkModel("loras/detail-tweaker.safetensors", home("~/Documents/ComfyUI/models/loras/detail-tweaker.safetensors"), 0.6 * GB, 98),
      ],
    },
  ];
  const modelSourceInfos: AIModelSourceInfo[] = modelSources.map(({ id, name, installed }) => ({ id, name, installed }));
  const scanAIModels = async (): Promise<AIModelsResult> => {
    await wait(900);
    return { sources: structuredClone(modelSources), scannedAt: nowSec() };
  };

  const detail = (path: string): UninstallDetail => {
    const a = apps.find((a) => a.path === path);
    if (!a) throw new Error("mock: app not found");
    const items = [
      { path, kind: "app", size: a.size },
      { path: home(`~/Library/Preferences/${a.bundleId}.plist`), kind: "prefs", size: 64 * 1024 },
      { path: home(`~/Library/Caches/${a.bundleId}`), kind: "cache", size: 240 * MB },
      { path: home(`~/Library/Containers/${a.bundleId}`), kind: "container", size: 1.3 * GB },
      { path: home(`~/Library/Application Support/${a.name}`), kind: "support", size: 580 * MB },
      { path: home(`~/Library/Logs/${a.name}`), kind: "logs", size: 24 * MB },
    ].filter((it) => !isGone(it.path));
    items.forEach((it) => sizes.set(it.path, it.size));
    return { app: a, items, totalSize: sum(items) };
  };

  // 绑定签名直接取生成代码；方法名、参数顺序、返回数据都由 TypeScript 核对。
  type HandlerOf<F> = F extends (...args: infer A) => infer R ? (...args: A) => R : never;
  type Bindings = { [K in keyof typeof Cleaner as `Cleaner.${Capitalize<K>}`]: HandlerOf<(typeof Cleaner)[K]> }
    & { "LanguageSettings.SetLanguage": HandlerOf<typeof LanguageSettings.setLanguage> }
    & { "ThemeSettings.GetTheme": HandlerOf<typeof ThemeSettings.getTheme> }
    & { "ThemeSettings.SetTheme": HandlerOf<typeof ThemeSettings.setTheme> };
  const handlers = {
    "Cleaner.Info": async () => info,
    "Cleaner.MachineInfo": async () => machineInfo,
    "Cleaner.SystemDataSummary": async () => ({
      supported: true,
      total: 42 * GB,
      at: nowSec(),
      buckets: [
        { id: "containers", bytes: 18 * GB, action: "clean" },
        { id: "xcode", bytes: 11 * GB, action: "clean" },
        { id: "appData", bytes: 7 * GB, action: "process-disk" },
        { id: "ai", bytes: 4 * GB, action: "aispace" },
        { id: "swap", bytes: 2 * GB, action: "process-mem" },
        { id: "snapshots", bytes: 0, count: 2 },
      ],
    }),
    "Cleaner.GrowthSummary": async () => growthSummary(),
    "Cleaner.GrowthState": async () => ({ ...growthSummary(), records: 5, apps: growthApps() }),
    "Cleaner.GrowthMeasureNow": async () => {},
    // 和 Go 一样把补丁合并进当前配置：只改给了的字段，忽略项按小写增删。
    "Cleaner.SaveGrowthConfig": async (p) => {
      const key = (k: string | undefined) => (k ?? "").trim().toLowerCase();
      let ignored = growthConfig.ignored;
      if (key(p.ignore) && !ignored.includes(key(p.ignore))) ignored = [...ignored, key(p.ignore)];
      ignored = ignored.filter((k) => k !== key(p.unignore));
      const enabled = p.enabled ?? growthConfig.enabled;
      growthConfig = {
        enabled, openAtLogin: (enabled || menuBarItems.length > 0 || trashReminder.enabled) && (p.openAtLogin ?? growthConfig.openAtLogin), asked: p.asked ?? growthConfig.asked,
        dailyGB: p.dailyGB ?? growthConfig.dailyGB, weeklyGB: p.weeklyGB ?? growthConfig.weeklyGB, ignored,
      };
    },
    "Cleaner.MenuBar": async () => ({ supported: true, items: menuBarItems, available: ["cpu", "mem", "gpu", "net", "disk", "temp", "battery"] }),
    "Cleaner.Awake": async () => awakeState,
    "Cleaner.SetAwake": async (active, minutes) => {
      awakeState = {
        supported: true,
        active,
        until: active && minutes > 0 ? nowSec() + minutes * 60 : 0,
      };
      return awakeState;
    },
    // 和 Go 一样按固定顺序存；读数全关、后台监控和废纸篓提醒也关着时取消开机启动。
    "Cleaner.SaveMenuBar": async (items) => {
      menuBarItems = ["cpu", "mem", "gpu", "net", "disk", "temp", "battery"].filter((it) => items.includes(it));
      if (menuBarItems.length === 0 && !growthConfig.enabled && !trashReminder.enabled) growthConfig = { ...growthConfig, openAtLogin: false };
    },
    // 假装接着一块带刘海的屏幕，设置页上才有「在刘海处提醒」。
    "Cleaner.TrashReminder": async () => ({ supported: true, config: trashReminder, fda: true, notch: true }),
    // 和 Go 一样只收 1 / 2 / 5 / 10 GB；提醒、后台监控、菜单栏读数都关着时取消开机启动。
    "Cleaner.SaveTrashReminder": async (c) => {
      if (![1, 2, 5, 10].includes(c.thresholdGB)) throw new Error("invalid trash reminder threshold");
      trashReminder = { enabled: c.enabled, thresholdGB: c.thresholdGB, island: c.island };
      if (!c.enabled && !growthConfig.enabled && menuBarItems.length === 0) growthConfig = { ...growthConfig, openAtLogin: false };
    },
    "Cleaner.WatchStatus": async (ch) => stream(ch, async (emit) => {
      await emit(sample());
      for (;;) { await wait(200); await emit(sample()); }
    }),
    "Cleaner.QuitApp": async (path) => {
      // DoubaoWork 正常退出退不掉，用来看进程页的「强制退出」。
      if (path === "/Applications/DoubaoWork.app") { await wait(5000); return false; }
      await wait(700); quitted.add(path); return true;
    },
    "Cleaner.ForceQuitApp": async (path) => { await wait(500); quitted.add(path); return true; },
    "Cleaner.WatchProcesses": async (ch) => stream(ch, async (emit) => {
      await wait(1000);
      for (;;) { await emit(processSample()); await wait(200); }
    }),
    // 从「运行中」的样例里数出来，标签上的数和进程页的小标签才对得上：
    // 进程样例里 claude 那一行挂空闲满 2 小时的会话数，node 那一行挂已关闭会话留下的 node 进程数。
    "Cleaner.ClaudeRunSummary": async () => {
      const idle = claudeRunning.sessions.filter((x) => x.status === "idle" && x.since > 0 && nowSec() - x.since >= 2 * 3600).length;
      const leftProcs = claudeRunning.left.flatMap((g) => g.procs);
      const nodeLeft = leftProcs.filter((p) => p.command.startsWith("node ")).length;
      return { idle, left: leftProcs.length, rows: [{ key: "cli:claude", idle, left: 0 }, { key: "cli:node", idle: 0, left: nodeLeft }] };
    },
    "Cleaner.CrashDumps": async () => ({ total: 0, threshold: GB, dirs: [] }),
    "Cleaner.ScanJunk": async (ch) => stream(ch, async (emit) => {
      const items = junkItems.filter((it) => !settings.disabledGroups.includes(it.group) && !settings.ignored.includes(it.id));
      await emit({ kind: "start", items: items.map((it) => ({ ...it, size: -1 })) });
      const order = [...items];
      // 同组里交错两项，模拟并发测量。
      for (let i = 0; i + 1 < order.length; i += 3) {
        if (order[i]!.group === order[i + 1]!.group) [order[i], order[i + 1]] = [order[i + 1]!, order[i]!];
      }
      for (const [i, item] of order.entries()) {
        await emit({ kind: "scanning", path: item.paths[0] }, 140 + (i % 3) * 140);
        await emit({ kind: "item", item: structuredClone(item) });
      }
      await emit({ kind: "done", summary: { checked: items.length, fullDiskAccess: true, containers: 12, ignored: settings.ignored.length, leftovers: 3, leftoversSize: sum(orphans) } });
    }),
    // 扫描会自己勾上、直接删除、现在能清的行，大的在前：首页磁盘不足提示用。
    "Cleaner.SafeSpace": async () => {
      await wait(900);
      const rows = junkItems
        .filter((it) => it.default && !it.trash && !it.running && !it.problem && it.size > 0 && !settings.ignored.includes(it.id))
        .sort((a, b) => b.size - a.size)
        .map((it) => ({ id: it.id, name: /^(app|custom|project):/.test(it.id) ? it.name : "", size: it.size, recovery: it.recovery }));
      return { bytes: sum(rows), rows, at: Date.now() };
    },
    "Cleaner.CleanSafeSpace": async (ids, _measuredAt, ch) => cleanJunkMock(ids.map((id) => ({ id })), ch, "low-space"),
    "Cleaner.CleanJunk": async (selections, _scannedAt, ch) => cleanJunkMock(selections, ch, "clean"),
    "Cleaner.GetSettings": async () => settings,
    "Cleaner.CleanHistory": async () => [...cleanups].reverse(),
    "Cleaner.ForgetCleanHistory": async () => { cleanups.length = 0; },
    "Cleaner.SaveSettings": async (s) => { settings = structuredClone(s); },
    "Cleaner.FullDiskAccess": async () => true,
    "Cleaner.OpenFullDiskAccessSettings": async () => {},
    "Cleaner.RevealInFinder": async (_path) => {},
    "Cleaner.PickFolder": async () => "",
    "Cleaner.PickCatalogSkillZIP": async () => home("~/Downloads/sample-skill.zip"),
    "Cleaner.CheckForUpdates": async () => {},
    "Cleaner.ListAITools": async () => aiToolInfos,
    // main.ts 启动时也会探测技能入口；有示例目录时直接显示。
    "Cleaner.ListSkillRoots": async () => skillRoots,
    "Cleaner.ListMCPConfigs": async () => structuredClone(mockMCPConfigs),
    "Cleaner.ApplyMCPChange": async (change) => {
      const config = mockMCPConfigs.find((row) => row.tool === change.tool);
      if (!config || config.revision !== change.revision) throw new Error("config-changed");
      const before = structuredClone(config.servers);
      const existing = config.servers.find((server) => server.name === change.name);
      if (change.action === "restore") config.servers = mockMCPBackups.get(change.tool) ?? config.servers;
      if (change.action === "add") config.servers.push({ name: change.name, transport: change.transport, endpoint: change.endpoint, enabled: true, issue: "", alsoIn: [] });
      if (change.action === "edit" && existing && change.endpoint) existing.endpoint = change.endpoint;
      if (change.action === "toggle" && existing) existing.enabled = change.enabled;
      if (change.action === "remove") config.servers = config.servers.filter((server) => server.name !== change.name);
      mockMCPBackups.set(change.tool, before);
      config.hasBackup = true;
      config.revision = String(++mockMCPRevision);
    },
    "Cleaner.ListSkillInstallTargets": async () => skillRoots,
    "Cleaner.BrowseSkillRepository": async (repo, ref, subdir) => [{ name: "example-skill", origin: { kind: "cleanzo", repo, ref, path: [subdir, "example-skill"].filter(Boolean).join("/"), remote: "", tree: "demo" }, installed: [], sameName: [] }],
    "Cleaner.SearchSkillCatalog": async (query) => [{ name: `${query}-skill`, slug: `${query}-skill`, repo: "example/skills", installs: 24, installed: [], sameName: [] }],
    "Cleaner.InstallCatalogSkill": async (_origin, tools) => tools.map((tool) => ({ tool, path: home(`~/.${tool}/skills/example-skill`), error: "" })),
    "Cleaner.ImportCatalogSkillFolder": async (path, tools) => tools.map((tool) => ({ tool, path: home(`~/.${tool}/skills/${path.split("/").pop()}`), error: "" })),
    "Cleaner.ImportCatalogSkillZIP": async (path, tools) => tools.map((tool) => ({ tool, path: home(`~/.${tool}/skills/${path.split("/").pop()?.replace(/\.zip$/i, "")}`), error: "" })),
    "Cleaner.BindCatalogSkillSource": async (path, origin) => ({ path, name: path.split("/").pop() ?? path, origin, local: "demo", remote: origin.tree, status: "update", modified: true, error: "", checkedAt: now }),
    "Cleaner.ListSkillHistory": async (folder) => [{ id: "version-1", name: "example-skill", path: folder || home("~/.agents/skills/example-skill"), action: "upgrade", at: now - 3600, exists: true }],
    "Cleaner.PreviewSkillUpgrade": async () => ({ changes: [{ path: "SKILL.md", kind: "changed" }, { path: "references/example.md", kind: "added" }], total: 2 }),
    "Cleaner.RestoreSkillVersion": async () => {},
    "Cleaner.ListSkillDistribution": async (name) => skillRoots.map(({ tool, name: label, path }) => ({ tool, label, path: `${path}/${name}`, state: "absent", availability: "absent", shared: false, sharedPath: "", linkTarget: "", source: home(`~/.agents/skills/${name}`), canDeploy: tool !== "agents", canRepair: false })),
    "Cleaner.DeploySkill": async () => {},
    "Cleaner.ScanSkills": async () => { await wait(900); return scanSkills(); },
    "Cleaner.ListSkillOrigins": async () => skillOrigins(),
    "Cleaner.CheckSkillUpdates": async () => { await wait(800); return skillCheckUpdates(); },
    "Cleaner.LinkSkillCopy": async (_path, _target) => { await wait(300); },
    "Cleaner.UpgradeSkills": async (reqs) => {
      await wait(700);
      return reqs.map((r) => ({ path: r.path, tree: "t-new", error: "" }));
    },
    "Cleaner.TrashSkills": async (paths) => {
      await wait(500);
      let freed = 0;
      const items = [...new Set(paths)].map((p) => {
        const c = skillCopies.get(p);
        const bytes = c && (c.kind === "dir" || c.kind === "invalid") ? c.size : 0;
        freed += bytes;
        return { path: p, error: "", freed: bytes };
      });
      freedDisk(freed);
      return { items, moved: items.length, freed };
    },
    "Cleaner.ScanAITool": async (id) => scanAITool(id),
    "Cleaner.ScanAITools": async () => scanAITools(),
    "Cleaner.ListAIModelSources": async () => modelSourceInfos,
    "Cleaner.ScanAIModels": async () => scanAIModels(),
    "Cleaner.CleanAIModels": async () => ({ parts: [], freed: 0 }),
    "Cleaner.CleanAITools": async (sels) => {
      await wait(700);
      let freed = 0;
      const partsResult = sels.map((sel) => {
        const tool = aiTools.find((t) => t.id === sel.tool);
        const p = tool?.parts.find((x) => x.id === sel.part);
        let bytes = 0, moved = 0, kept = 0;
        const failed: string[] = [];
        if (tool && p) {
          const keys = new Set(sel.groups);
          // 这一个 worktree 演示 git 没能清掉记录：留在列表里，结果写 wt-git。
          if (p.worktrees && keys.delete(home(wtGitFails))) failed.push(`${wtGitFails}: wt-git`);
          const done = p.groups.filter((g) => keys.has(g.key));
          for (const g of done) { bytes += g.size; moved += 1; p.size = Math.max(0, p.size - g.size); }
          p.groups = p.groups.filter((g) => !keys.has(g.key));
          kept = p.groups.reduce((n, g) => n + g.recent, 0);
          if (sel.groups.length === 0) {
            bytes = p.size; moved = p.files; p.size = 0; p.files = 0; p.top = []; p.more = 0; kept = 0;
          }
        }
        freed += bytes;
        return {
          tool: sel.tool, part: sel.part, moved, freed: bytes, kept,
          skipped: tool?.running && p && !p.runSafe ? "running" : "", failed,
        };
      });
      freedDisk(freed);
      return { parts: partsResult, freed };
    },
    "Cleaner.ClaudeRunning": async () => ({ ...claudeRunning, at: nowSec() }),
    "Cleaner.EndClaudeProcesses": async (_session, targets) => { await wait(600); return endClaudeTargets(targets); },
    "Cleaner.EndClaudeSession": async (target) => {
      await wait(600);
      const s = claudeRunning.sessions.find((x) => x.pid === target.pid);
      if (!s) return { procs: [{ pid: target.pid, result: "changed" }], freed: 0 };
      claudeRunning.sessions = claudeRunning.sessions.filter((x) => x !== s);
      // 它启动的命令不动：会话没了以后出现在「已关闭的会话留下的进程」里。
      if (s.commands.length > 0) claudeRunning.left.push({ id: s.id, project: s.project, title: s.title, procs: s.commands });
      return { procs: [{ pid: s.pid, result: "ended" }], freed: s.memory };
    },
    "Cleaner.Disk": async () => disk,
    "Cleaner.FullScan": async (ch) => stream(ch, async (emit) => {
      const items = bigItems.filter((it) => !isGone(it.path)).map((it) => ({ ...it, size: sizeOf(it.path) }));
      for (const [i, it] of items.entries()) await emit({ kind: "item", ...it }, 220 + (i % 3) * 90);
      await emit({ kind: "done", result: { disk: { ...disk }, items, scanned: 12480, skipped: 18, elapsedMs: 2900 } });
    }),
    "Cleaner.DirChildren": async (path) => {
      await wait(500);
      const items: DirItem[] = path === xcodePath ? xcodeChildren : [
        { name: "Cache", path: path + "/Cache", size: sizeOf(path) * 0.6, isDir: true, trashable: path !== "/Applications" },
        { name: "Data", path: path + "/Data", size: sizeOf(path) * 0.4, isDir: true, trashable: path !== "/Applications" },
      ];
      items.forEach((it) => { if (it.size >= 0 && !sizes.has(it.path)) sizes.set(it.path, it.size); });
      return { items: items.filter((it) => !isGone(it.path)).map((it) => ({ ...it, size: it.size < 0 ? -1 : sizeOf(it.path) })), total: path === xcodePath ? 7 : items.length };
    },
    "Cleaner.DirSize": async (path) => { await wait(900); return sizeOf(path); },
    "Cleaner.LargeScan": async (minSize, ch) => stream(ch, async (emit) => {
      const items = largeFiles.filter((it) => it.size >= minSize && !isGone(it.path));
      for (const [i, it] of items.entries()) await emit({ kind: "item", ...it }, 220 + (i % 3) * 90);
      await emit({ kind: "done", result: { items, scanned: 28400, skipped: 21, elapsedMs: 2600, threshold: minSize } });
    }),
    "Cleaner.TrashPath": async (path) => { await wait(600); return { moved: 1, freed: remove([path]).freed }; },
    "Cleaner.CleanPaths": async (paths) => { await wait(800); const r = remove(paths); return { ...r, moved: r.removed.length, files: r.removed.length, inUse: 0, failed: [] }; },
    "Cleaner.ScanSimilarPhotos": async (ch) => stream(ch, async (emit) => {
      for (let i = 1; i <= 8; i++) await emit({ kind: "progress", processed: Math.round(1284 * i / 8), total: 1284 }, 250);
      const clusters = photos.map((cl) => {
        const items = cl.items.filter((it) => !isGone(it.path));
        return { ...cl, items, totalSize: sum(items), waste: sum(items.filter((it) => !it.keep)) };
      }).filter((cl) => cl.items.length >= 2);
      await emit({ kind: "done", result: { clusters, scanned: 1284, elapsedMs: 2000 } });
    }),
    "Cleaner.PhotoPreview": async (path) => {
      await wait(300);
      const cl = photos.find((cl) => cl.items.some((it) => it.path === path));
      if (!cl) throw new Error("mock: photo not found");
      return svg(cl.id, cl.kind === "exact" ? 0 : cl.items.findIndex((it) => it.path === path), 1200, 900);
    },
    // 没有图标：页面一直显示名字首字母，和 Go 取不到图标时一样。
    "Cleaner.AppIcon": async (_path) => "",
    "Cleaner.ListApps": async () => apps.filter((a) => !isGone(a.path)),
    "Cleaner.CheckAppUpdates": async (ids, ch) => stream(ch, async (emit) => {
      for (const id of ids) {
        const u = appUpdates[id];
        await emit(u ? { id, ...u } : { id, source: "", current: "", latest: "", state: "unknown", reason: "no-source", notesUrl: "", action: "" }, 260);
      }
      await emit({ id: "__done", source: "", current: "", latest: "", state: "", reason: "", notesUrl: "", action: "" });
    }),
    "Cleaner.UpgradeApp": async (id) => {
      await wait(1500);
      const u = appUpdates[id];
      if (!u || u.state !== "update") return { id, done: false, version: "", code: "not-checked", detail: "", command: "" };
      if (id === "/Applications/Xcode.app") return { id, done: false, version: "26.0", code: "brew-failed", detail: "sudo: a terminal is required to read the password", command: "brew upgrade --cask xcodes" };
      if (u.action === "brew") { appUpdates[id] = { ...u, current: u.latest, state: "current", action: "" }; const a = apps.find((x) => x.id === id); if (a) a.version = u.latest; }
      return { id, done: true, version: u.action === "brew" ? u.latest : "", code: "", detail: "", command: "" };
    },
    "Cleaner.CleanAppCache": async (path) => {
      await wait(600);
      const d = detail(path);
      const caches = d.items.filter((it) => it.kind === "cache");
      const r = remove(caches.map((it) => it.path));
      return { launched: false, path, moved: r.removed.length, freed: r.freed, failed: [] };
    },
    "Cleaner.AppUninstallDetail": async (path) => { await wait(800); return detail(path); },
    "Cleaner.UninstallApp": async (path, removeData) => {
      await wait(700);
      const d = detail(path);
      const r = remove(d.items.filter((it) => removeData || it.kind === "app").map((it) => it.path));
      quitted.add(path);
      return { launched: false, path, moved: r.removed.length, freed: r.freed, failed: [] };
    },
    "Cleaner.ScanOrphans": async (ch) => stream(ch, async (emit) => {
      const items = orphans.filter((it) => !isGone(it.path));
      for (const it of items) await emit(it, 320);
      await emit({ kind: "__done", path: "960", size: sum(items), trashable: false, isDir: false });
    }),
    "LanguageSettings.SetLanguage": async (preference) => {
      if (preference === "en") return "en";
      if (preference === "zh-Hans" || preference === "zh") return "zh-Hans";
      return mockLocale;
    },
    "ThemeSettings.GetTheme": async () => theme,
    "ThemeSettings.SetTheme": async (preference) => {
      if (preference !== "system" && preference !== "light" && preference !== "dark") {
        throw new Error("mock: unsupported theme preference");
      }
      theme = preference;
    },
  } satisfies Bindings;

  const closeChannels = (args: unknown[]) => {
    for (const arg of args) {
      if (arg instanceof MockChannel) arg.close();
    }
  };
  const abortError = (signal: AbortSignal) => signal.reason ?? new DOMException("The operation was aborted.", "AbortError");
  const callWith = async <T>(method: string, args: unknown[], options?: CallOptions): Promise<T> => {
    const signal = options?.signal;
    if (signal?.aborted) {
      closeChannels(args);
      throw abortError(signal);
    }
    if (!Object.hasOwn(handlers, method)) throw new Error(`mock: ${method} not implemented`);
    const handler = handlers[method as keyof typeof handlers] as (...args: unknown[]) => Promise<unknown>;
    const pending = handler(...args).then((result) => structuredClone(result) as T);
    if (!signal) return pending;
    return await new Promise<T>((resolve, reject) => {
      const onAbort = () => {
        closeChannels(args);
        reject(abortError(signal));
      };
      signal.addEventListener("abort", onAbort, { once: true });
      pending.then(
        (value) => { signal.removeEventListener("abort", onAbort); resolve(value); },
        (err) => { signal.removeEventListener("abort", onAbort); reject(err); },
      );
    });
  };

  return {
    call<T>(method: string, ...args: unknown[]): Promise<T> {
      return callWith<T>(method, args);
    },
    callWith,
    channel: <T>(onmessage?: (value: T) => void) => new MockChannel<T>(onmessage),
    source: <T>() => new MockSource<T>(),
    on: () => () => {}, once: () => () => {}, platform: "darwin", windowId: 1, version: "mock", locale: mockLocale, dir: "ltr",
    // mygo 0.8: the runtime tells whether the hosting window is drawn active.
    windowActive: true,
    preferences: { accent: null, reduceMotion: matchMedia("(prefers-reduced-motion: reduce)").matches, reduceTransparency: false, highContrast: false, textScale: 1 },
    window: {
      minimize: async () => {}, maximize: async () => {}, unmaximize: async () => {}, toggleMaximize: async () => {},
      isMaximized: async () => false, isMinimized: async () => false,
      toggleFullScreen: async () => {}, setFullScreen: async () => {}, isFullScreen: async () => false,
      close: async () => {}, setTitle: async () => {},
      focus: async () => {}, isFocused: async () => true,
      setSize: async () => {}, setPosition: async () => {}, center: async () => {},
      setAlwaysOnTop: async () => {}, isAlwaysOnTop: async () => false,
      getBounds: async () => ({ x: 0, y: 0, width: 1000, height: 700 }),
    },
  };
}

if (!("mygo" in globalThis) && new URLSearchParams(location.search).has("mock")) {
  window.mygo = createRuntime();
}
