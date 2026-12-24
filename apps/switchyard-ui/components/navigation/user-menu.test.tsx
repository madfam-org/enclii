/**
 * Tests for the account menu: it says which account is signed in and offers
 * the way to another one from inside the app.
 *
 * The Radix dropdown is replaced by a flat stand-in, as in
 * `components/dashboard/alert-action-menu.test.tsx`: the menu's content is
 * rendered inline so its items can be found and clicked without the portal.
 */
import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { UserMenu } from './user-menu';

jest.mock('next-themes', () => ({ useTheme: () => ({ theme: 'system', setTheme: jest.fn() }) }));

jest.mock('@enclii/ui-components/dropdown-menu', () => {
  const Passthrough = ({ children }: { children?: React.ReactNode }) => <>{children}</>;
  const Item = ({
    children,
    onClick,
    asChild,
  }: {
    children?: React.ReactNode;
    onClick?: () => void;
    asChild?: boolean;
  }) => {
    if (asChild && React.isValidElement(children)) return children;
    return (
      <button type="button" role="menuitem" onClick={onClick}>
        {children}
      </button>
    );
  };
  return {
    DropdownMenu: Passthrough,
    DropdownMenuTrigger: Passthrough,
    DropdownMenuContent: Passthrough,
    DropdownMenuLabel: Passthrough,
    DropdownMenuSeparator: () => <hr />,
    DropdownMenuItem: Item,
    DropdownMenuSub: Passthrough,
    DropdownMenuSubTrigger: Passthrough,
    DropdownMenuSubContent: Passthrough,
    DropdownMenuPortal: Passthrough,
  };
});

const user = { name: 'Ada Lovelace', email: 'ada@example.test' };

describe('UserMenu', () => {
  it('names the signed-in account on the trigger and in the menu', () => {
    render(<UserMenu user={user} onLogout={jest.fn()} onSwitchAccount={jest.fn()} />);

    const trigger = screen.getByRole('button', { name: 'Account: Ada Lovelace, ada@example.test' });
    expect(trigger).toHaveAttribute('title', 'ada@example.test');
    expect(trigger).toHaveTextContent('AL');
    expect(screen.getByText('Signed in as')).toBeInTheDocument();
    expect(screen.getByText('ada@example.test')).toBeInTheDocument();
  });

  it('shows the email once when the account has no name', () => {
    render(<UserMenu user={{ email: 'admin@example.test' }} onLogout={jest.fn()} />);

    expect(screen.getByRole('button', { name: 'Account: admin' })).toHaveTextContent('AD');
    expect(screen.getAllByText('admin@example.test')).toHaveLength(1);
  });

  it('starts the chooser from «Switch account»', () => {
    const onSwitchAccount = jest.fn();
    render(<UserMenu user={user} onLogout={jest.fn()} onSwitchAccount={onSwitchAccount} />);

    fireEvent.click(screen.getByRole('menuitem', { name: /Switch account/ }));

    expect(onSwitchAccount).toHaveBeenCalledTimes(1);
    expect(onSwitchAccount).toHaveBeenCalledWith('select_account');
  });

  it('forces credentials again from «Sign in as someone else»', () => {
    const onSwitchAccount = jest.fn();
    render(<UserMenu user={user} onLogout={jest.fn()} onSwitchAccount={onSwitchAccount} />);

    fireEvent.click(screen.getByRole('menuitem', { name: /Sign in as someone else/ }));

    expect(onSwitchAccount).toHaveBeenCalledWith('login');
  });

  it('offers no switching where none is possible, and still signs out', () => {
    const onLogout = jest.fn();
    render(<UserMenu user={user} onLogout={onLogout} />);

    expect(screen.queryByText('Switch account')).not.toBeInTheDocument();
    expect(screen.queryByText('Sign in as someone else')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('menuitem', { name: /Sign out/ }));
    expect(onLogout).toHaveBeenCalledTimes(1);
  });

  it('links to the Teams page, which the top navigation does not', () => {
    render(<UserMenu user={user} onLogout={jest.fn()} />);

    expect(screen.getByRole('link', { name: /Teams/ })).toHaveAttribute('href', '/teams');
  });
});
