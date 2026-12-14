import { formatTimeAmPm, parseDateKey, timeStringToMinutes } from './dateTime';
import { getScheduledAtMillis } from './eventSchedule';

export type PlanShareMessageInput = {
  title: string;
  url: string;
  /** ISO 8601 UTC start time; preferred over the legacy date/time pair. */
  scheduledAt?: string | null;
  /** Legacy `YYYY-MM-DD` plan date. */
  eventDate?: string | null;
  /** Legacy display time such as `7:00 AM` or `19:00`. */
  time?: string | null;
  /** Host or member: the message invites ("Join me"); everyone else recommends. */
  isParticipant: boolean;
};

const resolvePlanStart = ({
  scheduledAt,
  eventDate,
  time,
}: Pick<PlanShareMessageInput, 'scheduledAt' | 'eventDate' | 'time'>): {
  date: Date;
  hasTime: boolean;
} | null => {
  const scheduledTime = getScheduledAtMillis(scheduledAt);
  if (scheduledTime != null) {
    return { date: new Date(scheduledTime), hasTime: true };
  }
  const day = eventDate ? parseDateKey(eventDate) : null;
  if (!day) {
    return null;
  }
  const minutes = time ? timeStringToMinutes(time) : null;
  if (minutes == null) {
    return { date: day, hasTime: false };
  }
  day.setHours(Math.floor(minutes / 60), minutes % 60, 0, 0);
  return { date: day, hasTime: true };
};

/**
 * Plan time for share messages, in the sharer's time zone: `14 Dec, Sun, 7 AM`
 * (`7:30 AM` keeps its minutes). Day first: "Sun 14 Dec" was misread as a
 * weekday plus a different date. Matches the link preview's date. Same weekday/day/month parts and 12-hour
 * clock as the app's other date labels, written as prose for a chat message.
 */
export const formatPlanShareDateTime = (
  input: Pick<PlanShareMessageInput, 'scheduledAt' | 'eventDate' | 'time'>,
): string | null => {
  const start = resolvePlanStart(input);
  if (!start) {
    return null;
  }
  const { date, hasTime } = start;
  const weekday = date.toLocaleString('en-US', { weekday: 'short' });
  const month = date.toLocaleString('en-US', { month: 'short' });
  const dayLabel = `${date.getDate()} ${month}, ${weekday}`;
  if (!hasTime) {
    return dayLabel;
  }
  const timeLabel = formatTimeAmPm(date.getHours(), date.getMinutes()).replace(':00 ', ' ');
  return `${dayLabel}, ${timeLabel}`;
};

/**
 * Plain-text share message with the link on its own line. The link lives in
 * the text (not `Share.share`'s `url`), so every target app receives both.
 */
export const buildPlanShareMessage = (input: PlanShareMessageInput): string => {
  const title = input.title.trim();
  const when = formatPlanShareDateTime(input);
  const whenSuffix = when ? ` on ${when}` : '';
  const line = input.isParticipant
    ? `Join me for ${title}${whenSuffix}`
    : `Check out ${title}${whenSuffix} on weif`;
  return `${line}\n${input.url}`;
};
