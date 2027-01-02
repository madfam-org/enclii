"use client";

import { useEffect, useState, Suspense, useRef } from "react";
import { useSearchParams } from "next/navigation";
import { identifyUser } from "@/lib/analytics/posthog";
import { AUTH_RETURN_KEY, clearOAuthState, consumeOAuthState, safeReturnPath, signInPageFor } from "@/lib/oauth-state";
import { SessionPending } from "@/components/SessionPending";
import { Brand } from "@/components/ascii-art/brand";

/**
 * OAuth Callback — Direct PKCE code exchange
 *
 * Verifies the returned `state` against the value stored by the sign-in that
 * started in this tab, then exchanges the authorization code for tokens via
 * Janua's OAuth token endpoint, then calls /auth/me with Bearer header to get
 * user data, and stores session via server-side /api/auth/session route.
 *
 * Replaces the callback with a full navigation so the browser
 * processes Set-Cookie headers before the next page load.
 */

const JANUA_URL = process.env.NEXT_PUBLIC_JANUA_URL || "https://auth.madfam.io";
const OAUTH_CLIENT_ID = process.env.NEXT_PUBLIC_OAUTH_CLIENT_ID || "jnc_RqeHy54KYGjVr8yQiBeUncMhnQFhS2NA";

function AuthCallbackContent() {
  const searchParams = useSearchParams();
  const [errorMessage, setErrorMessage] = useState<string | null>(null);
  const [retryPath, setRetryPath] = useState("/login");
  const hasProcessedRef = useRef(false);

  useEffect(() => {
    async function processCallback() {
      if (hasProcessedRef.current) return;
      hasProcessedRef.current = true;

      try {
        // Consume this tab’s pending attempt even on refusal. Provider details
        // and authorization codes should never appear in the recovery UI.
        const code = searchParams.get("code");
        const error = searchParams.get("error");
        const state = searchParams.get("state");
        window.history.replaceState(window.history.state, "", "/auth/callback");
        const codeVerifier = sessionStorage.getItem("enclii_code_verifier");
        sessionStorage.removeItem("enclii_code_verifier");
        const returnUrl = safeReturnPath(sessionStorage.getItem(AUTH_RETURN_KEY), window.location.origin);
        sessionStorage.removeItem(AUTH_RETURN_KEY);
        setRetryPath(signInPageFor(returnUrl));
        if (error || !code) {
          clearOAuthState();
          setErrorMessage(error === "access_denied"
            ? "Access was denied. Try another account or contact your administrator."
            : "Sign-in did not finish. Please try again.");
          return;
        }
        if (!consumeOAuthState(state) || !codeVerifier) {
          setErrorMessage("This sign-in could not be verified. Please start sign-in again.");
          return;
        }

        const signal = AbortSignal.timeout?.(30_000);
        // Step 1: Exchange code for token via Janua OAuth token endpoint (PKCE)
        const tokenResponse = await fetch(`${JANUA_URL}/api/v1/oauth/token`, {
          method: "POST",
          signal,
          headers: { "Content-Type": "application/x-www-form-urlencoded" },
          body: new URLSearchParams({
            grant_type: "authorization_code",
            code,
            redirect_uri: `${window.location.origin}/auth/callback`,
            client_id: OAUTH_CLIENT_ID,
            code_verifier: codeVerifier,
          }),
        });

        if (!tokenResponse.ok) throw new Error("Token exchange failed");

        const tokenData = await tokenResponse.json();
        const { access_token, expires_in, refresh_token } = tokenData;

        if (typeof access_token !== "string" || !access_token) throw new Error("Missing access token");

        // Step 2: Get user data with Bearer header (not cookie-based)
        const meResponse = await fetch(`${JANUA_URL}/api/v1/auth/me`, {
          signal,
          headers: { Authorization: `Bearer ${access_token}` },
        });

        if (!meResponse.ok) {
          throw new Error("Failed to verify user identity");
        }

        const userData = await meResponse.json();

        // Step 3: Set cookies via server-side API route (avoids client-side race conditions)
        const sessionResponse = await fetch("/api/auth/session", {
          method: "POST",
          signal,
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            token: access_token,
            email: userData.email,
          }),
        });

        if (!sessionResponse.ok) {
          throw new Error("Failed to establish session");
        }

        // Publish to the API client only after both identity and session checks pass.
        const expiresAt = Date.now() + (expires_in || 900) * 1000;
        localStorage.setItem("enclii_tokens", JSON.stringify({
          accessToken: access_token,
          refreshToken: refresh_token || null,
          expiresAt,
        }));

        // Identify user in PostHog with Janua UUID
        if (userData?.id) {
          identifyUser(userData.id, {
            email: userData.email,
            name: userData.name || userData.display_name,
            product: 'enclii',
          });
        }

        window.location.replace(returnUrl);
      } catch {
        setErrorMessage("We couldn’t complete sign-in. Check your connection and try again.");
      }
    }

    void processCallback();
  }, [searchParams]);

  if (!errorMessage) return <SessionPending />;

  return (
    <main className="mx-auto flex min-h-screen max-w-md flex-col justify-center gap-6 p-6 text-center">
      <Brand as="div" />
      <div role="alert" className="space-y-2">
        <h1 className="text-xl font-semibold text-status-error-muted-foreground">Authentication failed</h1>
        <p className="text-muted-foreground">{errorMessage}</p>
      </div>
      <button
        onClick={() => window.location.replace(retryPath)}
        className="w-full bg-primary px-4 py-3 font-medium text-primary-foreground hover:bg-primary/90 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4"
      >
        Try again
      </button>
    </main>
  );
}

export default function AuthCallbackPage() {
  return (
    <Suspense fallback={<SessionPending />}>
      <AuthCallbackContent />
    </Suspense>
  );
}
