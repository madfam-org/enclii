---
name: Enclii
description: Coloured ASCII art on a monospace grid, for a platform named after the railway.
colors:
  night-ground: "#0b0e13"
  night-ink: "#e4efe9"
  night-soft: "#9fb2a9"
  night-wash: "#121821"
  night-rule: "#26313a"
  day-ground: "#f2f7f4"
  day-ink: "#0b1a14"
  day-soft: "#41534a"
  day-wash: "#e5efe9"
  day-rule: "#c3d3ca"
  steel-night: "#8a9ca6"
  steel-day: "#51635b"
  dim-night: "#5b6b74"
  dim-day: "#7f9288"
  cyan-night: "#39e0e0"
  cyan-day: "#008fa6"
  blue-night: "#5cabff"
  blue-day: "#1668f2"
  violet-night: "#b792ff"
  violet-day: "#7a45e6"
  moss-night: "#4fae6b"
  moss-day: "#3f8f52"
  gold-night: "#ffd166"
  gold-day: "#ad8200"
  lamp-green-night: "#00ff9d"
  lamp-green-day: "#009c62"
  lamp-amber-night: "#ffb347"
  lamp-amber-day: "#d67400"
  lamp-red-night: "#ff5c5c"
  lamp-red-day: "#e5283f"
  status-green-day: "#00794f"
  status-amber-day: "#a35200"
  status-red-day: "#c9283a"
typography:
  art:
    fontFamily: "ui-monospace, 'SF Mono', SFMono-Regular, Menlo, Consolas, 'Cascadia Mono', 'Liberation Mono', 'DejaVu Sans Mono', monospace"
    fontSize: "1.125rem"
    fontWeight: 700
    lineHeight: 1.2
  headline:
    fontFamily: "ui-monospace, 'SF Mono', SFMono-Regular, Menlo, Consolas, 'Cascadia Mono', 'Liberation Mono', 'DejaVu Sans Mono', monospace"
    fontSize: "1.625rem"
    fontWeight: 700
    lineHeight: 1.2
    letterSpacing: "-0.015em"
  body:
    fontFamily: "ui-monospace, 'SF Mono', SFMono-Regular, Menlo, Consolas, 'Cascadia Mono', 'Liberation Mono', 'DejaVu Sans Mono', monospace"
    fontSize: "1rem"
    fontWeight: 400
    lineHeight: 1.6
  label:
    fontFamily: "ui-monospace, 'SF Mono', SFMono-Regular, Menlo, Consolas, 'Cascadia Mono', 'Liberation Mono', 'DejaVu Sans Mono', monospace"
    fontSize: "0.875rem"
    fontWeight: 700
    lineHeight: 1.6
rounded:
  none: "0"
spacing:
  xs: "0.5rem"
  sm: "0.75rem"
  md: "1rem"
  lg: "1.5rem"
  xl: "2rem"
components:
  command-block:
    backgroundColor: "{colors.night-wash}"
    textColor: "{colors.night-ink}"
    rounded: "{rounded.none}"
    padding: "0.75rem 1rem"
  lit-lamp:
    backgroundColor: "{colors.lamp-green-night}"
    textColor: "{colors.night-ground}"
    rounded: "{rounded.none}"
---

# Design System: Enclii

This document describes Enclii's ASCII visual language as it ships today. It
is derived from the code, not from a plan. Surfaces that have adopted it:

- the pages the CLI serves at the end of `enclii login`
  (`packages/cli/internal/loginpage`);
- the wordmark `enclii version` prints on a terminal;
- the private snapshot `enclii ops capacity dashboard` writes;
- the dashboard (`apps/switchyard-ui`);
- Dispatch (`apps/admin-console`), always in the night scheme;
- the status page (`apps/status`);
- the landing page (`apps/landing`);
- the docs site (`apps/docs-site`), over the Docusaurus classic theme;
- the team invitation email (`apps/switchyard-api/internal/notifications`),
  always in the day scheme.

Sign-in itself happens on Janua's pages, which are not part of Enclii.

## Overview

**Creative North Star: "The Signal Box"**

Enclii names its parts after the railway: Switchyard, Dispatch, Roundhouse,
Waybill, Junctions. Its pictures come from the same place. A page that has to
say how something went shows a colour-light signal, a locomotive and a track,
drawn in characters and painted cell by cell, the way a terminal would draw
them if terminals were generous with colour.

The art is decoration with one job: state. A lamp is green, amber or red, and
nothing else in a picture is allowed to look like a lamp. Meaning always lives
in plain text beside the drawing, so a page reads the same with the art
hidden.

**Key Characteristics:**

- Every drawing is 7-bit ASCII on one monospace grid.
- Colour is painted per cell from a small fixed palette, bright at night and
  deepened by day.
- Flat and square: no shadows, no rounded corners, no gradients inside a
  drawing.
- One lit thing per picture.
- Plain sentences carry the meaning; the art never does so alone.

## Colors

A night palette of luminous hues on deep slate, and a day palette of the same
hues deepened until they hold against a pale green-white ground.

### Neutral

- **Night ground** (`#0b0e13`) and **day ground** (`#f2f7f4`): the page.
- **Ink** (`#e4efe9` night, `#0b1a14` day): text, and any glyph with no paint.
- **Soft** (`#9fb2a9` night, `#41534a` day): secondary text.
- **Wash** and **rule**: the fill and the 1px border of a boxed block.
- **Steel** (`#8a9ca6` night, `#51635b` day): structure in a drawing, such as
  housings, rails and outlines.
- **Dim** (`#5b6b74` night, `#7f9288` day): what recedes, such as unlit
  lamps, distant stars, sleepers and dotted leaders.

### Scenery

- **Cyan** (`#39e0e0`, `#008fa6`): glass, light beams, clouds.
- **Blue** (`#5cabff`, `#1668f2`) and **violet** (`#b792ff`, `#7a45e6`):
  livery, flowers, stars.
- **Moss** (`#4fae6b`, `#3f8f52`): plants.
- **Gold** (`#ffd166`, `#ad8200`): the sun.

### Status

- **Lamp green** (`#00ff9d`, `#009c62`): clear, passed. Also the brand green.
- **Lamp amber** (`#ffb347`, `#d67400`): wait.
- **Lamp red** (`#ff5c5c`, `#e5283f`): stop, failed.

Status words set as text use the lamp hues at night and darker ones by day
(`#00794f`, `#a35200`, `#c9283a`) so that they reach 4.5:1.

### Named Rules

**The Lamp Rule.** Bright green, amber and red, and the `@` glyph, belong to
status. Scenery never uses them. The wordmark keeps brand green and is the one
exception.

**The 3:1 Rule.** Art is hidden from screen readers and is held to 3:1 against
its ground in both schemes; text is held to 4.5:1. A test checks the art
palette.

**The One Palette Rule.** The art colours are defined once, in
`packages/cli/internal/asciiart/palette.go`. The CLI's pages and every web
application's `ascii.css` repeat them, and tests fail when they drift.

## Typography

**One family:** the reader's own monospace (`ui-monospace`, then SF Mono,
Menlo, Consolas, Cascadia Mono, Liberation Mono, DejaVu Sans Mono). The pages
the CLI serves, the landing page and the docs site load no web font. The
dashboard, Dispatch and the status page are set in Geist Mono throughout, text
and art alike; they load no other family.

### Hierarchy

- **Art** (700, up to 1.125rem, line-height 1.2): drawings. The size follows
  the width available: one column is about 0.6em, so a 50-column scene fills a
  34rem column and shrinks with a narrow window.
- **Headline** (700, 1.625rem, 1.2, -0.015em): the outcome, in one sentence.
- **Body** (400, 1rem, 1.6): at most 34rem wide, about 56 characters.
- **Label** (700, 0.875rem): list headings and status tokens.

## Layout

One left-aligned column, `min(100% - 2.5rem, 34rem)`, anchored to the top of
the page. A scene sits on a track that runs the full width of the window; the
text column starts under it and shares its left edge. Spacing steps are 0.5,
0.75, 1, 1.5 and 2rem, with more space above a heading than below it.

## Elevation & Depth

Flat. There are no shadows. Depth inside a drawing comes from layering
transparent sprites on one grid. The one exception is the lit lamp in the dark
scheme, which glows (`box-shadow: 0 0 0.6em currentColor, 0 0 1.8em
currentColor`).

## Shapes

Square. Corner radius is 0 everywhere, borders are 1px, and a filled area is
always a whole character cell.

## Components

### Drawing

A drawing is a text file under `packages/cli/internal/asciiart/art/`: rows of
glyphs, and a paint map of the same shape that gives each glyph a one-letter
colour key. Rows start with `|`, so leading spaces count and trailing ones do
not need keeping. Two rules paint without a map: `bands` runs diagonal bands
across a drawing, and `fill` replaces marked cells with bands.

Package `asciiart` loads drawings, composes them on a canvas (spaces are
transparent), and renders the canvas as HTML spans for a web page, as ANSI
escape sequences for a terminal, and as files the web applications check in.

### Web kit

`go generate ./internal/asciiart` in `packages/cli` writes the same files into
every web application: `art.generated.ts` (the drawings), `ascii.css` (the
palette and the rules below) and the components that draw them (`AsciiArt`,
`AsciiScene`, `AsciiTrack`, `AsciiBar`, `AsciiLamp`, `Brand`, `Spinner`). The
rules are written in `packages/cli/internal/asciiart/web/rules.css`; the
components are written in the dashboard and copied to the rest. A test fails
while any copy is out of date, so change the source and regenerate.

### Wordmark

`enclii` in block letters eight rows tall, in bands of green, cyan, blue and
violet. No stroke is split between two hues. In a bar, such as the
dashboard's header, the same drawing is scaled down as a whole; a thinner
four-row lettering was tried there and could not be read.

### Signal

Three lamps in a housing on a mast: red on top, amber in the middle, green at
the bottom. At most one is lit. The lit lamp is `(@@@)` as a filled cell, so
it differs from an unlit `(   )` by position and glyph as well as by colour.

### Scene

A sky, a signal and, where it applies, a train, as separate layers on one 50
by 10 grid, standing on a full-width track. A test fails if two layers draw
the same cell. By night the sky has a moon and stars; by day, the sun and a
cloud. The sky behind the scene takes a tint of the lit lamp.

### Status token

A status in a list is an eight-character token, `[  OK  ]`, `[FAILED]`,
`[ WAIT ]` or `[  --  ]`, joined to its label by dotted leaders. Each has a
spoken form for a screen reader.

### Command block

A command the reader should run: a `$` prompt, the command in bold, on the
wash with a 1px rule. The text wraps instead of scrolling.

### Frame

A card, dialog, menu or list box stands in a frame of `+`, `-` and `|`. The
frame is a border image (`--ascii-frame` in `ascii.css`), so it takes the room
of a border, 14px above and below and 8px at the sides, and is never clipped by
its own box. The image draws the characters as strokes, not text, because
Chrome 156 does not repeat the edges of an image made of text. Controls inside a frame keep a plain 1px border.

### Token and bracket

A badge is a bracketed token, `[ production ]`. The current item in a
navigation bar stands in brackets too, and every item keeps room for them so
nothing moves when the page changes. A status badge leads with a lamp, `(@)`
lit or `( )` dark, and needs no tinted pill behind it.

### Spinner and bar

A spinner is the characters `| / - \` shown one at a time; with reduced
motion it rests on the first. Progress is a bar of cells,
`[########............]`, on an element that keeps the progressbar role and
its values. A usage gauge is its figure over such a bar. Where a bar holds two
kinds, the second has a glyph of its own: `#` for data and `+` for snapshots.

### Tab icon

A lit lamp as one filled square cell on the night ground, in the colour of
what the page says, or brand green.

### Small scenes

A state is a scene on a track that runs the width of its box: a train held at a
red signal for an error or a refusal, a train waiting at amber while a page
loads, a train with a green signal where all is well, and a buffer stop where a
list is empty or an address leads nowhere.

### Rule

A rule between rows or sections is a dashed hairline, the way a row of
hyphens is.

### Terminal

On a terminal, art is bold in 24-bit colour where `COLORTERM` says it is
available and in the 256-colour palette otherwise. It is printed without
colour when `NO_COLOR` is set or `TERM` is `dumb`, and not printed at all when
the output is not a terminal.

## Do's and Don'ts

### Do:

- **Do** draw with printable 7-bit ASCII only (`0x20` to `0x7e`), so a
  drawing lines up in any monospace font.
- **Do** add or change a drawing in its `.art` file, then run
  `go generate ./internal/asciiart` in `packages/cli`.
- **Do** keep art out of the accessibility tree unless it is the only thing
  that says something, and then give it a label.
- **Do** say the outcome in a sentence next to any picture of it.
- **Do** run motion only under `prefers-reduced-motion: no-preference`, with
  the resting state as the default.
- **Do** make a drawing's size follow its container, so it never scrolls
  sideways.
- **Do** centre a drawing as a block. Its rows always start at the left and
  sit on a 1.2 line, whatever the text around it does.

### Don't:

- **Don't** use box-drawing or block characters, emoji, or any glyph outside
  ASCII in a drawing.
- **Don't** paint scenery green, amber or red, or draw anything but a lamp
  with `@`.
- **Don't** light more than one thing in a picture.
- **Don't** round corners or add shadows. One rule in `ascii.css` squares every
  corner, and the applications' shadow tokens are empty.
- **Don't** edit a generated copy of the art, the rules or a component.
- **Don't** let a painted run end in spaces; a filled cell must be exactly as
  wide as what is drawn in it.
- **Don't** print art into output that is not a terminal.
