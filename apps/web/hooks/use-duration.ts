import { useFormatter } from "next-intl";

const UNITS = [
  [86_400, "day"],
  [3_600, "hour"],
  [60, "minute"],
  [1, "second"],
] as const;

// A length of time as its two largest units, such as "2h 5m".
export function useDuration(): (ms: number) => string {
  const format = useFormatter();
  return (ms) => {
    let left = Math.max(0, Math.round(ms / 1000));
    const parts: string[] = [];
    for (const [seconds, unit] of UNITS) {
      const n = Math.floor(left / seconds);
      if (parts.length > 0 || n > 0 || seconds === 1) {
        parts.push(format.number(n, { style: "unit", unit, unitDisplay: "narrow" }));
        left -= n * seconds;
      }
      if (parts.length === 2) break;
    }
    return parts.join(" ");
  };
}
