import type { ComponentType } from "react";

import type { PublicStatusPage } from "@/lib/public-status";
import type { StatusPageStyle } from "@/lib/status-pages";

import { BarsStyle } from "./bars";
import { CardsStyle } from "./cards";
import { ListStyle } from "./list";

export type StyleProps = { page: PublicStatusPage };

export type StyleDef = { View: ComponentType<StyleProps> };

// One component per style, each taking the same public data. A style the
// backend allows but the web app has no component for isn't offered in the
// editor, and shows as the default. Each one here needs its name and
// description under StatusPageEditor.styles in the message files.
const STYLES = {
  bars: { View: BarsStyle },
  list: { View: ListStyle },
  cards: { View: CardsStyle },
} satisfies Partial<Record<StatusPageStyle, StyleDef>>;

export type AvailableStyle = keyof typeof STYLES;

// The styles the editor offers, the default first.
export const AVAILABLE_STYLES = Object.keys(STYLES) as AvailableStyle[];

export function pageStyle(style: string): StyleDef {
  return STYLES[style as AvailableStyle] ?? STYLES.bars;
}
