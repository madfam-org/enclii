"use client";

import { useEffect } from "react";
import { AsciiScene } from "@/components/ascii-art/ascii-scene";
import { Card, CardContent } from "@/components/ui/card";
import { Button } from "@enclii/ui-components/button";

interface RouteErrorProps {
  error: Error & { digest?: string };
  reset: () => void;
  title?: string;
}

export function RouteError({ error, reset, title = "Something went wrong" }: RouteErrorProps) {
  useEffect(() => {
    // Log the error to an error reporting service like Sentry
    console.error("Route error caught by boundary:", error);
  }, [error]);

  return (
    <div className="container mx-auto py-8 min-h-[50vh] flex flex-col items-center justify-center">
      <Card className="max-w-xl w-full">
        <CardContent className="pt-6 pb-8">
          <AsciiScene show="red" train className="mb-6" />

          <h2 className="text-xl font-bold text-foreground mb-2">{title}</h2>

          <p className="text-sm text-muted-foreground mb-6 line-clamp-3">
            {error.message || "An unexpected error occurred while loading this page."}
          </p>

          <Button onClick={() => reset()} className="w-full sm:w-auto" variant="default">
            Try again
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}
