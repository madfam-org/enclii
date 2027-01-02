"use client";

import { useState, useEffect, useRef, useCallback } from "react";
import { useRouter } from "next/navigation";
import { useAuth } from "@/contexts/AuthContext";
import { SignIn } from "@janua/ui";
import { SessionPending } from "@/components/SessionPending";
import { Brand } from "@/components/ascii-art/brand";
import { signInReturnPath } from "@/lib/oauth-state";
import type { LoginWithOIDCOptions } from "@/contexts/auth-types";

export default function LoginPage() {
  const router = useRouter();
  const { loginWithOIDC, isAuthenticated, isLoading, authMode, authError } = useAuth();

  const [error, setError] = useState<string | null>(null);
  const [manual, setManual] = useState(false);
  const handled = useRef(false);

  const signIn = useCallback(async (options?: LoginWithOIDCOptions) => {
    try {
      await loginWithOIDC(options);
    } catch {
      setError("Could not start Janua SSO. Try signing in again.");
    }
  }, [loginWithOIDC]);

  useEffect(() => {
    if (isLoading || handled.current) return;
    handled.current = true;

    const url = new URL(window.location.href);
    const launchSSO = authMode === "oidc" && url.searchParams.getAll("sso").length === 1 &&
      url.searchParams.get("sso") === "1";
    if (launchSSO) {
      // Consume the launcher flag before leaving so Back and retries stay on the login page.
      url.searchParams.delete("sso");
      window.history.replaceState(window.history.state, "", `${url.pathname}${url.search}${url.hash}`);
    }

    if (isAuthenticated) {
      router.replace(signInReturnPath(window.location));
    } else if (launchSSO && !authError && !url.searchParams.has("error") && !url.searchParams.has("prompt")) {
      // Use the same top-level PKCE flow as the button so Janua can reuse its browser session.
      void signIn({ replace: true });
    } else {
      if (authError) setError("We couldn’t verify your session. Try signing in again.");
      setManual(true);
    }
  }, [authError, authMode, isAuthenticated, isLoading, router, signIn]);

  // The server and the first client render agree even before the session resolves.
  if (isLoading || isAuthenticated || (!manual && !error)) {
    return <SessionPending />;
  }

  return (
    <div className="min-h-screen flex items-center justify-center bg-background py-12 px-4 sm:px-6 lg:px-8">
      <div className="max-w-md w-full space-y-8">
        {/* Header */}
        <div className="text-center">
          <Brand className="mb-3" />
          <p className="text-muted-foreground text-sm mb-6">Switchyard Platform</p>
        </div>

        {/* Error message */}
        {error && (
          <div role="alert" className="bg-status-error-muted border border-status-error/30 rounded-md p-4">
            <div className="flex">
              <div className="flex-shrink-0">
                <svg
                  aria-hidden="true"
                  className="h-5 w-5 text-status-error"
                  viewBox="0 0 20 20"
                  fill="currentColor"
                >
                  <path
                    fillRule="evenodd"
                    d="M10 18a8 8 0 100-16 8 8 0 000 16zM8.707 7.293a1 1 0 00-1.414 1.414L8.586 10l-1.293 1.293a1 1 0 101.414 1.414L10 11.414l1.293 1.293a1 1 0 001.414-1.414L11.414 10l1.293-1.293a1 1 0 00-1.414-1.414L10 8.586 8.707 7.293z"
                    clipRule="evenodd"
                  />
                </svg>
              </div>
              <div className="ml-3">
                <p className="text-sm text-status-error-muted-foreground">{error}</p>
              </div>
            </div>
          </div>
        )}

        {/* OIDC Login (Primary for production) */}
        {authMode === "oidc" ? (
          <div className="space-y-6">
            {/* Default sign-in: no `prompt`, so Janua may silently reuse an
                existing SSO session. */}
            <button
              onClick={() => void signIn()}
              className="w-full flex justify-center items-center gap-2 py-3 px-4 border border-transparent rounded-md shadow-sm text-sm font-medium text-white bg-enclii-blue hover:bg-blue-700 focus:outline-none focus:ring-2 focus:ring-offset-2 focus:ring-enclii-blue transition-colors"
            >
              <svg aria-hidden="true" className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M12 15v2m-6 4h12a2 2 0 002-2v-6a2 2 0 00-2-2H6a2 2 0 00-2 2v6a2 2 0 002 2zm10-10V7a4 4 0 00-8 0v4h8z" />
              </svg>
              Sign in with Janua SSO
            </button>

            {/* Account switching (enclii model): let an operator holding more than
                one MADFAM account front a different one without the default
                silent reuse. `select_account` shows Janua's chooser; `login`
                forces a fresh credential entry. */}
            <div className="grid grid-cols-2 gap-3">
              <button
                onClick={() => void signIn({ prompt: "select_account" })}
                className="flex justify-center items-center gap-2 py-2.5 px-4 border border-border rounded-md text-sm font-medium text-foreground bg-transparent hover:bg-muted focus:outline-none focus:ring-2 focus:ring-offset-2 focus:ring-enclii-blue transition-colors"
              >
                <svg aria-hidden="true" className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M17 20h5v-2a4 4 0 00-3-3.87M9 20H4v-2a4 4 0 013-3.87m6-1.13a4 4 0 10-4-4 4 4 0 004 4zm6 0a4 4 0 00-3-3.87" />
                </svg>
                Switch account
              </button>
              <button
                onClick={() => void signIn({ prompt: "login" })}
                className="flex justify-center items-center gap-2 py-2.5 px-4 border border-border rounded-md text-sm font-medium text-foreground bg-transparent hover:bg-muted focus:outline-none focus:ring-2 focus:ring-offset-2 focus:ring-enclii-blue transition-colors"
              >
                <svg aria-hidden="true" className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                  <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M16 7a4 4 0 11-8 0 4 4 0 018 0zM12 14a7 7 0 00-7 7h14a7 7 0 00-7-7zM19 8v6M22 11h-6" />
                </svg>
                Sign in as someone else
              </button>
            </div>

            <div className="text-center text-sm text-muted-foreground">
              <p>
                You will be redirected to your organization&apos;s identity provider.
              </p>
            </div>
          </div>
        ) : (
          /* Local Login Form (Bootstrap mode) — uses Janua SignIn component */
          <SignIn
            apiUrl={process.env.NEXT_PUBLIC_API_URL || "http://localhost:4200"}
            afterSignIn={() => router.replace(signInReturnPath(window.location))}
            onError={(err) => setError(err.message)}
            socialProviders={{ google: true, github: true, microsoft: true, apple: true }}
            showRememberMe={false}
            signUpUrl="/register"
          />
        )}

        {/* Footer */}
        <div className="text-center text-xs text-muted-foreground mt-8">
          <p>&copy; {new Date().getFullYear()} Enclii Platform. Built for developers.</p>
        </div>
      </div>
    </div>
  );
}
