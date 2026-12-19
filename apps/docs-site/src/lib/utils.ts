import clsx, { type ClassValue } from 'clsx';

/** Join class names. The docs site has no Tailwind, so there is nothing to merge. */
export function cn(...inputs: ClassValue[]): string {
  return clsx(inputs);
}
