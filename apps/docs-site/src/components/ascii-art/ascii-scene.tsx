// Code generated from apps/switchyard-ui/components/ascii-art/ascii-scene.tsx. DO NOT EDIT.
// Change it there, then run `go generate ./internal/asciiart` in packages/cli.
import {
  buffer,
  signal,
  signalAmber,
  signalGreen,
  signalRed,
  train,
} from "@site/src/lib/ascii-art/art.generated";
import { cn } from "@site/src/lib/utils";

import { AsciiArt } from "./ascii-art";
import { AsciiTrack } from "./ascii-track";

const signals = { green: signalGreen, amber: signalAmber, red: signalRed, dark: signal };

interface AsciiSceneProps {
  /**
   * What the scene says. A signal shows clear (green), wait (amber), stop
   * (red) or nothing (dark); "end" is a buffer stop, for a place with nothing
   * in it.
   */
  show: keyof typeof signals | "end";
  /** Whether a train stands at the signal. It rolls in once, or shuttles while waiting. */
  train?: boolean | "waiting";
  className?: string;
}

/**
 * A small railway scene on a full-width track (see DESIGN.md). It is
 * decoration: the outcome must also be said in text beside it, so the scene
 * is hidden from screen readers.
 */
export function AsciiScene({ show, train: withTrain = false, className }: AsciiSceneProps) {
  return (
    <div aria-hidden="true" className={cn("ascii-scene text-[0.5rem] sm:text-xs", className)}>
      <div className="ascii-scene-stage">
        {withTrain ? (
          <AsciiArt
            sprite={train}
            className={withTrain === "waiting" ? "ascii-shuttle" : "ascii-roll"}
          />
        ) : null}
        <AsciiArt sprite={show === "end" ? buffer : signals[show]} />
      </div>
      <AsciiTrack />
    </div>
  );
}
