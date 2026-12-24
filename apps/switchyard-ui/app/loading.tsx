import { AsciiScene } from '@/components/ascii-art/ascii-scene';

/** The page-level loading state: a train waiting at an amber signal. */
export default function Loading() {
  return (
    <div
      role="status"
      aria-live="polite"
      className="flex min-h-[50vh] flex-col items-center justify-center px-4"
    >
      <AsciiScene show="amber" train="waiting" className="w-full max-w-xl" />
      <p className="mt-6 text-sm text-muted-foreground">Loading...</p>
    </div>
  );
}
