// Statusly's pulse line on its own, in the current text colour. The app icon
// (app/icon.svg) draws the same line on a tile.
export function Logo({ className }: { className?: string }) {
  return (
    <svg viewBox="78 158 356 212" aria-hidden className={className}>
      <path
        d="M96 272h76l40-96 64 176 40-112 24 32h76"
        fill="none"
        stroke="currentColor"
        strokeWidth="32"
        strokeLinecap="square"
        strokeLinejoin="miter"
      />
    </svg>
  );
}
