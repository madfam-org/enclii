import type { LoginPrompt } from '@/contexts/auth-types';

/**
 * How the signed-in account is shown wherever the console names it: the
 * account menu, the mobile menu and the Teams page.
 *
 * An operator can hold more than one account on the same identity provider.
 * The default sign-in reuses the provider's browser session without asking,
 * so the console has to say which account that turned out to be, and offer
 * the way to another one, from inside the app.
 */
export interface AccountIdentity {
  /** The line that names the account: the name, or the email when no name is set. */
  primary: string;
  /** The email, when it is not already the primary line. */
  secondary: string | null;
  /** Up to two letters for the avatar; empty when nothing usable is known. */
  initials: string;
}

export interface AccountUser {
  name?: string | null;
  email?: string | null;
}

const LETTER_OR_DIGIT = /[\p{L}\p{N}]/u;

function firstLetter(word: string): string {
  for (const character of word) {
    if (LETTER_OR_DIGIT.test(character)) return character;
  }
  return '';
}

function initialsFromName(name: string): string {
  const words = name.split(/\s+/).filter((word) => firstLetter(word) !== '');
  if (words.length === 0) return '';
  if (words.length === 1) return firstLetter(words[0]);
  return firstLetter(words[0]) + firstLetter(words[words.length - 1]);
}

/**
 * Two letters from the part before the `@`. Two, not one, because accounts on
 * one domain often share a first letter, and the avatar is the only identity
 * shown at widths where the name is hidden.
 */
function initialsFromEmail(email: string): string {
  const local = email.split('@')[0] ?? '';
  let initials = '';
  for (const character of local) {
    if (LETTER_OR_DIGIT.test(character)) initials += character;
    if (initials.length === 2) break;
  }
  return initials;
}

export function accountIdentity(user: AccountUser | null | undefined): AccountIdentity {
  const name = user?.name?.trim() ?? '';
  const email = user?.email?.trim() ?? '';
  const initials = (initialsFromName(name) || initialsFromEmail(email)).toUpperCase();

  if (name && email && name.toLowerCase() !== email.toLowerCase()) {
    return { primary: name, secondary: email, initials };
  }
  return { primary: name || email || 'Account', secondary: null, initials };
}

export interface AccountSwitchAction {
  prompt: LoginPrompt;
  label: string;
  hint: string;
}

/**
 * The two ways to another account, with the same labels the login page uses.
 * `select_account` asks the identity provider for its account chooser;
 * `login` makes it ask for credentials again.
 */
export const ACCOUNT_SWITCH_ACTIONS: readonly AccountSwitchAction[] = [
  { prompt: 'select_account', label: 'Switch account', hint: 'Choose another account' },
  { prompt: 'login', label: 'Sign in as someone else', hint: 'Enter different credentials' },
];
