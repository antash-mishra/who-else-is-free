// Wording, dates and small pieces that several views share.

import { h } from './dom.js';

const DAY_MS = 24 * 60 * 60 * 1000;
const LOCALE = 'en-US';

// ---------- Words and dates ----------

export const plural = (n, one, many) => `${n} ${n === 1 ? one : many}`;
export const joinParts = (...parts) => parts.filter(Boolean).join(' · ');
export const firstName = (name) => name.trim().split(/\s+/)[0] || name;
export const planType = (event) => (event.group_type === 'Single' ? '1:1' : 'Group');

const clock = (date) => date.toLocaleTimeString(LOCALE, { hour: 'numeric', minute: '2-digit' });

/** Whole calendar days from today in the viewer's timezone; negative is past. */
function daysFromToday(date) {
  const now = new Date();
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate());
  const day = new Date(date.getFullYear(), date.getMonth(), date.getDate());
  return Math.round((day - today) / DAY_MS);
}

function calendarDate(date, options) {
  const year = date.getFullYear() === new Date().getFullYear() ? undefined : 'numeric';
  return date.toLocaleDateString(LOCALE, { month: 'short', day: 'numeric', year, ...options });
}

export function planTime(startsAt) {
  if (!startsAt) return 'No time set';
  const date = new Date(startsAt);
  const days = daysFromToday(date);
  let day = calendarDate(date, { weekday: 'short' });
  if (days === 0) day = 'Today';
  else if (days === 1) day = 'Tomorrow';
  else if (days > 1 && days < 7) day = date.toLocaleDateString(LOCALE, { weekday: 'short' });
  return `${day}, ${clock(date)}`;
}

export function messageTime(createdAt) {
  const date = new Date(createdAt);
  const days = daysFromToday(date);
  if (days >= 0) return clock(date);
  let day = calendarDate(date);
  if (days === -1) day = 'Yesterday';
  else if (days > -7) day = date.toLocaleDateString(LOCALE, { weekday: 'short' });
  return `${day}, ${clock(date)}`;
}

export function timeAgo(time) {
  const minutes = Math.floor((Date.now() - new Date(time)) / 60000);
  if (minutes < 1) return 'just now';
  if (minutes < 60) return `${minutes} min ago`;
  if (minutes < 24 * 60) return `${Math.floor(minutes / 60)} h ago`;
  return `${plural(Math.floor(minutes / (24 * 60)), 'day', 'days')} ago`;
}

// ---------- Shared pieces ----------

export function button(cls, act, attrs, ...children) {
  return h('button', { type: 'button', class: cls, 'data-act': act, ...attrs }, ...children);
}

/** Old avatars are stored as bare base64, as src/utils/avatar.ts handles too. */
function avatarSource(url) {
  const value = (url || '').trim();
  if (!value || value.startsWith('http://')) return null;
  return /^(https:|data:)/.test(value) ? value : `data:image/jpeg;base64,${value}`;
}

// People see the first letters of up to two names until a photo loads.
export function avatar(state, person, size) {
  const src = avatarSource(person.avatar_url);
  const words = (person.name || '?').trim().split(/\s+/);
  const initials = words.map((word) => [...word][0]?.toUpperCase() ?? '').slice(0, 2);
  return h(
    'span',
    { class: `ad-avatar s${size} g${Math.abs(person.id) % 10}`, 'aria-hidden': true },
    src && !state.brokenImages.has(src) ? h('img', { src, alt: '' }) : initials.join('') || '?',
  );
}

export function cover(state, url) {
  return url && !state.brokenImages.has(url) && h('img', { src: url, alt: '' });
}

export function empty(title, text, ...actions) {
  return h('div', { class: 'ad-empty' }, h('h2', {}, title), text && h('p', {}, text), ...actions);
}

export const loading = (text) =>
  h('div', { class: 'ad-empty', role: 'status', key: 'loading' }, h('p', {}, text));

export const loadError = (title) =>
  empty(
    title,
    'Check your connection. This page keeps trying.',
    button('ad-btn secondary sm', 'retry', {}, 'Try again'),
  );

/** A join request nobody has answered, or messages nobody has read. */
export const needsReply = ({ pending_requests: requests, unread_messages: unread }) =>
  requests > 0 || unread > 0;

/** Whether something on a plan hasn't been looked at yet, on this browser for requests. */
export const hasNews = (state, event) =>
  event.unread_messages > 0 || event.newest_request_id > (state.seenRequests[event.id] || 0);

/** The blue dot; its label is the tooltip and what screen readers say. */
export const newDot = (label = 'New update') =>
  h('span', { class: 'ad-dot', role: 'img', 'aria-label': label, title: label });
