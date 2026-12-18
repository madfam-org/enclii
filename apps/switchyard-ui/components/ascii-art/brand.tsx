import { mark, wordmark } from "@/lib/ascii-art/art.generated";
import { cn } from "@/lib/utils";

import { AsciiArt } from "./ascii-art";

interface BrandProps {
  /** "lg" is the block wordmark, for a page's own heading; "sm" is the four-row mark, for a bar. */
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
        sprite={size === "lg" ? wordmark : mark}
        className={size === "lg" ? "text-[0.625rem] sm:text-xs" : "text-[0.5625rem]"}
      />
      <span className="sr-only">Enclii</span>
    </Tag>
  );
}
