// Code generated from apps/switchyard-ui/components/ascii-art/ascii-lamp.tsx. DO NOT EDIT.
// Change it there, then run `go generate ./internal/asciiart` in packages/cli.
import { cn } from "@site/src/lib/utils";

const glyphs = { lit: "(@)", dark: "( )", info: "(i)" } as const;

interface AsciiLampProps {
  /** Lit for an outcome, dark for none; "info" is a note, not a status. */
  show?: keyof typeof glyphs;
  /** What the lamp says, for a screen reader, where no text beside it does. */
  label?: string;
  /** The lamp takes its colour from the text colour set here. */
  className?: string;
}

/**
 * The lamp that leads a status: (@) lit, ( ) dark. It tells a status by a
 * glyph as well as by colour.
 */
export function AsciiLamp({ show = "lit", label, className }: AsciiLampProps) {
  return (
    <span
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
      className={cn("ascii-lamp", className)}
    >
      {glyphs[show]}
    </span>
  );
}
