import fetchMock from 'jest-fetch-mock';

import { fetchSharedPlan } from '@api/sharedPlan';

jest.mock('@api/config', () => ({
  API_BASE_URL: 'http://localhost:8080',
  WS_BASE_URL: 'ws://localhost:8080',
  CHAT_ENABLED: true,
}));

const sharedEventPayload = {
  id: 42,
  title: 'Sunday walk and talk',
  location: 'Cubbon Park',
  time: '7:00 AM',
  gender: 'Any',
  min_age: 20,
  max_age: 35,
  date_label: 'Sun',
  event_date: '2026-12-14',
  group_type: 'Group',
  user_id: 9,
  host_name: 'Riya',
  host_avatar: null,
  cover_key: null,
  scheduled_at: '2026-12-14T01:30:00Z',
  host_first_name: 'Riya',
  host_avatar_url: 'https://weifapp.com/avatars/9.png',
};

describe('fetchSharedPlan', () => {
  beforeEach(() => fetchMock.resetMocks());

  it('maps a live plan through the events mapper', async () => {
    fetchMock.mockResponseOnce(
      JSON.stringify({
        code: 'x7Kq2m',
        url: 'https://weifapp.com/p/x7Kq2m/sunday-walk-and-talk',
        state: 'live',
        event: sharedEventPayload,
      }),
    );

    const result = await fetchSharedPlan('x7Kq2m');

    expect(fetchMock.mock.calls[0][0]).toBe('http://localhost:8080/api/share/x7Kq2m');
    expect(fetchMock.mock.calls[0][1]?.headers).toEqual({});
    expect(result).toMatchObject({
      state: 'live',
      code: 'x7Kq2m',
      event: {
        id: '42',
        title: 'Sunday walk and talk',
        ownerId: 9,
        hostName: 'Riya',
        hostAvatar: 'https://weifapp.com/avatars/9.png',
        groupType: 'Group',
      },
    });
  });

  it('reports an ended plan', async () => {
    fetchMock.mockResponseOnce(
      JSON.stringify({ code: 'x7Kq2m', url: '', state: 'ended', event: sharedEventPayload }),
    );

    await expect(fetchSharedPlan('x7Kq2m')).resolves.toMatchObject({ state: 'ended' });
  });

  it('treats a 404 as an unavailable plan', async () => {
    fetchMock.mockResponseOnce(JSON.stringify({ code: 'share_unavailable' }), { status: 404 });

    await expect(fetchSharedPlan('gone1234')).resolves.toEqual({
      state: 'unavailable',
      code: 'gone1234',
    });
  });

  it('throws on server and network failures', async () => {
    fetchMock.mockResponseOnce('oops', { status: 500 });
    await expect(fetchSharedPlan('x7Kq2m')).rejects.toThrow();

    fetchMock.mockRejectOnce(new Error('offline'));
    await expect(fetchSharedPlan('x7Kq2m')).rejects.toThrow('offline');
  });

  it('throws on a malformed body', async () => {
    fetchMock.mockResponseOnce(JSON.stringify({ state: 'live' }));
    await expect(fetchSharedPlan('x7Kq2m')).rejects.toThrow();
  });
});
