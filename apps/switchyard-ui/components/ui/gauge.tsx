'use client';

import * as React from 'react';
import { AsciiBar } from '@/components/ascii-art/ascii-bar';
import { cn } from '@/lib/utils';

// =============================================================================
// TYPES
// =============================================================================

interface GaugeProps {
  /** Current value (0-100 or raw value with max specified) */
  value: number;
  /** Maximum value (defaults to 100 for percentage) */
  max?: number;
  /** How many cells wide the bar is */
  cells?: number;
  /** Format function for the value display */
  formatValue?: (value: number, max: number) => string;
  /** Color variant based on threshold */
  variant?: 'default' | 'success' | 'warning' | 'danger' | 'auto';
  /** Warning threshold (0-100 percentage) for auto variant */
  warningThreshold?: number;
  /** Danger threshold (0-100 percentage) for auto variant */
  dangerThreshold?: number;
  /** Class names for the value, such as its size */
  valueClassName?: string;
  /** Additional class names */
  className?: string;
  /** Show percentage or raw value */
  showPercentage?: boolean;
}

// =============================================================================
// HELPER FUNCTIONS
// =============================================================================

function colourClass(
  variant: GaugeProps['variant'],
  percentage: number,
  warningThreshold: number,
  dangerThreshold: number
): string {
  let effectiveVariant = variant;

  if (variant === 'auto') {
    if (percentage >= dangerThreshold) {
      effectiveVariant = 'danger';
    } else if (percentage >= warningThreshold) {
      effectiveVariant = 'warning';
    } else {
      effectiveVariant = 'success';
    }
  }

  switch (effectiveVariant) {
    case 'success':
      return 'text-status-success';
    case 'warning':
      return 'text-status-warning';
    case 'danger':
      return 'text-status-error';
    default:
      return 'text-foreground';
  }
}

function formatBytes(bytes: number): string {
  if (bytes === 0) return '0 B';
  const k = 1024;
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB'];
  const i = Math.floor(Math.log(bytes) / Math.log(k));
  return parseFloat((bytes / Math.pow(k, i)).toFixed(1)) + ' ' + sizes[i];
}

function formatNumber(num: number): string {
  if (num >= 1000000) {
    return (num / 1000000).toFixed(1) + 'M';
  }
  if (num >= 1000) {
    return (num / 1000).toFixed(1) + 'K';
  }
  return num.toFixed(0);
}

// =============================================================================
// GAUGE COMPONENT
// =============================================================================

/** A measurement over a bar of characters that shows its share of a limit. */
export function Gauge({
  value,
  max = 100,
  cells = 12,
  formatValue,
  variant = 'auto',
  warningThreshold = 75,
  dangerThreshold = 90,
  valueClassName = 'text-xl',
  className,
  showPercentage = true,
}: GaugeProps) {
  const percentage = max > 0 ? Math.min(100, Math.max(0, (value / max) * 100)) : 0;
  const displayValue = formatValue
    ? formatValue(value, max)
    : showPercentage
      ? `${Math.round(percentage)}%`
      : formatNumber(value);

  return (
    <div
      className={cn(
        'inline-flex flex-col',
        colourClass(variant, percentage, warningThreshold, dangerThreshold),
        className
      )}
    >
      <span className={cn('font-semibold tabular-nums', valueClassName)}>{displayValue}</span>
      <AsciiBar fraction={percentage / 100} cells={cells} className="text-xs" />
    </div>
  );
}

// =============================================================================
// USAGE GAUGE VARIANT (Pre-configured for resource usage)
// =============================================================================

interface UsageGaugeProps {
  /** Current usage value */
  used: number;
  /** Maximum/limit value */
  limit: number;
  /** Resource name/label */
  label: string;
  /** Unit type for formatting */
  unit?: 'bytes' | 'number' | 'percentage' | 'hours' | 'requests';
  /** Size variant */
  size?: 'sm' | 'md' | 'lg';
  /** Additional class names */
  className?: string;
  /** Optional overage cost in USD; rendered below the limit line when used>limit */
  overageCostUsd?: number;
}

export function UsageGauge({
  used,
  limit,
  label,
  unit = 'number',
  size = 'md',
  className,
  overageCostUsd,
}: UsageGaugeProps) {
  const cells = { sm: 8, md: 14, lg: 20 }[size];

  const formatUsedValue = (val: number, max: number): string => {
    switch (unit) {
      case 'bytes':
        return formatBytes(val);
      case 'hours':
        return `${val.toFixed(1)}h`;
      case 'requests':
        return formatNumber(val);
      case 'percentage':
        return `${Math.round((val / max) * 100)}%`;
      default:
        return formatNumber(val);
    }
  };

  return (
    <div className={cn('flex flex-col items-center gap-1', className)}>
      <Gauge
        value={used}
        max={limit}
        cells={cells}
        className="items-center"
        formatValue={formatUsedValue}
        variant="auto"
        showPercentage={false}
      />
      <span className="text-xs text-muted-foreground font-medium">{label}</span>
      {(() => {
        // Show real percentage when over limit instead of clamping at 100%.
        // A full red bar hides actual overage like 1999% Build Minutes
        // (9999/500), which obscures genuine billing surprises (audit
        // 2026-04-29 found $310/mo overage invisible behind clamped bars).
        const isOver = limit > 0 && used > limit;
        const realPct = limit > 0 ? Math.round((used / limit) * 100) : 0;
        if (isOver) {
          return (
            <>
              <span className="text-[10px] font-mono font-semibold text-red-500 dark:text-red-400">
                {realPct}% — {(unit === 'bytes' ? formatBytes(used - limit) : formatNumber(used - limit))} over {(unit === 'bytes' ? formatBytes(limit) : formatNumber(limit))}
              </span>
              {overageCostUsd != null && overageCostUsd > 0 && (
                <span className="text-[10px] font-mono text-red-500 dark:text-red-400">
                  +${overageCostUsd.toFixed(2)} this period
                </span>
              )}
            </>
          );
        }
        return (
          <span className="text-[10px] text-muted-foreground/70">
            {unit === 'bytes' ? formatBytes(limit) : formatNumber(limit)} limit
          </span>
        );
      })()}
    </div>
  );
}

// =============================================================================
// GAUGE GRID (For dashboard overview)
// =============================================================================

interface GaugeGridProps {
  children: React.ReactNode;
  columns?: 2 | 3 | 4 | 5;
  className?: string;
}

export function GaugeGrid({ children, columns = 4, className }: GaugeGridProps) {
  const gridClasses = {
    2: 'grid-cols-2',
    3: 'grid-cols-3',
    4: 'grid-cols-2 sm:grid-cols-4',
    5: 'grid-cols-2 sm:grid-cols-3 lg:grid-cols-5',
  };

  return (
    <div className={cn('grid gap-6', gridClasses[columns], className)}>{children}</div>
  );
}
