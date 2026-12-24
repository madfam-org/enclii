/**
 * The Teams page lists invitations addressed to the signed-in email only.
 * When none show, it says which account that is and offers to switch.
 */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useAuth } from '@/contexts/AuthContext';
import { apiGet } from '@/lib/api';
import TeamsPage from './page';

jest.mock('@/contexts/AuthContext', () => ({ useAuth: jest.fn() }));
jest.mock('@/lib/api', () => ({ apiGet: jest.fn(), apiPost: jest.fn() }));
jest.mock('@enclii/ui-components/dialog', () => {
  const Hidden = () => null;
  return {
    Dialog: Hidden,
    DialogContent: Hidden,
    DialogDescription: Hidden,
    DialogFooter: Hidden,
    DialogHeader: Hidden,
    DialogTitle: Hidden,
  };
});

const loginWithOIDC = jest.fn();

function setAuth(overrides: Record<string, unknown> = {}) {
  jest.mocked(useAuth).mockReturnValue({
    user: { id: 'u1', email: 'ada@example.test' },
    authMode: 'oidc',
    loginWithOIDC,
    ...overrides,
  } as unknown as ReturnType<typeof useAuth>);
}

function setInvitations(invitations: unknown[]) {
  jest.mocked(apiGet).mockImplementation(async (path: string) =>
    (path === '/v1/invitations' ? { invitations } : { teams: [] }) as never,
  );
}

const invitation = {
  id: 'inv-1',
  email: 'ada@example.test',
  role: 'member',
  status: 'pending',
  team_name: 'Platform',
  team_slug: 'platform',
  inviter_name: 'Grace',
  expires_at: '2030-01-01T00:00:00Z',
  created_at: '2029-12-25T00:00:00Z',
};

beforeEach(() => {
  loginWithOIDC.mockReset();
  setAuth();
  setInvitations([]);
});

it('names the signed-in address and switches account from the empty state', async () => {
  render(<TeamsPage />);

  expect(await screen.findByText('ada@example.test')).toBeInTheDocument();
  expect(screen.getByText(/No pending invitations for/)).toBeInTheDocument();

  fireEvent.click(screen.getByRole('button', { name: 'Switch account' }));

  expect(loginWithOIDC).toHaveBeenCalledWith({ prompt: 'select_account' });
});

it('says nothing about other accounts while an invitation is showing', async () => {
  setInvitations([invitation]);
  render(<TeamsPage />);

  expect(await screen.findByText('Platform')).toBeInTheDocument();
  expect(screen.queryByText(/No pending invitations for/)).not.toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Switch account' })).not.toBeInTheDocument();
});

it('keeps the explanation and drops the action where sign-in cannot switch', async () => {
  setAuth({ authMode: 'local' });
  render(<TeamsPage />);

  await waitFor(() => expect(screen.getByText(/No pending invitations for/)).toBeInTheDocument());
  expect(screen.queryByRole('button', { name: 'Switch account' })).not.toBeInTheDocument();
});
