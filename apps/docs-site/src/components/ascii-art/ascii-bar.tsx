// Code generated from apps/switchyard-ui/components/ascii-art/ascii-bar.tsx. DO NOT EDIT.
// Change it there, then run `go generate ./internal/asciiart` in packages/cli.
import { cn } from "@site/src/lib/utils";

interface AsciiBarProps {
  /** How full the bar is, from 0 to 1. Values outside that are clamped. */
  fraction: number;
  /** How many cells wide the bar is, brackets not counted. */
  cells?: number;
  className?: string;
}

/** How many of a bar's cells are filled. Any amount above zero shows at least one. */
export function filledCells(fraction: number, cells: number): number {
  const clamped = Math.min(Math.max(Number.isFinite(fraction) ? fraction : 0, 0), 1);
  if (clamped === 0) return 0;
  return Math.max(1, Math.round(clamped * cells));
}

/**
 * A bar of characters: [########............]. It is a picture of a number
 * that the caller also states in text, so it is hidden from screen readers.
 */
export function AsciiBar({ fraction, cells = 20, className }: AsciiBarProps) {
  const filled = filledCells(fraction, cells);
  return (
    <span aria-hidden="true" className={cn("ascii-bar", className)}>
      <span className="ascii-dim">[</span>
      {"#".repeat(filled)}
      <span className="ascii-dim">{".".repeat(cells - filled)}]</span>
    </span>
  );
}
