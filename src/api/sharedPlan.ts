/* global AbortSignal */

import { ApiError, requestJson } from '@api/client';
import { ApiEvent, mapApiEventToUserEvent, UserEvent } from '@api/mappers/events';

/** `event` matches one item of `GET /api/events`, plus the host's public bits. */
export type ApiSharedPlan = {
  code: string;
  url: string;
  state: 'live' | 'ended';
  event: ApiEvent & {
    host_first_name?: string;
    host_avatar_url?: string | null;
  };
};

export type SharedPlanResolution =
  | { state: 'live' | 'ended'; code: string; event: UserEvent }
  | { state: 'unavailable'; code: string };

const SHARED_PLAN_TIMEOUT_MS = 8_000;

/**
 * Resolves a plan link's share code through the public share endpoint. A 404
 * (unknown code, deleted plan, link turned off) resolves as `unavailable`;
 * network and server failures throw so the caller can fall back quietly.
 */
export const fetchSharedPlan = async (
  code: string,
  { signal }: { signal?: AbortSignal } = {},
): Promise<SharedPlanResolution> => {
  try {
    const payload = await requestJson<ApiSharedPlan>(`/api/share/${encodeURIComponent(code)}`, {
      timeoutMs: SHARED_PLAN_TIMEOUT_MS,
      signal,
    });
    if (!payload?.event || (payload.state !== 'live' && payload.state !== 'ended')) {
      throw new Error('Malformed shared plan response');
    }
    const { host_first_name: hostFirstName, host_avatar_url: hostAvatarUrl } = payload.event;
    const event = mapApiEventToUserEvent(payload.event);
    return {
      state: payload.state,
      code,
      event: {
        ...event,
        hostName: event.hostName || hostFirstName || '',
        hostAvatar: event.hostAvatar ?? hostAvatarUrl ?? undefined,
      },
    };
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) {
      return { state: 'unavailable', code };
    }
    throw err;
  }
};
