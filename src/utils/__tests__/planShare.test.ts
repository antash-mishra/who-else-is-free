import { buildPlanShareMessage, formatPlanShareDateTime } from '@utils/planShare';

const url = 'https://weifapp.com/p/x7Kq2m9P/sunday-walk-and-talk';
// 14 Dec 2025 is a Sunday; local-time constructors keep the test zone-independent.
const sundaySevenAm = new Date(2025, 11, 14, 7, 0).toISOString();

describe('formatPlanShareDateTime', () => {
  it('formats a scheduled start as weekday, day, month and a compact time', () => {
    expect(formatPlanShareDateTime({ scheduledAt: sundaySevenAm })).toBe('14 Dec, Sun, 7 AM');
  });

  it('keeps minutes when the plan does not start on the hour', () => {
    const start = new Date(2025, 11, 7, 19, 30).toISOString();
    expect(formatPlanShareDateTime({ scheduledAt: start })).toBe('7 Dec, Sun, 7:30 PM');
  });

  it('falls back to the legacy date and display time', () => {
    expect(formatPlanShareDateTime({ eventDate: '2025-12-14', time: '7:00 AM' })).toBe(
      '14 Dec, Sun, 7 AM',
    );
    expect(formatPlanShareDateTime({ eventDate: '2025-12-14', time: '19:00' })).toBe(
      '14 Dec, Sun, 7 PM',
    );
  });

  it('omits the time when it cannot be read, and the date when neither is valid', () => {
    expect(formatPlanShareDateTime({ eventDate: '2025-12-14', time: '' })).toBe('14 Dec, Sun');
    expect(formatPlanShareDateTime({ eventDate: 'soon', scheduledAt: 'bad' })).toBeNull();
  });
});

describe('buildPlanShareMessage', () => {
  it('invites as a host or member, with the link on its own line', () => {
    expect(
      buildPlanShareMessage({
        title: 'Sunday walk and talk',
        url,
        scheduledAt: sundaySevenAm,
        isParticipant: true,
      }),
    ).toBe(`Join me for Sunday walk and talk on 14 Dec, Sun, 7 AM\n${url}`);
  });

  it('recommends the plan for someone who is not in it', () => {
    expect(
      buildPlanShareMessage({
        title: 'Sunday walk and talk',
        url,
        scheduledAt: sundaySevenAm,
        isParticipant: false,
      }),
    ).toBe(`Check out Sunday walk and talk on 14 Dec, Sun, 7 AM on weif\n${url}`);
  });

  it('trims the title and skips an unknown date', () => {
    expect(
      buildPlanShareMessage({ title: '  Board games  ', url, eventDate: '', isParticipant: true }),
    ).toBe(`Join me for Board games\n${url}`);
  });
});
