import * as React from "react";
import { RefreshCw } from "lucide-react";
import type { SystemDataBucket, SystemDataSummary } from "../../mygo";
import { errText, toast } from "../../shared";
import { Button } from "../../ui/components/button";
import { Collapse } from "../../ui/motion/Collapse";
import type { DictKey, useT } from "../../ui/i18n-react";
import type { AISpaceFilter } from "../aispace/entry";
import type { ProcessTab } from "../process/format";
import { fmtMem } from "./format";

type T = ReturnType<typeof useT>;
type Tier = "safe" | "review" | "info";

interface Props {
  summary: SystemDataSummary | null;
  loading: boolean;
  error?: unknown;
  onRefresh: () => void;
  onClean: (focusGroup?: string) => void;
  onAISpace: (focusFilter?: AISpaceFilter) => void;
  onProcess: (tab: ProcessTab) => void;
  t: T;
}

const SNAPSHOT_CMD = "tmutil thinlocalsnapshots / 10000000000 4";

function bucketTier(id: string): Tier {
  if (id === "containers" || id === "xcode" || id === "caches") return "safe";
  if (id === "ai" || id === "appData") return "review";
  return "info";
}

function tierColor(tier: Tier): string {
  if (tier === "safe") return "var(--accent)";
  if (tier === "review") return "var(--seg-app)";
  return "var(--seg-compressed)";
}

function cleanGroupFor(bucketId: string): string | undefined {
  if (bucketId === "containers" || bucketId === "xcode") return "dev";
  if (bucketId === "caches") return "apps";
  return undefined;
}

export function SystemDataCard({ summary, loading, error, onRefresh, onClean, onAISpace, onProcess, t }: Props) {
  const [snapOpen, setSnapOpen] = React.useState(false);
  const [copied, setCopied] = React.useState(false);
  const copyTimerRef = React.useRef<number | undefined>(undefined);
  React.useEffect(() => () => window.clearTimeout(copyTimerRef.current), []);

  if (!summary && !loading && !error) return null;
  if (summary && !summary.supported) return null;

  const buckets = summary?.buckets ?? [];
  const total = summary?.total ?? 0;

  const actionFor = (b: SystemDataBucket): (() => void) | null => {
    switch (b.action) {
      case "clean":
        return () => onClean(cleanGroupFor(b.id));
      case "aispace":
        return () => onAISpace(b.id === "ai" ? "models" : "all");
      case "process-disk":
        return () => onProcess("disk");
      case "process-mem":
        return () => onProcess("mem");
      default:
        return null;
    }
  };

  const copySnapshotCmd = () => {
    const done = () => {
      setCopied(true);
      window.clearTimeout(copyTimerRef.current);
      copyTimerRef.current = window.setTimeout(() => setCopied(false), 1600);
      toast(t("status.sysdata.copied"));
    };
    const clip = typeof navigator !== "undefined" ? navigator.clipboard : undefined;
    if (clip?.writeText) {
      void clip.writeText(SNAPSHOT_CMD).then(done, () => toast(t("status.error"), "err"));
      return;
    }
    done();
  };

  // 计算顶部概览堆叠条的百分比段（仅统计有字节占比的桶）。
  let offsetPct = 0;
  const segments = total > 0
    ? buckets
      .filter((b) => b.bytes > 0)
      .map((b) => {
        const w = (b.bytes / total) * 100;
        const left = offsetPct;
        offsetPct += w;
        return { id: b.id, left, width: w, color: tierColor(bucketTier(b.id)) };
      })
    : [];

  return (
    <section className="st-listcard st-sysdata cz-fade-in" aria-label={t("status.sysdata.title")}>
      <div className="st-list-head st-sysdata-head">
        <div className="st-sysdata-title">
          <h2>{t("status.sysdata.title")}</h2>
          <p className="muted small">
            {summary && total > 0
              ? `${t("status.sysdata.total", { size: fmtMem(total) })} · ${t("status.sysdata.subtitle")}`
              : t("status.sysdata.subtitle")}
          </p>
        </div>
        <Button variant="ghost" size="sm" disabled={loading} onClick={onRefresh} aria-label={t("fs.rescan")}>
          <RefreshCw className={loading ? "h-4 w-4 animate-spin" : "h-4 w-4"} />
        </Button>
      </div>

      {segments.length > 0 && (
        <div className="st-sysdata-overview" aria-hidden="true">
          <div className="st-sysdata-stack">
            {segments.map((seg) => (
              <i
                key={seg.id}
                style={{
                  transform: `translateX(${seg.left}%) scaleX(${seg.width / 100})`,
                  background: seg.color,
                }}
              />
            ))}
          </div>
        </div>
      )}

      <Collapse open={!!error}>
        {error ? (
          <div className="st-sysdata-err" role="alert">
            <span>{errText(error)}</span>
            <Button variant="ghost" size="sm" disabled={loading} onClick={onRefresh}>
              {t("btn.retry")}
            </Button>
          </div>
        ) : <div />}
      </Collapse>

      {!summary && loading ? (
        <div className="st-sysdata-empty muted small">{t("status.sysdata.loading")}</div>
      ) : buckets.length === 0 ? (
        !error && <div className="st-sysdata-empty muted small">{t("status.sysdata.empty")}</div>
      ) : (
        <ul className="st-sysdata-list">
          {buckets.map((b, idx) => {
            const labelKey = `status.sysdata.bucket.${b.id}` as DictKey;
            const actionKey = b.action ? (`status.sysdata.action.${b.action}` as DictKey) : null;
            const onAction = actionFor(b);
            const tier = bucketTier(b.id);
            const color = tierColor(tier);
            const pct = b.bytes > 0 && total > 0 ? Math.max(4, Math.min(100, Math.round((b.bytes / total) * 100))) : 0;
            const metric = b.bytes > 0
              ? fmtMem(b.bytes)
              : t("status.sysdata.snapshotsCount", { n: b.count ?? 0 });
            const isSnapshots = b.id === "snapshots";
            return (
              <li
                key={b.id}
                className="st-sysdata-item cz-enter"
                style={{ "--cz-i": Math.min(idx, 6), "--cz-step": "40ms" } as React.CSSProperties}
              >
                <div className="st-sysdata-row">
                  <div className="st-sysdata-main">
                    <div className="st-sysdata-meta">
                      <i className="st-sysdata-dot" style={{ background: color }} aria-hidden="true" />
                      <span className="st-sysdata-name">{t(labelKey)}</span>
                      {isSnapshots && (
                        <span className="st-sysdata-tip muted small">{t("status.sysdata.snapshotsTip")}</span>
                      )}
                    </div>
                    {pct > 0 && (
                      <div className="st-sysdata-track" aria-hidden="true">
                        <i
                          className="st-sysdata-bar"
                          style={{
                            "--bar-scale": pct / 100,
                            "--bar-delay": `${Math.min(idx, 6) * 45}ms`,
                            background: color,
                          } as React.CSSProperties}
                        />
                      </div>
                    )}
                  </div>
                  <span className="st-sysdata-val num">{metric}</span>
                  <span className="st-sysdata-act">
                    {onAction && actionKey ? (
                      <button type="button" className="btn ghost small st-sysdata-go" onClick={onAction}>
                        <span>{t(actionKey)}</span>
                        <span className="st-sysdata-arrow" aria-hidden="true">›</span>
                      </button>
                    ) : isSnapshots ? (
                      <button
                        type="button"
                        className="btn ghost small st-sysdata-go"
                        aria-expanded={snapOpen}
                        onClick={() => setSnapOpen((v) => !v)}
                      >
                        <span>{t("status.sysdata.snapshotsHow")}</span>
                        <svg
                          className={snapOpen ? "st-sysdata-chev open" : "st-sysdata-chev"}
                          viewBox="0 0 24 24"
                          width="13"
                          height="13"
                          fill="none"
                          stroke="currentColor"
                          strokeWidth="2"
                          strokeLinecap="round"
                          strokeLinejoin="round"
                          aria-hidden="true"
                        >
                          <path d="m9 6 6 6-6 6" />
                        </svg>
                      </button>
                    ) : null}
                  </span>
                </div>
                {isSnapshots && (
                  <Collapse open={snapOpen}>
                    <div className="st-sysdata-guide">
                      <p className="muted small">{t("status.sysdata.snapshotsExplain")}</p>
                      <div className="st-sysdata-cmd">
                        <code>{SNAPSHOT_CMD}</code>
                        <Button variant="ghost" size="sm" onClick={copySnapshotCmd}>
                          {copied ? (
                            <>
                              <svg className="cz-check" viewBox="0 0 14 14" aria-hidden="true">
                                <path d="M2.5 7.5 5.5 10.5 11.5 3.5" />
                              </svg>
                              {t("status.sysdata.copied")}
                            </>
                          ) : t("status.sysdata.copyCmd")}
                        </Button>
                      </div>
                    </div>
                  </Collapse>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}
