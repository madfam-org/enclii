import React, { StrictMode } from "react";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useRouter } from "next/navigation";
import { useAuth } from "@/contexts/AuthContext";
import LoginPage from "./page";

jest.mock("next/navigation", () => ({ useRouter: jest.fn() }));
jest.mock("@/contexts/AuthContext", () => ({ useAuth: jest.fn() }));
jest.mock("@/components/ui/spinner", () => ({ Spinner: () => null }));
jest.mock("@janua/ui", () => ({ SignIn: () => <div>Local sign-in</div> }), { virtual: true });

const loginWithOIDC = jest.fn();
const push = jest.fn();
const router: ReturnType<typeof useRouter> = {
  back: jest.fn(),
  forward: jest.fn(),
  refresh: jest.fn(),
  push,
  replace: jest.fn(),
  prefetch: jest.fn(),
  bfcacheId: "login-test",
};

const oidc: ReturnType<typeof useAuth> = {
  user: null,
  authMode: "oidc",
  isAuthenticated: false,
  isLoading: false,
  authError: null,
  clearAuthError: jest.fn(),
  login: jest.fn(),
  register: jest.fn(),
  loginWithOIDC,
  handleOAuthCallback: jest.fn(),
  storeTokensFromRedirect: jest.fn(),
  logout: jest.fn(),
  refreshTokens: jest.fn(),
  getAccessToken: jest.fn(),
  getIDPToken: jest.fn(),
};

function setAuthState(overrides: Partial<ReturnType<typeof useAuth>> = {}) {
  jest.mocked(useAuth).mockReturnValue({ ...oidc, ...overrides });
}

beforeEach(() => {
  loginWithOIDC.mockReset().mockResolvedValue(undefined);
  push.mockReset();
  jest.mocked(useRouter).mockReturnValue(router);
  setAuthState();
  window.history.replaceState(null, "", "/login");
});

it("waits for auth and uses ordinary Janua sign-in once after consuming the flag", async () => {
  window.history.replaceState({ preserved: true }, "", "/login?sso=1&source=erp#top");
  setAuthState({ isLoading: true });
  const page = <StrictMode><LoginPage /></StrictMode>;
  const { rerender, unmount } = render(page);
  expect(loginWithOIDC).not.toHaveBeenCalled();

  let locationAtStart = "";
  loginWithOIDC.mockImplementation(() => { locationAtStart = window.location.href; });
  setAuthState();
  rerender(<StrictMode><LoginPage /></StrictMode>);
  await waitFor(() => expect(loginWithOIDC).toHaveBeenCalledWith());
  expect(locationAtStart).toMatch(/\/login\?source=erp#top$/);
  expect(window.history.state).toEqual({ preserved: true });

  unmount();
  render(page);
  expect(loginWithOIDC).toHaveBeenCalledTimes(1);
});

it("uses the existing app session without starting Janua again", () => {
  window.history.replaceState(null, "", "/login?sso=1");
  setAuthState({ isAuthenticated: true });
  render(<LoginPage />);
  expect(push).toHaveBeenCalledWith("/");
  expect(window.location.search).toBe("");
  expect(loginWithOIDC).not.toHaveBeenCalled();
});

it("leaves unflagged sign-in and its account choices manual", () => {
  render(<LoginPage />);
  expect(loginWithOIDC).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "Switch account" }));
  fireEvent.click(screen.getByRole("button", { name: "Sign in as someone else" }));
  expect(loginWithOIDC.mock.calls).toEqual([[{ prompt: "select_account" }], [{ prompt: "login" }]]);
});

it("leaves local mode manual even when the flag is present", () => {
  window.history.replaceState(null, "", "/login?sso=1");
  setAuthState({ authMode: "local" });
  render(<LoginPage />);
  expect(screen.getByText("Local sign-in")).toBeTruthy();
  expect(loginWithOIDC).not.toHaveBeenCalled();
});

it("offers manual sign-in after an automatic start fails", async () => {
  window.history.replaceState(null, "", "/login?sso=1");
  loginWithOIDC.mockRejectedValueOnce(new Error("Blocked storage"));
  render(<LoginPage />);
  expect(await screen.findByText("Could not start Janua SSO. Try signing in again.")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Sign in with Janua SSO" }));
  expect(loginWithOIDC.mock.calls).toEqual([[], []]);
  expect(window.location.search).toBe("");
});
