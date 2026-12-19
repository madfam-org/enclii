// Code generated from apps/switchyard-ui/components/ascii-art/brand.tsx. DO NOT EDIT.
// Change it there, then run `go generate ./internal/asciiart` in packages/cli.
import { wordmark } from "@site/src/lib/ascii-art/art.generated";
import { cn } from "@site/src/lib/utils";

import { AsciiArt } from "./ascii-art";

interface BrandProps {
  /** "lg" for a page's own heading; "sm" is the same wordmark scaled to fit a bar. */
  size?: "lg" | "sm";
  /** The element to render: a heading where the name titles the page. */
  as?: "h1" | "div" | "span";
  className?: string;
}

/**
 * The Enclii name in ASCII art. The drawing is hidden from screen readers and
 * the name is given as text, so it still reads and still titles the page.
 */
export function Brand({ size = "lg", as: Tag = "h1", className }: BrandProps) {
  return (
    <Tag className={cn("flex justify-center", className)}>
      <AsciiArt
        sprite={wordmark}
        className={size === "lg" ? "text-[0.625rem] sm:text-xs" : "ascii-art-sm"}
      />
      <span className="sr-only">Enclii</span>
    </Tag>
  );
}
