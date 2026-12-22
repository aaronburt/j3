import { useEffect, useState } from "react";
import { ApiError, getTimeZone, putTimeZone, type TimeZoneJSON } from "./api";
import { browserZone, setUserZone } from "./goalSchedule";
import { Card, inputClass } from "./ui";

export function TimeZoneCard() {
  const [zone, setZone] = useState<TimeZoneJSON | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    getTimeZone().then(setZone, () => setError("Could not load the time zone."));
  }, []);

  const pick = (choice: string) => {
    setError("");
    putTimeZone({ choice }).then(
      (next) => {
        setUserZone(next.zone);
        setZone(next);
      },
      (err: unknown) => setError(err instanceof ApiError ? err.message : "Could not save the time zone."),
    );
  };

  const zones = [...new Set(["UTC", ...Intl.supportedValuesOf("timeZone"), ...(zone?.choice ? [zone.choice] : [])])];

  return (
    <Card className="min-w-0 flex-1 basis-full sm:basis-[360px]">
      <div className="px-4 py-3.5 font-bold">Time zone</div>
      <div className="px-4 pb-3 text-xs text-muted">
        Times you give in chats, goals and scheduled jobs are read in this zone. Changing it does not move schedules already saved.
      </div>
      <div className="flex flex-col gap-2 px-4 pb-4">
        <select aria-label="Time zone" disabled={!zone} value={zone?.choice ?? ""} onChange={(e) => pick(e.target.value)} className={inputClass}>
          <option value="">Automatic ({zone?.detected || browserZone()})</option>
          {zones.map((z) => (
            <option key={z} value={z}>
              {z}
            </option>
          ))}
        </select>
        {error && (
          <div role="alert" className="text-xs text-err">
            {error}
          </div>
        )}
      </div>
    </Card>
  );
}
