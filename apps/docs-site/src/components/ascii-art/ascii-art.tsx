// Code generated from apps/switchyard-ui/components/ascii-art/ascii-art.tsx. DO NOT EDIT.
// Change it there, then run `go generate ./internal/asciiart` in packages/cli.
import { Fragment } from "react";

import type { AsciiSprite } from "@site/src/lib/ascii-art/art.generated";
import { cn } from "@site/src/lib/utils";

interface AsciiArtProps {
  /** A drawing from `@/lib/ascii-art/art.generated`. */
  sprite: AsciiSprite;
  /**
   * What the drawing shows, for a screen reader. Leave it out when text
   * nearby already says it: the drawing is then hidden from screen readers.
   */
  label?: string;
  className?: string;
}

/**
 * Draws one piece of Enclii's coloured ASCII art (see DESIGN.md).
 *
 * The drawings come from the art files in packages/cli/internal/asciiart,
 * through a generated module, so the dashboard, the CLI and the pages the CLI
 * serves all show the same art. Colours are the `.ascii-*` classes and
 * `--ascii-*` custom properties in ascii.css. Size the drawing with a
 * font-size class: one column is about 0.6em wide.
 */
export function AsciiArt({ sprite, label, className }: AsciiArtProps) {
  return (
    <pre
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
      className={cn("ascii-art", className)}
    >
      {sprite.rows.map((row, y) => (
        <Fragment key={y}>
          {y > 0 ? "\n" : null}
          {row.map(([text, colour, lit], x) =>
            colour === "" ? (
              <Fragment key={x}>{text}</Fragment>
            ) : (
              <span key={x} className={cn(`ascii-${colour}`, lit && "ascii-lit")}>
                {text}
              </span>
            ),
          )}
        </Fragment>
      ))}
    </pre>
  );
}
