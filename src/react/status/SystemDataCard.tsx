import type { SystemDataSummary } from "../../mygo";
import { RefreshCw } from "lucide-react";
import { Button } from "../../ui/components/button";
import type { DictKey } from "../../ui/i18n-react";
import type { ProcessTab } from "../process/format";
import { fmtMem } from "./format";
import type { useT } from "../../ui/i18n-react";

type T = ReturnType<typeof useT>;

interface Props {
  summary: SystemDataSummary | null;
  loading: boolean;
  onRefresh: () => void;
  onClean: () => void;
  onAISpace: () => void;
  onProcess: (tab: ProcessTab) => void;
  t: T;
}

export function SystemDataCard({ summary, loading, onRefresh, onClean, onAISpace, onProcess, t }: Props) {
  if (!summary && !loading) return null;
  if (summary && !summary.supported) return null;

  const buckets = summary?.buckets ?? [];
  const total = summary?.total ?? 0;

  const actionFor = (action: string | undefined): (() => void) | null => {
    switch (action) {
      case "clean":
        return onClean;
      case "aispace":
        return onAISpace;
      case "process-disk":
        return () => onProcess("disk");
      case "process-mem":
        return () => onProcess("mem");
      default:
        return null;
    }
  };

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

      {!summary && loading ? (
        <div className="st-sysdata-empty muted small">{t("status.sysdata.loading")}</div>
      ) : buckets.length === 0 ? (
        <div className="st-sysdata-empty muted small">{t("status.sysdata.empty")}</div>
      ) : (
        <ul className="st-sysdata-list">
          {buckets.map((b) => {
            const labelKey = `status.sysdata.bucket.${b.id}` as DictKey;
            const actionKey = b.action ? (`status.sysdata.action.${b.action}` as DictKey) : null;
            const onAction = actionFor(b.action);
            const pct = b.bytes > 0 && total > 0 ? Math.max(4, Math.min(100, Math.round((b.bytes / total) * 100))) : 0;
            const metric = b.bytes > 0
              ? fmtMem(b.bytes)
              : t("status.sysdata.snapshotsCount", { n: b.count ?? 0 });
            return (
              <li key={b.id} className="st-sysdata-row">
                <div className="st-sysdata-main">
                  <div className="st-sysdata-meta">
                    <span className="st-sysdata-name">{t(labelKey)}</span>
                    {b.id === "snapshots" && (
                      <span className="st-sysdata-tip muted small">{t("status.sysdata.snapshotsTip")}</span>
                    )}
                  </div>
                  {pct > 0 && (
                    <div className="st-sysdata-track" aria-hidden="true">
                      <i style={{ transform: `scaleX(${pct / 100})` }} />
                    </div>
                  )}
                </div>
                <span className="st-sysdata-val num">{metric}</span>
                <span className="st-sysdata-act">
                  {onAction && actionKey && (
                    <button type="button" className="btn ghost small" onClick={onAction}>
                      {t(actionKey)}
                    </button>
                  )}
                </span>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}
