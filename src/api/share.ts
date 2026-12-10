/* global AbortSignal */
import { requestJson, RequestJsonOptions } from './client';

export type PlanShareLink = {
  code: string;
  url: string;
};

type PlanShareLinkPayload = {
  code?: unknown;
  url?: unknown;
};

/**
 * Creates (or returns the existing) public share link for a plan. The endpoint
 * is public; the bearer token is sent when signed in, like other requests.
 * Non-OK responses throw `ApiError` (404 `event_not_found` for a missing plan).
 */
export const createPlanShareLink = async (
  eventId: string | number,
  options: {
    token?: string | null;
    fetchImpl?: RequestJsonOptions['fetchImpl'];
    signal?: AbortSignal;
  } = {},
): Promise<PlanShareLink> => {
  const payload = await requestJson<PlanShareLinkPayload | undefined>(
    `/api/events/${encodeURIComponent(String(eventId))}/share`,
    {
      method: 'POST',
      token: options.token,
      fetchImpl: options.fetchImpl,
      signal: options.signal,
      errorMessage: "Couldn't create a link to this plan.",
    },
  );
  const code = payload?.code;
  const url = payload?.url;
  if (typeof code !== 'string' || !code || typeof url !== 'string' || !/^https:\/\//.test(url)) {
    throw new Error('Invalid plan share link response');
  }
  return { code, url };
};
