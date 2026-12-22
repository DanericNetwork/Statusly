# Styling a status page with CSS

Every public status page has classes, attributes and CSS variables made for custom CSS to target. They are a public contract: Statusly keeps them working from release to release. Renaming or removing one is a breaking change, and the release notes say so. Statusly never uses them for its own styling, so overriding them affects only what you write.

Target only what this page lists. Everything else in the markup can change in any release: the Tailwind utility classes (`flex`, `bg-card` and so on), the element types and the nesting.

* [Adding CSS to a page](#adding-css-to-a-page)
* [Theme variables](#theme-variables)
* [Classes](#classes)
* [State attributes](#state-attributes)
* [Examples](#examples)

## Adding CSS to a page

Open the page in the status page editor and go to the **Custom CSS** tab. The preview next to it applies the CSS as you type; save to publish it. Each page has its own CSS: it applies to that page only, in all three styles and on its history page. Anyone who can edit status pages can change it.

* **How it is served.** The CSS is a stylesheet of its own, at `/api/public/status/<slug>/custom.css?v=<version>`, loaded after the built-in styles, so a rule as specific as a built-in one wins. It is never inlined into the page's HTML. The version changes with the CSS, so browsers and CDNs pick up a change right away.
* **Limits.** At most 64 KB. Saving refuses CSS that contains `</style`, and an `@import` of anything but an `https://` address.
* **Other sites.** The public page's Content-Security-Policy lets the CSS load stylesheets, images and fonts from this Statusly only, so it can't pull in trackers or fonts from elsewhere. An `@import` of Google Fonts, for example, is blocked. To allow it, turn on **Allow external images and fonts** on the same tab: the policy then also allows any `https:` address. Mind the GDPR: a font from Google Fonts sends every visitor's IP address to Google, which may need their consent. Self-hosting the font avoids that.
* **The preview.** The preview sits inside the app, so it scopes the CSS to the preview: rules for `html`, `body` or `:root` don't show there, while they do on the public page. Rules for `.sl-page` and the other hooks below show in both. The preview doesn't apply the Content-Security-Policy, so an external font shows there either way.

## Theme variables

The page's root, `.sl-page`, sets these variables. The built-in styles take every colour, the corner radius and the font from them. Override a variable on `.sl-page` and the whole page follows, in all three styles and on the history page.

| Variable | Default | Used for |
| --- | --- | --- |
| `--sl-up` | the theme's green | monitors that are up, days without failed checks |
| `--sl-down` | the theme's red | monitors that are down, mostly failed days, a major outage, critical incidents |
| `--sl-degraded` | the theme's amber | degraded monitors, days with some failed checks, a partial outage, minor and major incidents |
| `--sl-maintenance` | the theme's blue | monitors in maintenance, maintenance notices |
| `--sl-bg` | the theme's background | the page background |
| `--sl-fg` | the theme's text colour | text |
| `--sl-muted` | the theme's secondary text colour | secondary text: descriptions, times, uptime |
| `--sl-accent` | the page's accent colour, or the theme's | the bar at the top, the sparklines of the `cards` style, focus rings |
| `--sl-radius` | `0rem` (square) | the corners of the banner, notices, monitor lists, cards and tooltips |
| `--sl-font` | Geist | all text except numbers, which stay monospaced |

The defaults follow the page's theme, so they differ between light and dark. To set a colour for one theme only, use the [`data-theme`](#state-attributes) attribute. When the page's theme is `auto`, also match the visitor's system:

```css
.sl-page[data-theme="dark"] {
  --sl-up: #4ade80;
}

@media (prefers-color-scheme: dark) {
  .sl-page[data-theme="auto"] {
    --sl-up: #4ade80;
  }
}
```

Statusly's own rules sit in a [cascade layer](https://developer.mozilla.org/docs/Web/CSS/@layer), so a rule of yours wins over them however simple its selector, as long as your stylesheet does not put it in a layer of its own.

## Classes

The **On** column says where each class appears: in the `bars`, `list` and `cards` styles of the status page, and on the `history` page. Some elements only show when there is something to show; the **Shown** column says when.

| Class | On | Shown | What it is |
| --- | --- | --- | --- |
| `sl-page` | bars, list, cards, history | always | the root of the page; carries the theme variables and `data-style`, `data-theme` |
| `sl-accent-bar` | bars, list, cards, history | always | the thin bar in the accent colour at the top |
| `sl-container` | bars, list, cards, history | always | the centred column that holds everything below |
| `sl-toolbar` | bars, list, cards, history | always | the row with the update time and the language switcher |
| `sl-custom-header` | bars, list, cards, history | when the page has header HTML | the page's own header HTML, above `sl-header` |
| `sl-header` | bars, list, cards, history | always | the logo, title and description |
| `sl-logo` | bars, list, cards, history | when the page has a logo | the logo image |
| `sl-title` | bars, list, cards, history | always | the page's title |
| `sl-description` | bars, list, cards, history | when the page has a description | the page's description |
| `sl-footer` | bars, list, cards, history | when the page has footer HTML | the footer |
| `sl-custom-footer` | bars, list, cards, history | when the page has footer HTML | the page's own footer HTML, in `sl-footer` |
| `sl-banner` | bars, list, cards | always | the overall status; carries `data-status` |
| `sl-banner-icon` | bars, list, cards | always | the banner's icon |
| `sl-banner-text` | bars, list, cards | always | the banner's text |
| `sl-notices` | bars, list, cards | when there are open incidents or maintenance | the open incidents and maintenance |
| `sl-notice` | bars, list, cards, history | when there are incidents or maintenance | one incident or maintenance |
| `sl-incident` | bars, list, cards, history | when there are incidents | an incident (also `sl-notice`); carries `data-impact`, `data-state` |
| `sl-maintenance` | bars, list, cards, history | when there is maintenance | a maintenance (also `sl-notice`); carries `data-state` |
| `sl-notice-title` | bars, list, cards, history | with a notice | the notice's title |
| `sl-notice-state` | bars, list, cards, history | with a notice | the impact and status, or whether the maintenance is in progress, scheduled or completed |
| `sl-notice-time` | bars, list, cards, history | maintenance, and past incidents | when it runs or ran |
| `sl-notice-description` | bars, list, cards, history | maintenance with a description | the maintenance's description |
| `sl-notice-affects` | bars, list, cards, history | when it affects monitors | the monitors it affects |
| `sl-notice-update` | bars, list, cards, history | incidents | one update of an incident |
| `sl-groups` | bars, list, cards | when the page has monitors | all the groups |
| `sl-group` | bars, list, cards | when the page has monitors | one group |
| `sl-group-name` | bars, list, cards | when the group has a name | the group's name |
| `sl-monitors` | bars, list, cards | when the page has monitors | the monitors of a group: a list, or the grid of cards |
| `sl-monitor` | bars, list, cards | when the page has monitors | one monitor: a row, or a card; carries `data-status` |
| `sl-monitor-name` | bars, list, cards | when the page has monitors | the monitor's name |
| `sl-monitor-status` | cards | when the page has monitors | the monitor's status in words, with its dot |
| `sl-status-dot` | bars, list, cards | when the page has monitors | the monitor's status dot; carries `data-status` |
| `sl-incident-mark` | bars, list, cards | when an open incident affects the monitor | "Ongoing incident"; carries `data-impact` |
| `sl-maintenance-mark` | bars, list | when the monitor is in maintenance | "Under maintenance" |
| `sl-metrics` | bars | when the page has monitors | the uptime and response time of a row |
| `sl-uptime` | bars, list, cards | when the page shows uptime | the uptime percentage |
| `sl-latency` | bars, cards | when the page shows response times | the average response time |
| `sl-bar` | bars | when the page has monitors | the bar of a monitor's history |
| `sl-bar-days` | bars | when the page has monitors | the days of the bar, side by side |
| `sl-bar-day` | bars | when the page has monitors | one day; carries `data-status` |
| `sl-bar-tooltip` | bars | while pointing at a day | the day's date, down time, checks and incidents |
| `sl-bar-legend` | bars | when the page has monitors | "90 days ago" (the page's history) and "Today" under the bar |
| `sl-sparkline` | cards | when the page shows response times | the line of daily response times |
| `sl-empty` | bars, list, cards, history | when there is nothing to show | "No monitors on this page yet.", or the empty history |
| `sl-history-link` | bars, list, cards | always | the link to the history |
| `sl-history-page` | history | always | the root of the history page (also `sl-page`) |
| `sl-history-header` | history | always | the back link, title and description |
| `sl-history-back` | history | always | the link back to the status page |
| `sl-history-title` | history | always | the history's title |
| `sl-history-items` | history | when there is history | the past incidents and maintenance |
| `sl-history-pages` | history | when there is more than one page | the links to newer and older pages |

## State attributes

| Attribute | On | Values |
| --- | --- | --- |
| `data-style` | `.sl-page` | `bars`, `list`, `cards` |
| `data-theme` | `.sl-page` | `light`, `dark`, `auto` (follows the visitor's system) |
| `data-status` | `.sl-banner` | `operational`, `degraded`, `partial_outage`, `major_outage`, `unknown` |
| `data-status` | `.sl-monitor`, `.sl-status-dot` | `up`, `down`, `degraded`, `maintenance`, `pending` (not checked yet), `paused` |
| `data-status` | `.sl-bar-day` | `up` (every check up), `degraded` (at least half up), `down` (mostly down), `none` (no checks) |
| `data-impact` | `.sl-incident`, `.sl-incident-mark` | `none`, `minor`, `major`, `critical` |
| `data-state` | `.sl-incident` | `investigating`, `identified`, `monitoring`, `resolved` |
| `data-state` | `.sl-maintenance` | `active`, `scheduled`, `done` |

## Examples

### Brand colours

```css
.sl-page {
  --sl-accent: #7c3aed;
  --sl-down: #be123c;
  --sl-degraded: #c2410c;
}
```

### Hide the uptime percentages

```css
.sl-uptime {
  display: none;
}
```

### Compact rows

```css
.sl-page[data-style="bars"] .sl-monitor {
  padding-block: 0.5rem;
  gap: 0.375rem;
}

.sl-bar-days {
  height: 1rem;
}

.sl-bar-legend {
  display: none;
}
```

### A custom font

This one loads from Google Fonts, so it needs **Allow external images and fonts** on.

```css
@import url("https://fonts.googleapis.com/css2?family=Inter:wght@400;500&display=swap");

.sl-page {
  --sl-font: "Inter", sans-serif;
}
```

### Rounded corners

```css
.sl-page {
  --sl-radius: 0.75rem;
}
```

### Only down monitors stand out

```css
.sl-monitor:not([data-status="down"]) {
  opacity: 0.6;
}
```
