import { StackActions } from '@react-navigation/native';

import type { UserEvent } from '@api/mappers/events';
import { fetchSharedPlan, SharedPlanResolution } from '@api/sharedPlan';
import type { RootStackParamList } from '@navigation/types';
import { trackEvent } from '@services/analytics';
import { logger } from '@services/logger';
import { parsePlanLinkUrl, PlanLinkVia } from '@utils/planLink';

import type { NavigationContainerRefWithCurrent } from '@react-navigation/native';

/**
 * Plan links arrive at any point in the launch (during the splash, during a
 * new user's onboarding, or while the app is open on any screen). They are
 * captured here as one pending link, resolved against the share endpoint
 * straight away, and opened by `usePendingPlanLinkOpener` once Main is mounted
 * and the launch bloom has faded.
 */

export type PlanLinkResult = SharedPlanResolution | { state: 'error'; code: string };

export type PendingPlanLink = {
  code: string;
  via: PlanLinkVia;
  /** Analytics: false when reopening a plan the user already arrived on (after onboarding). */
  track: boolean;
  result: Promise<PlanLinkResult>;
};

type Listener = () => void;

let pendingLink: PendingPlanLink | null = null;
const listeners = new Set<Listener>();
// Whether any plan link was queued since the app started, opened or not.
let receivedPlanLink = false;
// Settles once the launch URL and install referrer have been read.
let launchCapture: Promise<void> = Promise.resolve();

const resolvePlanCode = (code: string): Promise<PlanLinkResult> =>
  fetchSharedPlan(code).catch((error: unknown) => {
    logger.warn('plan link: could not resolve share code', error);
    return { state: 'error' as const, code };
  });

/** Queues a plan link (the latest wins) and starts resolving it immediately. */
export const queuePlanLink = ({
  code,
  via,
  track = true,
}: {
  code: string;
  via: PlanLinkVia;
  track?: boolean;
}) => {
  pendingLink = { code, via, track, result: resolvePlanCode(code) };
  receivedPlanLink = true;
  listeners.forEach((listener) => listener());
};

/** Queues the URL if it is a plan link. Returns whether it was one. */
export const queuePlanLinkUrl = (url: string | null | undefined): boolean => {
  const code = parsePlanLinkUrl(url);
  if (!code) return false;
  queuePlanLink({ code, via: 'link' });
  return true;
};

export const hasPendingPlanLink = () => pendingLink != null;

/** True once any plan link (launch URL, tapped link, referrer, clipboard) was queued this launch. */
export const hasReceivedPlanLink = () => receivedPlanLink;

/** Records the launch capture so later first-launch checks can wait for it. */
export const setLaunchPlanLinkCapture = (capture: Promise<void>) => {
  launchCapture = capture.catch(() => undefined);
};

/** Resolves once the launch URL and install referrer have been read. */
export const whenLaunchPlanLinksCaptured = () => launchCapture;

export const takePendingPlanLink = (): PendingPlanLink | null => {
  const link = pendingLink;
  pendingLink = null;
  return link;
};

export const subscribePendingPlanLink = (listener: Listener) => {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
};

// Event Details loads plans from the events list or, signed in, by id. A
// signed-out viewer opening a plan outside their Discover list has neither,
// so the shared plan's public snapshot is kept for the screen to fall back on.
const sharedPlanSnapshots = new Map<string, UserEvent>();

export const getSharedPlanSnapshot = (eventId: string): UserEvent | undefined =>
  sharedPlanSnapshots.get(eventId);

export type PlanLinkNavigator = Pick<
  NavigationContainerRefWithCurrent<RootStackParamList>,
  'isReady' | 'navigate' | 'dispatch'
>;

/** Routes a resolved plan link. Every outcome ends on a usable screen. */
export const routePlanLinkResult = (
  link: Pick<PendingPlanLink, 'via' | 'track'>,
  result: PlanLinkResult,
  navigator: PlanLinkNavigator,
) => {
  if (result.state !== 'error' && link.track) {
    trackEvent('plan_link_open', { via: link.via, state: result.state }).catch(() => undefined);
  }
  if (!navigator.isReady()) return;

  switch (result.state) {
    case 'live':
      sharedPlanSnapshots.set(result.event.id, result.event);
      navigator.dispatch(
        StackActions.push('EventDetails', {
          eventId: result.event.id,
          origin: 'Events',
          shareCode: result.code,
          openJoinSheet: true,
        }),
      );
      break;
    case 'ended':
    case 'unavailable':
      // Same notice as ended or deleted plans opened from notifications.
      navigator.navigate('Main', {
        screen: 'Events',
        params: { notificationNotice: 'unavailable' },
      });
      break;
    case 'error':
      navigator.navigate('Main', { screen: 'Events' });
      break;
  }
};

export const openPlanLink = async (link: PendingPlanLink, navigator: PlanLinkNavigator) => {
  const result = await link.result;
  routePlanLinkResult(link, result, navigator);
  return result;
};

/** Test-only reset of module state. */
export const resetPlanLinksForTests = () => {
  pendingLink = null;
  receivedPlanLink = false;
  launchCapture = Promise.resolve();
  listeners.clear();
  sharedPlanSnapshots.clear();
};
