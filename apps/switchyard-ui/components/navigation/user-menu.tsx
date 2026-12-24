'use client';

import Link from 'next/link';
import {
  ArrowLeftRight,
  Check,
  ChevronDown,
  CreditCard,
  LogOut,
  Monitor,
  Moon,
  Settings,
  Sun,
  User,
  UserPlus,
  Users,
} from 'lucide-react';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  DropdownMenuSub,
  DropdownMenuSubTrigger,
  DropdownMenuSubContent,
  DropdownMenuPortal,
} from "@enclii/ui-components/dropdown-menu";
import { useTheme } from 'next-themes';
import type { LoginPrompt } from '@/contexts/auth-types';
import {
  ACCOUNT_SWITCH_ACTIONS,
  accountIdentity,
  type AccountIdentity,
  type AccountUser,
} from '@/lib/account-identity';

interface UserMenuProps {
  user: AccountUser | null;
  onLogout: () => void;
  /**
   * Starts a sign-in that can end on a different account. Omit it where the
   * console cannot offer one (local sign-in has no identity-provider session
   * to switch); the two items are then not shown.
   */
  onSwitchAccount?: (prompt: LoginPrompt) => void;
}

const SWITCH_ICONS = {
  select_account: ArrowLeftRight,
  login: UserPlus,
} as const;

/** The round avatar: initials, or the person icon when nothing is known. */
export function AccountAvatar({ identity, className = '' }: { identity: AccountIdentity; className?: string }) {
  return (
    <span
      aria-hidden="true"
      className={`bg-primary/10 text-foreground flex h-7 w-7 shrink-0 items-center justify-center rounded-full text-[11px] font-semibold leading-none tracking-wide ${className}`}
    >
      {identity.initials || <User className="h-4 w-4" />}
    </span>
  );
}

export function UserMenu({ user, onLogout, onSwitchAccount }: UserMenuProps) {
  const { theme, setTheme } = useTheme();
  const identity = accountIdentity(user);
  const triggerName = user?.name?.trim() || user?.email?.split('@')[0] || 'Account';
  const accountLabel = identity.secondary
    ? `Account: ${triggerName}, ${identity.secondary}`
    : `Account: ${triggerName}`;

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          aria-label={accountLabel}
          title={user?.email || undefined}
          className="hover:bg-accent focus-visible:ring-enclii-blue data-[state=open]:bg-accent flex items-center gap-2 rounded-md px-2 py-1.5 text-sm transition-colors focus-visible:outline-none focus-visible:ring-2"
        >
          <AccountAvatar identity={identity} />
          <span className="text-muted-foreground hidden max-w-[140px] truncate xl:block">
            {triggerName}
          </span>
          <ChevronDown aria-hidden="true" className="text-muted-foreground hidden h-3.5 w-3.5 xl:block" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-64">
        <DropdownMenuLabel>
          <div className="flex flex-col gap-0.5">
            <span className="text-muted-foreground text-xs font-normal">Signed in as</span>
            <span className="truncate font-medium" title={identity.primary}>{identity.primary}</span>
            {identity.secondary && (
              <span className="text-muted-foreground truncate text-xs font-normal" title={identity.secondary}>
                {identity.secondary}
              </span>
            )}
          </div>
        </DropdownMenuLabel>
        <DropdownMenuSeparator />
        <DropdownMenuItem asChild>
          <Link href="/teams" className="cursor-pointer">
            <Users className="mr-2 h-4 w-4" />
            Teams
          </Link>
        </DropdownMenuItem>
        <DropdownMenuItem asChild>
          <Link href="/usage" className="cursor-pointer">
            <CreditCard className="mr-2 h-4 w-4" />
            Usage
          </Link>
        </DropdownMenuItem>
        <DropdownMenuItem asChild>
          <Link href="/settings" className="cursor-pointer">
            <Settings className="mr-2 h-4 w-4" />
            Settings
          </Link>
        </DropdownMenuItem>
        <DropdownMenuSub>
          <DropdownMenuSubTrigger>
            <Sun className="mr-2 h-4 w-4" />
            Theme
          </DropdownMenuSubTrigger>
          <DropdownMenuPortal>
            <DropdownMenuSubContent>
              <DropdownMenuItem onClick={() => setTheme('light')} className="cursor-pointer">
                <Sun className="mr-2 h-4 w-4" />
                Light
                {theme === 'light' && <Check aria-label="Selected" className="ml-auto h-3.5 w-3.5" />}
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => setTheme('dark')} className="cursor-pointer">
                <Moon className="mr-2 h-4 w-4" />
                Dark
                {theme === 'dark' && <Check aria-label="Selected" className="ml-auto h-3.5 w-3.5" />}
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => setTheme('system')} className="cursor-pointer">
                <Monitor className="mr-2 h-4 w-4" />
                System
                {theme === 'system' && <Check aria-label="Selected" className="ml-auto h-3.5 w-3.5" />}
              </DropdownMenuItem>
            </DropdownMenuSubContent>
          </DropdownMenuPortal>
        </DropdownMenuSub>
        {onSwitchAccount && (
          <>
            <DropdownMenuSeparator />
            {ACCOUNT_SWITCH_ACTIONS.map((action) => {
              const Icon = SWITCH_ICONS[action.prompt];
              return (
                <DropdownMenuItem
                  key={action.prompt}
                  onClick={() => onSwitchAccount(action.prompt)}
                  className="cursor-pointer items-start"
                >
                  <Icon className="mr-2 mt-0.5 h-4 w-4 shrink-0" />
                  <span className="flex flex-col">
                    <span>{action.label}</span>
                    <span className="text-muted-foreground text-xs">{action.hint}</span>
                  </span>
                </DropdownMenuItem>
              );
            })}
          </>
        )}
        <DropdownMenuSeparator />
        <DropdownMenuItem
          onClick={onLogout}
          className="text-status-error-muted-foreground focus:bg-status-error-muted focus:text-status-error-muted-foreground cursor-pointer"
        >
          <LogOut className="mr-2 h-4 w-4" />
          Sign out
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
