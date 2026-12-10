import { useCallback, useEffect, useRef, useState } from 'react';

import { Share } from 'react-native';

import { ApiError } from '@api/errors';
import { createPlanShareLink } from '@api/share';
import { useAuth } from '@context/AuthContext';
import { AnalyticsParams, trackEvent } from '@services/analytics';
import { triggerHaptic } from '@services/haptics';
import { logger } from '@services/logger';
import { buildPlanShareMessage } from '@utils/planShare';

export type SharePlanEntry = 'header' | 'menu' | 'post_create';

export type SharePlanTarget = {
  id: string;
  title: string;
  scheduledAt?: string | null;
  eventDate?: string | null;
  time?: string | null;
  /** Host or member of the plan. */
  isParticipant: boolean;
  /** Plan audience params from `getEventAnalyticsParams`; never the sharer's profile. */
  analyticsParams?: AnalyticsParams;
};

export type SharePlanOptions = {
  entry: SharePlanEntry;
  /** Defaults to a light tap; pass false when the pressed control already gave feedback. */
  haptic?: boolean;
  /**
   * Resolves when the screen is ready to present the system share sheet, e.g.
   * once the menu sheet it was opened from has closed. The link request starts
   * immediately and runs alongside it.
   */
  waitUntilReady?: Promise<void>;
};

export const SHARE_PLAN_ERROR = "Couldn't share this plan. Please try again.";
export const SHARE_PLAN_UNAVAILABLE_ERROR = "This plan isn't available anymore.";

// Share URLs do not depend on the viewer, so one request per plan serves the
// whole app session. Failed requests are dropped so the next tap retries.
const shareLinkCache = new Map<string, Promise<string>>();

/** Test hook: forget cached links. */
export const resetPlanShareLinkCache = () => shareLinkCache.clear();

/**
 * Shares a plan's public link through the native share sheet. Owns the
 * session link cache, analytics (`plan_share_open` / `plan_share_complete`),
 * haptics and a user-facing error label for the caller's `EventActionBadge`.
 */
export const useSharePlan = () => {
  const { token, authFetch } = useAuth();
  const [isSharing, setIsSharing] = useState(false);
  const [shareError, setShareError] = useState<string | null>(null);
  const inFlightRef = useRef(false);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const getShareUrl = useCallback(
    (eventId: string): Promise<string> => {
      const cached = shareLinkCache.get(eventId);
      if (cached) {
        return cached;
      }
      const request = createPlanShareLink(eventId, { token, fetchImpl: authFetch }).then(
        (link) => link.url,
      );
      shareLinkCache.set(eventId, request);
      request.catch(() => {
        if (shareLinkCache.get(eventId) === request) {
          shareLinkCache.delete(eventId);
        }
      });
      return request;
    },
    [authFetch, token],
  );

  const sharePlan = useCallback(
    async (target: SharePlanTarget, { entry, haptic = true, waitUntilReady }: SharePlanOptions) => {
      if (inFlightRef.current) {
        return;
      }
      inFlightRef.current = true;
      if (haptic) {
        triggerHaptic('light');
      }
      setShareError(null);
      setIsSharing(true);
      const analyticsParams = { ...target.analyticsParams, entry };
      trackEvent('plan_share_open', analyticsParams).catch(() => undefined);

      const urlRequest = getShareUrl(target.id);
      try {
        const [url] = await Promise.all([urlRequest, waitUntilReady]);
        const message = buildPlanShareMessage({
          title: target.title,
          url,
          scheduledAt: target.scheduledAt,
          eventDate: target.eventDate,
          time: target.time,
          isParticipant: target.isParticipant,
        });
        // The link stays inside `message`: Android ignores `url`, and on iOS
        // passing both duplicates the link or drops the text in WhatsApp.
        const result = await Share.share({ message });
        if (result.action === Share.sharedAction) {
          trackEvent('plan_share_complete', {
            ...analyticsParams,
            activity_type: result.activityType ?? undefined,
          }).catch(() => undefined);
        }
      } catch (err) {
        logger.warn('Failed to share plan', err);
        if (mountedRef.current) {
          setShareError(
            err instanceof ApiError && err.status === 404
              ? SHARE_PLAN_UNAVAILABLE_ERROR
              : SHARE_PLAN_ERROR,
          );
        }
      } finally {
        inFlightRef.current = false;
        if (mountedRef.current) {
          setIsSharing(false);
        }
      }
    },
    [getShareUrl],
  );

  const clearShareError = useCallback(() => setShareError(null), []);

  return { sharePlan, isSharing, shareError, clearShareError };
};
