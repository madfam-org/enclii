'use client';

import type { LoginPrompt } from '@/contexts/auth-types';
import { ACCOUNT_SWITCH_ACTIONS, accountIdentity, type AccountUser } from '@/lib/account-identity';
import { AccountAvatar } from './user-menu';

interface AccountPanelProps {
  user: AccountUser | null;
  onLogout: () => void;
  /** Omit where sign-in cannot end on a different account; see UserMenu. */
  onSwitchAccount?: (prompt: LoginPrompt) => void;
}

/**
 * The account block of the mobile menu: who is signed in, the two ways to
 * another account, and sign out. The same actions the desktop account menu
 * carries, laid out as full-width rows for touch.
 */
export function AccountPanel({ user, onLogout, onSwitchAccount }: AccountPanelProps) {
  const identity = accountIdentity(user);

  return (
    <div>
      <div className="flex items-center gap-3 px-3 py-2">
        <AccountAvatar identity={identity} className="h-9 w-9 text-xs" />
        <div className="min-w-0">
          <p className="text-muted-foreground text-xs">Signed in as</p>
          <p className="text-foreground truncate text-sm font-medium" title={identity.primary}>
            {identity.primary}
          </p>
          {identity.secondary && (
            <p className="text-muted-foreground truncate text-xs" title={identity.secondary}>
              {identity.secondary}
            </p>
          )}
        </div>
      </div>
      {onSwitchAccount && (
        <div className="mt-2 space-y-1">
          {ACCOUNT_SWITCH_ACTIONS.map((action) => (
            <button
              key={action.prompt}
              type="button"
              onClick={() => onSwitchAccount(action.prompt)}
              className="hover:bg-accent focus-visible:ring-enclii-blue w-full rounded-md px-3 py-2 text-left transition-colors focus-visible:outline-none focus-visible:ring-2"
            >
              <span className="text-foreground block text-sm font-medium">{action.label}</span>
              <span className="text-muted-foreground block text-xs">{action.hint}</span>
            </button>
          ))}
        </div>
      )}
      <button
        type="button"
        onClick={onLogout}
        className="text-status-error-muted-foreground hover:bg-status-error-muted focus-visible:ring-status-error mt-2 w-full rounded-md px-3 py-2 text-left text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-2"
      >
        Sign out
      </button>
    </div>
  );
}
