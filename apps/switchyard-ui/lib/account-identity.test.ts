import { ACCOUNT_SWITCH_ACTIONS, accountIdentity } from './account-identity';

describe('accountIdentity', () => {
  it('names the account by its name and keeps the email as the second line', () => {
    expect(accountIdentity({ name: 'Ada Lovelace', email: 'ada@example.test' })).toEqual({
      primary: 'Ada Lovelace',
      secondary: 'ada@example.test',
      initials: 'AL',
    });
  });

  it('uses the first and last word of a longer name', () => {
    expect(accountIdentity({ name: '  María José  de la Cruz ', email: 'mj@example.test' }).initials).toBe('MC');
  });

  it('falls back to the email, with two letters so same-domain accounts differ', () => {
    const admin = accountIdentity({ email: 'admin@example.test' });
    const alex = accountIdentity({ email: 'alex@example.test' });
    expect(admin).toEqual({ primary: 'admin@example.test', secondary: null, initials: 'AD' });
    expect(alex.initials).toBe('AL');
    expect(admin.initials).not.toBe(alex.initials);
  });

  it('skips punctuation in the local part', () => {
    expect(accountIdentity({ email: '.j-doe@example.test' }).initials).toBe('JD');
  });

  it('does not repeat an email that was stored as the name', () => {
    expect(accountIdentity({ name: 'Ops@Example.test', email: 'ops@example.test' })).toEqual({
      primary: 'Ops@Example.test',
      secondary: null,
      initials: 'O',
    });
  });

  it('has a neutral answer when nothing is known', () => {
    expect(accountIdentity(null)).toEqual({ primary: 'Account', secondary: null, initials: '' });
    expect(accountIdentity({ name: '  ', email: '' }).initials).toBe('');
  });
});

describe('ACCOUNT_SWITCH_ACTIONS', () => {
  it('offers the chooser and the forced re-entry, in that order', () => {
    expect(ACCOUNT_SWITCH_ACTIONS.map((action) => [action.prompt, action.label])).toEqual([
      ['select_account', 'Switch account'],
      ['login', 'Sign in as someone else'],
    ]);
  });
});
