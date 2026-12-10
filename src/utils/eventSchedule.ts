import { parseDateKey } from './dateTime';

export const getScheduledAtMillis = (scheduledAt?: string | null): number | null => {
  if (!scheduledAt) {
    return null;
  }
  const parsed = Date.parse(scheduledAt);
  return Number.isNaN(parsed) ? null : parsed;
};

/**
 * True while a plan has not started yet: its UTC `scheduledAt` is in the future,
 * or, for legacy plans without one, its date is today or later.
 */
export const isUpcomingEvent = (
  eventDate: string,
  scheduledAt?: string | null,
  now: Date = new Date(),
): boolean => {
  const scheduledTime = getScheduledAtMillis(scheduledAt);
  if (scheduledTime != null) {
    return scheduledTime > now.getTime();
  }

  // Fall back to legacy date-only check
  const parsedDate = parseDateKey(eventDate);
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate());
  if (!parsedDate) {
    return false;
  }
  return parsedDate.getTime() >= today.getTime();
};
