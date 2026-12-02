import * as React from "react";
import type { TrashReminderConfig, TrashReminderState } from "../../mygo";
import { Checkbox } from "../../ui/components/checkbox";
import { useT } from "../../ui/i18n-react";

export function TrashReminderControls({ state, busy, onChange, highlighted }: {
  state: TrashReminderState;
  busy: boolean;
  onChange: (config: TrashReminderConfig) => void;
  highlighted?: boolean;
}) {
  const t = useT();
  if (!state.supported) return null;
  const { config } = state;
  return <section className="settings-section" id="settings-trash">
    <h2>{t("settings.trash.title")}</h2>
    <div className={highlighted ? "setting-block card settings-hl" : "setting-block card"}>
      <div className="setting-row setting-stack">
        <label className="check">
          <Checkbox checked={config.enabled} disabled={busy}
            onCheckedChange={(v) => onChange({ ...config, enabled: v === true })} />
          <span>{t("settings.trash.enabled")}</span>
        </label>
        <p className="muted small">{t("settings.trash.note")}</p>
        {!state.fda && <p className="muted small">{t("settings.trash.permission")}</p>}
      </div>
      {/* 只有此刻接着带刘海的屏幕时才有这一项；提醒关着时照原样显示，不能改。 */}
      {state.notch && <div className="setting-row setting-stack">
        <label className="check">
          <Checkbox id="trash-island" checked={config.island} disabled={busy || !config.enabled}
            onCheckedChange={(v) => onChange({ ...config, island: v === true })} />
          <span>{t("settings.trash.island")}</span>
        </label>
        <p className="muted small">{t("settings.trash.islandNote")}</p>
      </div>}
      <div className="setting-row">
        <label className="setting-label" htmlFor="trash-threshold">{t("settings.trash.threshold")}</label>
        <select id="trash-threshold" className="select" value={config.thresholdGB} disabled={busy || !config.enabled}
          onChange={(e) => onChange({ ...config, thresholdGB: Number(e.target.value) })}>
          {[1, 2, 5, 10].map((n) => <option key={n} value={n}>{n} GB</option>)}
        </select>
      </div>
    </div>
  </section>;
}
