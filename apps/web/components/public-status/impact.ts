import type { Impact } from "@/lib/incidents";

// The colours of an incident's impact on a public page: those of the
// banner it brings about (amber for minor and major, red for critical), so
// a notice and the banner above it agree. An incident without impact is
// neutral.
export const IMPACT_TONES: Record<Impact, { text: string; border: string; dot: string }> = {
  none: { text: "text-muted-foreground", border: "border-l-muted-foreground/50", dot: "bg-muted-foreground/50" },
  minor: { text: "text-warning", border: "border-l-warning", dot: "bg-warning" },
  major: { text: "text-warning", border: "border-l-warning", dot: "bg-warning" },
  critical: { text: "text-destructive", border: "border-l-destructive", dot: "bg-destructive" },
};
