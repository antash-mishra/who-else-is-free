/**
 * Shared plan links: `https://weifapp.com/p/{code}` or
 * `https://weifapp.com/p/{code}/{slug}` (the slug is for humans and ignored),
 * plus `weif://p/{code}` and the `www.` host. The Play install referrer carries
 * the same code as `plan={code}`. On iOS the plan page copies its link to the
 * clipboard when the App Store button is tapped, and the first launch offers to
 * paste it (`clipboard`).
 */

export type PlanLinkVia = 'link' | 'install_referrer' | 'clipboard';

const PLAN_LINK_HOSTS = new Set(['weifapp.com', 'www.weifapp.com']);
const PLAN_LINK_SCHEME = 'weif';
// Share codes are short random values; accept a generous URL-safe range so a
// server-side length change does not silently break old app builds.
const PLAN_CODE_PATTERN = /^[A-Za-z0-9_-]{4,64}$/;

export const isValidPlanCode = (code: string): boolean => PLAN_CODE_PATTERN.test(code);

const codeFromPathSegments = (segments: string[]): string | null => {
  if (segments.length < 2 || segments.length > 3 || segments[0] !== 'p') {
    return null;
  }
  const code = safeDecode(segments[1]);
  return code && isValidPlanCode(code) ? code : null;
};

const safeDecode = (value: string): string | null => {
  try {
    return decodeURIComponent(value);
  } catch {
    return null;
  }
};

/**
 * Returns the share code of a plan link, or null for any other URL (other
 * hosts or paths, Expo dev-client URLs, malformed input).
 */
export const parsePlanLinkUrl = (url: string | null | undefined): string | null => {
  if (!url) return null;
  const match = /^([a-z][a-z0-9+.-]*):\/\/([^/?#]*)([^?#]*)/i.exec(url.trim());
  if (!match) return null;
  const scheme = match[1].toLowerCase();
  const authority = match[2].toLowerCase();
  const path = match[3];

  let segments: string[];
  if (scheme === 'https') {
    // Drop an explicit default port; reject credentials or other ports.
    const host = authority.replace(/:443$/, '');
    if (!PLAN_LINK_HOSTS.has(host)) return null;
    segments = path.split('/').filter(Boolean);
  } else if (scheme === PLAN_LINK_SCHEME) {
    // weif://p/{code} parses "p" as the host; weif:///p/{code} has it in the path.
    segments = [authority, ...path.split('/')].filter(Boolean);
  } else {
    return null;
  }
  return codeFromPathSegments(segments);
};

/**
 * Returns the share code of the first plan link in pasted text: the whole text
 * when it is a link, otherwise the first whitespace-separated word that is
 * (a share message such as "Join my plan https://weifapp.com/p/x7Kq2m").
 */
export const parsePlanLinkText = (text: string | null | undefined): string | null => {
  if (!text) return null;
  const whole = parsePlanLinkUrl(text);
  if (whole) return whole;
  for (const word of text.split(/\s+/)) {
    const code = parsePlanLinkUrl(word);
    if (code) return code;
  }
  return null;
};

/**
 * Reads `plan={code}` from a Play install referrer string (for example
 * `plan%3Dx7Kq2m` or `utm_source=web&plan=x7Kq2m`). The referrer may arrive
 * URL-encoded once more, so decode it before splitting.
 */
export const parseInstallReferrerPlanCode = (
  referrer: string | null | undefined,
): string | null => {
  if (!referrer) return null;
  let decoded = referrer.trim();
  // Undo up to two layers of encoding (the Play URL encodes the referrer).
  for (let i = 0; i < 2 && /%[0-9a-f]{2}/i.test(decoded); i += 1) {
    const next = safeDecode(decoded);
    if (next == null) return null;
    decoded = next;
  }
  for (const pair of decoded.split('&')) {
    const separator = pair.indexOf('=');
    if (separator <= 0) continue;
    const key = pair.slice(0, separator).trim();
    if (key !== 'plan') continue;
    const value = pair.slice(separator + 1).trim();
    return isValidPlanCode(value) ? value : null;
  }
  return null;
};
