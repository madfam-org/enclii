import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { AccountPanel } from './account-panel';

const user = { name: 'Ada Lovelace', email: 'ada@example.test' };

describe('AccountPanel', () => {
  it('names the account and carries both ways to another one', () => {
    const onSwitchAccount = jest.fn();
    render(<AccountPanel user={user} onLogout={jest.fn()} onSwitchAccount={onSwitchAccount} />);

    expect(screen.getByText('Signed in as')).toBeInTheDocument();
    expect(screen.getByText('Ada Lovelace')).toBeInTheDocument();
    expect(screen.getByText('ada@example.test')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /Switch account/ }));
    fireEvent.click(screen.getByRole('button', { name: /Sign in as someone else/ }));

    expect(onSwitchAccount.mock.calls).toEqual([['select_account'], ['login']]);
  });

  it('keeps sign out and drops switching where none is possible', () => {
    const onLogout = jest.fn();
    render(<AccountPanel user={{ email: 'admin@example.test' }} onLogout={onLogout} />);

    expect(screen.queryByRole('button', { name: /Switch account/ })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Sign out' }));
    expect(onLogout).toHaveBeenCalledTimes(1);
  });
});
