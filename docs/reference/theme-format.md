# The theme format

A theme is one file of named colours that changes how the macOS app looks:
its surfaces, text, status colours, corner radii and, if you want, the
terminal palette and the colours of highlighted code. A package carries it,
the same way a package carries widgets. Nothing in a theme runs.

See [Themes come from packages](../how-it-works/themes-come-from-packages.md)
for where to put your own and how it reaches the app.

## Where a theme lives

A package names a folder in its `package.yml`:

```yaml
themes: themes
```

Each `.yml` file directly inside that folder is one theme, named
`<package>/<file name without .yml>`. A sub-folder is ignored, a file with
another extension is ignored, and a link is refused: a theme has to stay
inside its package.

## A whole theme

```yaml
# An example theme a package carries: a cool blue-grey dark look.
format: 1
name: harbor
title: Harbor
summary: Blue-grey surfaces, pale text and a sea-green accent
appearance: dark
colors:
  # Surfaces, from the back to the front.
  content: "#111A24"
  sidebar: "#0C141C"
  surface: "#1A2633"
  inset: "#0A1118"
  glass: "#111A2480"
  # Text.
  ink: "#F2F6FA"
  text: "#CAD5E0"
  muted: "#8B9BAD"
  # Tints laid over a surface.
  hover: "#CFE4FF0A"
  selection: "#CFE4FF17"
  active: "#CFE4FF21"
  stripe: "#CFE4FF06"
  band: "#00000029"
  skeleton: "#CFE4FF12"
  divider: "#CFE4FF12"
  stroke: "#CFE4FF24"
  shade: "#000000"
  # Accent.
  accent: "#4FD1B5"
  on_accent: "#0A1118"
  link: "#7CC4FF"
  # Status.
  success: "#4FD18B"
  warning: "#F5A65B"
  danger: "#FF7A85"
  caution: "#F2CC60"
  info: "#5AA9F0"
  special: "#B39DFF"
  code: "#F6D58E"
  danger_fill: "#C93A47"
  on_danger: "#FFFFFF"
  # The wallpaper behind Home.
  wallpaper_dim: "#000000"
  on_wallpaper: "#FFFFFF"
  wallpaper_top: "#1F3A52"
  wallpaper_bottom: "#0A1118"
radii:
  control: 6
  card: 14
terminal:
  foreground: "#CAD5E0"
  background: "#111A24"
  cursor: "#4FD1B5"
  selection: "#27405A"
  ansi:
    - "#1A2633"
    - "#FF7A85"
    - "#4FD18B"
    - "#F2CC60"
    - "#5AA9F0"
    - "#B39DFF"
    - "#4FD1B5"
    - "#CAD5E0"
    - "#5F7186"
    - "#FFA3AB"
    - "#86E3B0"
    - "#F8DE8E"
    - "#8EC5F7"
    - "#CDBEFF"
    - "#8AE3D0"
    - "#F2F6FA"
```

## The keys

| Key | Required | What it is |
| --- | --- | --- |
| `format` | yes | The shape of this file. This CLI reads `1`. |
| `name` | yes | Lower-case letters, digits and dashes, starting with a letter. It must match the file name. |
| `title` | yes | The name the app shows, at most 40 characters. |
| `summary` | no | One line under the title. |
| `appearance` | yes | `dark` or `light`. It decides how the app draws what a theme has no token for: native controls and frosted materials. |
| `colors` | yes | Every colour token below. |
| `radii` | no | Any of the corner radii below. One left out keeps its default. |
| `terminal` | no | The terminal palette, whole. |
| `syntax` | no | The colours of highlighted code, whole. |

Any other key is a problem. So is a key written twice.

A colour is a quoted string, `"#RRGGBB"` or `"#RRGGBBAA"`, in either
case, with the alpha last. Quote it: an unquoted `#` starts a YAML
comment.

## What the format holds

This part is what `devmachine themes schema` prints.

<!-- printed by `devmachine themes schema`: start -->
Theme format **1**. A colour is written #RRGGBB or #RRGGBBAA; appearance is `dark` or `light`.

### Colours

Every one is required.

| Token | What it colours | Alpha |
| --- | --- | --- |
| `content` | the center of the window | none: it must be opaque |
| `sidebar` | the sidebars | none: it must be opaque |
| `surface` | a raised card or composer | none: it must be opaque |
| `inset` | a recessed area such as a code block | none: it must be opaque |
| `glass` | the tint over a frosted card | allowed |
| `ink` | the strongest text and the base of translucent overlays | allowed |
| `text` | body text | allowed |
| `muted` | secondary text | allowed |
| `hover` | the tint under the pointer | allowed |
| `selection` | the tint of a selected row | allowed |
| `active` | the tint of a pressed or current control | allowed |
| `stripe` | the tint of every other table row | allowed |
| `band` | the tint that sets one area apart from the next | allowed |
| `skeleton` | the tint of a placeholder while content loads | allowed |
| `divider` | a hairline between areas | allowed |
| `stroke` | the edge of a card or field | allowed |
| `shade` | shadows and scrims | allowed |
| `accent` | the primary action and selected controls | none: it must be opaque |
| `on_accent` | text on the accent | allowed |
| `link` | links and file accents | allowed |
| `success` | status: it worked | allowed |
| `warning` | status: it needs attention | allowed |
| `danger` | status: it failed, or it removes something | allowed |
| `caution` | status: pending or changed | allowed |
| `info` | status: running or informative | allowed |
| `special` | status: merged, and other marks that are none of the above | allowed |
| `code` | inline code | allowed |
| `danger_fill` | a destructive button | none: it must be opaque |
| `on_danger` | text on a destructive button | allowed |
| `wallpaper_dim` | laid over Home's wallpaper | allowed |
| `on_wallpaper` | text drawn straight on the wallpaper | allowed |
| `wallpaper_top` | the top of the gradient shown when there is no photo | none: it must be opaque |
| `wallpaper_bottom` | the bottom of the gradient shown when there is no photo | none: it must be opaque |

### Radii

Optional, each from 0 to 40 points.

| Radius | Default |
| --- | --- |
| `terminal` | 4 |
| `key_cap` | 5 |
| `row` | 6 |
| `control` | 7 |
| `tile` | 8 |
| `pill` | 10 |
| `toast` | 12 |
| `panel` | 14 |
| `card` | 16 |
| `bubble` | 20 |

### Terminal

Optional; given whole or not at all: `foreground`, `background`, `cursor`, `selection`, and `ansi`, a list of 16 colours.

### Syntax

Optional; given whole or not at all: `text`, `comment`, `keyword`, `string`, `number`, `type`, `function`, `variable`, `constant`.

### Contrast

| Foreground | Background | At least |
| --- | --- | --- |
| `text` | `content` | 4.5 |
| `text` | `sidebar` | 4.5 |
| `text` | `surface` | 4.5 |
| `text` | `inset` | 4.5 |
| `ink` | `content` | 4.5 |
| `ink` | `sidebar` | 4.5 |
| `ink` | `surface` | 4.5 |
| `muted` | `content` | 4.5 |
| `muted` | `sidebar` | 4.5 |
| `muted` | `surface` | 4.5 |
| `link` | `content` | 4.5 |
| `on_accent` | `accent` | 4.5 |
| `on_danger` | `danger_fill` | 4.5 |
| `terminal.foreground` | `terminal.background` | 4.5 |
| `success` | `content` | 3 |
| `warning` | `content` | 3 |
| `danger` | `content` | 3 |
| `caution` | `content` | 3 |
| `info` | `content` | 3 |
| `special` | `content` | 3 |
| `code` | `content` | 3 |
<!-- printed by `devmachine themes schema`: end -->

The 16 `ansi` colours are in the usual order: black, red, green, yellow,
blue, magenta, cyan, white, then the bright version of each.

The `syntax` keys colour code this way: `text` anything not named below,
`comment` comments, `keyword` keywords, `string` strings, `number`
numbers, `type` types and built-ins, `function` function and section
names, `variable` variables, attributes and tags, `constant` literals
and symbols.

## Why contrast is a rule

A theme that makes text unreadable also hides the setting that would undo
it. So the pairs above are checked with the WCAG 2 contrast ratio, and a
theme under the minimum is refused. `4.5` is the AA level for body text;
`3` is the level for a status colour, which is drawn as an icon, a dot or
a short label. A translucent foreground is laid over its background first,
then measured. A background is always opaque, which is why `content`,
`sidebar`, `surface`, `inset`, `accent`, `danger_fill`, the two
wallpaper colours and `terminal.background` take no alpha.

## The rules and what each one says

`devmachine themes validate` reports every problem at once, each as
`path:line: message`. A missing top-level key has no line.

| The rule | What it says |
| --- | --- |
| the file is not a mapping | `a theme is a mapping: it starts with format: 1` |
| a key the format lacks | `unknown key "font": a theme takes format, name, title, …` |
| a key written twice | `title is written twice` |
| `format` missing or not 1 | `format is missing: write format: 1`, `format is 2: this CLI reads 1` |
| `name` missing, misshapen or unlike the file | `name is missing: write name: harbor`, `name "Harbor_1" must be lower-case letters, digits and dashes, starting with a letter`, `name is "dock" but the file is harbor.yml: they must match` |
| `title` missing, empty or too long | `title is missing: it is the name the app shows`, `title is 41 characters long: keep it to 40` |
| `appearance` missing or unknown | `appearance is "dim": write dark or light` |
| `colors` missing or lacking a token | `colors is missing: a theme gives every colour token`, `colors lacks muted, link: a theme gives every colour token` |
| a token the format lacks | ``unknown key "shadow": `devmachine themes schema` lists every colour token`` |
| a value that is not a colour | `link is "blue": write it as "#RRGGBB" or "#RRGGBBAA"` |
| alpha on a background | `content must be opaque, since other things are drawn on it: write it as "#RRGGBB"` |
| a radius that is not a number, or out of range | `radius control is "round": write a number of points`, `radius control is 41: keep it from 0 to 40` |
| `terminal` or `syntax` given in part | `terminal lacks cursor: give the whole block or leave it out`, `syntax lacks comment, keyword: give the whole block or leave it out` |
| `ansi` not 16 long | `terminal.ansi is 15 long: list exactly 16 colours, the 8 normal ones then the 8 bright ones` |
| a pair that is hard to read | `muted on content has a contrast of 2.1: keep it at 4.5 or more so it stays readable` |
| the themes folder is wrong | `the themes folder is not there`, `the themes folder must be a real folder, not a link or a file`, `the themes folder holds no .yml theme` |
| a theme that is a link | `a theme must not be a link: it has to stay inside its package` |

## What the commands print

`devmachine themes list --format json`:

```json
{
  "format": 1,
  "packages_release": "v40",
  "themes": [
    {
      "name": "acme-look/harbor",
      "package": "acme-look",
      "theme": "harbor",
      "title": "Harbor",
      "summary": "Blue-grey surfaces, pale text and a sea-green accent",
      "origin": "local",
      "trust": "local",
      "version": "",
      "path": "/Users/alice/.config/devmachine/packages/acme-look/themes/harbor.yml",
      "appearance": "dark",
      "colors": {"content": "#111A24", "glass": "#111A2480", "…": "…"},
      "radii": {"terminal": 4, "key_cap": 5, "row": 6, "control": 6, "tile": 8,
                "pill": 10, "toast": 12, "panel": 14, "card": 14, "bubble": 20},
      "terminal": {"foreground": "#CAD5E0", "background": "#111A24",
                   "cursor": "#4FD1B5", "selection": "#27405A", "ansi": ["#1A2633", "…"]},
      "syntax": null
    }
  ],
  "problems": [
    {"path": "/Users/alice/.config/devmachine/packages/acme-look/themes/dock.yml",
     "line": 6, "message": "appearance is \"dim\": write dark or light"}
  ]
}
```

- `format` is the theme format the CLI reads.
- `origin` is `release` or `local`; `trust` is `official`, `local`
  or `third-party` (a package of yours that was fetched from a git
  address). `version` is the packages release for a release theme and
  empty otherwise.
- `colors` holds every token. A colour is printed in upper case, with six
  digits when it is opaque and eight otherwise.
- `radii` holds all ten, the defaults filled in.
- `terminal` and `syntax` are `null` when the theme leaves them out.
- `themes` is sorted by name. `themes` and `problems` are never
  `null`. A problem with no line has no `line` key.

`devmachine themes schema --json` prints the format itself: `format`,
`appearances`, `name_pattern`, `color_syntax`, `colors` (each with
`name`, `summary` and `opaque`), `radii` (each with `name` and
`default`), `radius_range`, `terminal` (`colors` and the length of
`ansi`), `syntax` and `contrast` (each with `foreground`,
`background` and `minimum`; a terminal colour is written
`terminal.foreground`).

`devmachine themes validate --format json` prints `ok`, `checked` (the
paths), `themes` (each one that passed, with `path` and `name`) and
`problems`.
