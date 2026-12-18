'use client';

interface InvitationAccountNoteProps {
  /** The signed-in address: the only one whose invitations the page lists. */
  email: string;
  /** Omit where sign-in cannot end on a different account. */
  onSwitchAccount?: () => void;
}

/**
 * Shown on the Teams page when no invitation is listed. Invitations are
 * addressed to one email, and sign-in can land on another of the visitor's
 * accounts without asking, so an expected invitation looks missing. The note
 * names the account and offers the way to the other one.
 */
export function InvitationAccountNote({ email, onSwitchAccount }: InvitationAccountNoteProps) {
  return (
    <p className="text-muted-foreground mb-8 max-w-prose text-sm">
      No pending invitations for{' '}
      <span className="text-foreground font-medium [overflow-wrap:anywhere]">{email}</span>. An invitation sent to
      another address shows only while you are signed in with that address.
      {onSwitchAccount && (
        <>
          {' '}
          <button
            type="button"
            onClick={onSwitchAccount}
            className="text-primary focus-visible:ring-ring rounded-sm font-medium underline underline-offset-4 hover:no-underline focus-visible:outline-none focus-visible:ring-2"
          >
            Switch account
          </button>
        </>
      )}
    </p>
  );
}
