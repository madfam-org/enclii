import { cn } from '@/lib/utils';

const sizeClasses = {
  sm: 'text-base',
  md: 'text-2xl',
  lg: 'text-3xl',
} as const;

interface SpinnerProps {
  size?: keyof typeof sizeClasses;
  className?: string;
}

/**
 * A spinner made of the four characters | / - \ shown one at a time (the
 * .ascii-spinner rule in app/globals.css). With reduced motion it rests on
 * the first. It is decoration: say "Loading" in text or with aria-busy.
 */
export function Spinner({ size = 'md', className }: SpinnerProps) {
  return (
    <span aria-hidden="true" className={cn('ascii-spinner text-primary', sizeClasses[size], className)}>
      <span>{'|/-\\'}</span>
    </span>
  );
}
