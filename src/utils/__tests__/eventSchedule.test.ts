import { isUpcomingEvent } from '@utils/eventSchedule';

describe('isUpcomingEvent', () => {
  const now = new Date(2025, 11, 14, 12, 0);

  it('compares the scheduled start time when present', () => {
    expect(isUpcomingEvent('2025-12-14', new Date(2025, 11, 14, 13, 0).toISOString(), now)).toBe(
      true,
    );
    expect(isUpcomingEvent('2025-12-14', new Date(2025, 11, 14, 11, 0).toISOString(), now)).toBe(
      false,
    );
  });

  it('keeps legacy date-only plans upcoming through their day', () => {
    expect(isUpcomingEvent('2025-12-14', undefined, now)).toBe(true);
    expect(isUpcomingEvent('2025-12-13', null, now)).toBe(false);
    expect(isUpcomingEvent('not-a-date', undefined, now)).toBe(false);
  });
});
