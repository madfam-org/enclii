// Code generated from apps/switchyard-ui/components/ascii-art/ascii-track.tsx. DO NOT EDIT.
// Change it there, then run `go generate ./internal/asciiart` in packages/cli.
import { track, type AsciiSprite } from "@site/src/lib/ascii-art/art.generated";
import { cn } from "@site/src/lib/utils";

// Each row of the track drawing is one period of a pattern: the rail, the
// sleepers, the grass. Repeating a row this many columns covers any window.
const COLUMNS = 480;

/** One row repeated across the track, with neighbouring runs of one colour joined. */
function repeated(row: AsciiSprite["rows"][number]): Array<[string, string]> {
  const period = row.reduce((length, [text]) => length + text.length, 0);
  const copies = Math.ceil(COLUMNS / Math.max(period, 1));
  const runs: Array<[string, string]> = [];
  for (let copy = 0; copy < copies; copy++) {
    for (const [text, colour] of row) {
      const last = runs[runs.length - 1];
      if (last && last[1] === colour) {
        last[0] += text;
      } else {
        runs.push([text, colour]);
      }
    }
  }
  return runs;
}

/**
 * The track: a rail, the sleepers under it and the grass along the ballast,
 * running the full width of its container and clipped by it.
 */
export function AsciiTrack({ className }: { className?: string }) {
  return (
    <pre aria-hidden="true" className={cn("ascii-art ascii-track", className)}>
      {track.rows.map((row, y) => (
        <span key={y} className="block">
          {repeated(row).map(([text, colour], x) =>
            colour === "" ? text : (
              <span key={x} className={`ascii-${colour}`}>
                {text}
              </span>
            ),
          )}
        </span>
      ))}
    </pre>
  );
}
