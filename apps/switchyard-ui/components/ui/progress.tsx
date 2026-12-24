"use client"

import * as React from "react"
import { AsciiBar } from "@/components/ascii-art/ascii-bar"
import { cn } from "@/lib/utils"

interface ProgressProps extends React.HTMLAttributes<HTMLDivElement> {
  value?: number
  max?: number
  /** How many cells wide the bar is. */
  cells?: number
}

/**
 * Progress as a bar of characters. The element keeps the progressbar role
 * and its values; the characters are a picture of them.
 */
const Progress = React.forwardRef<HTMLDivElement, ProgressProps>(
  ({ className, value = 0, max = 100, cells = 24, ...props }, ref) => (
    <div
      ref={ref}
      role="progressbar"
      aria-valuemin={0}
      aria-valuemax={max}
      aria-valuenow={value}
      // h-auto comes last so a caller's height cannot squash the row of characters.
      className={cn("w-full overflow-hidden text-xs text-primary", className, "h-auto")}
      {...props}
    >
      <AsciiBar fraction={max > 0 ? value / max : 0} cells={cells} />
    </div>
  )
)
Progress.displayName = "Progress"

export { Progress }
