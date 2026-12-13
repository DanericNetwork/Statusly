// A monitor's recent response times as a line, scaled to its own range
// or to a fixed domain.
// Plain SVG with no animation; it is left out in low-power mode.
export function Sparkline({
  values,
  domain,
  className,
}: {
  values: readonly number[];
  domain?: readonly [number, number];
  className?: string;
}) {
  const [min, max] = domain ?? [Math.min(...values), Math.max(...values)];
  const span = max - min || 1;
  const step = 100 / (values.length - 1);
  const points = values.map((v, i) => `${(i * step).toFixed(2)},${(30 - ((v - min) / span) * 28 - 1).toFixed(2)}`).join(" ");
  return (
    <svg className={className} viewBox="0 0 100 30" preserveAspectRatio="none" aria-hidden data-testid="sparkline">
      <polyline points={points} fill="none" stroke="currentColor" strokeWidth="2" vectorEffect="non-scaling-stroke" />
    </svg>
  );
}
