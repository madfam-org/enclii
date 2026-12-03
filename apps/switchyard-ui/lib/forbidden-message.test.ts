/**
 * 403 explanations: a per-project role refusal names the role and project
 * (the API's own sentence); platform operations name the rank; anything
 * else keeps the generic message.
 */
import { forbiddenMessage } from './api';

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
