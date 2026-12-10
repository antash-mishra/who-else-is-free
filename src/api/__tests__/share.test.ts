/* global Response */
import { ApiError } from '@api/errors';
import { createPlanShareLink } from '@api/share';

jest.mock('@api/config', () => ({ API_BASE_URL: 'http://localhost:8080' }));

const response = (payload: unknown, status = 200) =>
  new Response(JSON.stringify(payload), { status });
const link = { code: 'x7Kq2m9P', url: 'https://weifapp.com/p/x7Kq2m9P/sunday-walk-and-talk' };

describe('createPlanShareLink', () => {
  it('posts to the plan share endpoint with the session token when signed in', async () => {
    const fetchImpl = jest.fn().mockResolvedValue(response(link));
    await expect(createPlanShareLink('42', { token: 'token', fetchImpl })).resolves.toEqual(link);
    expect(fetchImpl).toHaveBeenCalledWith(
      'http://localhost:8080/api/events/42/share',
      expect.objectContaining({ method: 'POST', headers: { Authorization: 'Bearer token' } }),
    );
  });

  it('works signed out without an Authorization header', async () => {
    const fetchImpl = jest.fn().mockResolvedValue(response(link));
    await createPlanShareLink(42, { token: null, fetchImpl });
    expect(fetchImpl.mock.calls[0][1].headers).toEqual({});
  });

  it('throws an ApiError with the status for a missing plan', async () => {
    const fetchImpl = jest.fn().mockResolvedValue(response({ code: 'event_not_found' }, 404));
    const error = await createPlanShareLink('42', { fetchImpl }).catch((err: unknown) => err);
    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(404);
  });

  it('rejects responses without a code or an https link', async () => {
    const fetchImpl = jest
      .fn()
      .mockResolvedValueOnce(response({ url: link.url }))
      .mockResolvedValueOnce(response({ code: 'x', url: 'javascript:alert(1)' }));
    await expect(createPlanShareLink('42', { fetchImpl })).rejects.toThrow(
      'Invalid plan share link response',
    );
    await expect(createPlanShareLink('42', { fetchImpl })).rejects.toThrow(
      'Invalid plan share link response',
    );
  });
});
