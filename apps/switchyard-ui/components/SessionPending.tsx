"use client";

import { useEffect, useState } from "react";

/** Announce progress immediately. Fast checks never paint a separate screen,
 * and a slow connection does not leave a sighted visitor on an empty page. */
export function SessionPending() {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setSlow(true), 900);
    return () => window.clearTimeout(timer);
  }, []);
  return (
    <span role="status" className={slow
      ? "fixed inset-x-0 top-4 text-center text-sm text-muted-foreground"
      : "sr-only"}>
      Opening Enclii…
    </span>
  );
}
