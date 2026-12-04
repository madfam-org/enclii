/**
 * 403 explanations: a per-project role refusal names the role and project
 * (the API's own sentence); platform operations name the rank; anything
 * else keeps the generic message.
 */
import { forbiddenMessage, isPlatformRankRefusal } from './api';

describe('forbiddenMessage', () => {
  it('uses the API sentence for a project-role refusal', () => {
    const msg = forbiddenMessage({
      error: {
        code: 'PROJECT_ROLE_REQUIRED',
        message:
          'This action needs the "admin" role on project "example"; your role there is "developer".',
        details: { project: 'example', required_role: 'admin', project_role: 'developer' },
      },
    });
    expect(msg).toContain('"admin" role on project "example"');
    expect(msg).toContain('can change your role');
  });

  it('names the platform rank for platform operations', () => {
    const msg = forbiddenMessage({
      error: 'Forbidden',
      message: 'platform_admin rank required for platform operations (ADR-003)',
    });
    expect(msg).toContain('platform_admin');
  });

  it('falls back to the generic message', () => {
    expect(forbiddenMessage({})).toMatch(/^Access denied/);
    expect(forbiddenMessage(null)).toMatch(/^Access denied/);
    expect(forbiddenMessage({ error: { code: 'FORBIDDEN', message: 'x' } })).toMatch(/^Access denied/);
  });
});

// The Resend column on /domains reads POST /v1/providers/resend/domains, which
// the API answers only for the platform rank: that refusal hides the column
// and shows a note; any other failure does not.
describe('isPlatformRankRefusal', () => {
  it('recognises the refusal for a caller without the platform rank', () => {
    const err = new Error(
      forbiddenMessage({
        error: 'Forbidden',
        message: 'platform_admin rank required for platform operations (ADR-003)',
      }),
    );
    expect(isPlatformRankRefusal(err)).toBe(true);
  });

  it('does not treat other failures as a rank refusal', () => {
    expect(isPlatformRankRefusal(new Error('API request failed: 502 Bad Gateway'))).toBe(false);
    expect(isPlatformRankRefusal(new Error(forbiddenMessage({})))).toBe(false);
    expect(isPlatformRankRefusal('platform_admin')).toBe(false);
  });
});
