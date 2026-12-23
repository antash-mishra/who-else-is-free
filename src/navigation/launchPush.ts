import type { NotificationActionResolution } from '@api/notifications';
import { type PushData, type PushNavigator, routeResolvedNotification } from '@context/pushRouting';
import { navigationRef } from '@navigation/navigationRef';
import { peekPendingPush, takePendingPush } from '@navigation/pendingPush';
import type { RootStackParamList } from '@navigation/types';

/**
 * Lets a push tapped while weif was closed open straight from the splash. The
 * splash asks the server where the tap leads (`useLaunchPush`) and, if the
 * answer is in when its white bloom covers the screen, mounts that screen over
 * Main in the same reset. Otherwise the tap stays pending and
 * `usePendingPushOpener` opens it from Main, reusing the request made here.
 */

/** Longest the splash is held for an answer beyond its normal time. */
export const LAUNCH_PUSH_MAX_WAIT_MS = 1500;

type LaunchRoute = { name: keyof RootStackParamList; params?: object };

type EarlyAnswer = {
  push: PushData;
  promise: Promise<NotificationActionResolution>;
  isSettled: boolean;
  resolution: NotificationActionResolution | null;
};

let early: EarlyAnswer | null = null;
let followUp: (() => void) | null = null;

export const resolveLaunchPush = (
  push: PushData,
  resolve: () => Promise<NotificationActionResolution>,
) => {
  if (early?.push === push) return;
  const answer: EarlyAnswer = { push, promise: resolve(), isSettled: false, resolution: null };
  early = answer;
  answer.promise.then(
    (resolution) => {
      answer.isSettled = true;
      answer.resolution = resolution;
    },
    () => {
      // Main asks again, so a passing failure gets a second chance before the alert.
      answer.isSettled = true;
      if (early === answer) early = null;
    },
  );
};

/** The splash's request for this tap, if it made one that has not failed. */
export const takeLaunchResolution = (push: PushData) => {
  if (early?.push !== push) return undefined;
  const { promise } = early;
  early = null;
  return promise;
};

/** Calls back once the tap's answer is in or the wait is up; at once without one. */
export const whenLaunchPushSettled = (callback: () => void): (() => void) => {
  if (!early || early.isSettled) {
    callback();
    return () => undefined;
  }
  let isDone = false;
  const finish = () => {
    if (isDone) return;
    isDone = true;
    clearTimeout(timer);
    callback();
  };
  const timer = setTimeout(finish, LAUNCH_PUSH_MAX_WAIT_MS);
  early.promise.then(finish, finish);
  return () => {
    isDone = true;
    clearTimeout(timer);
  };
};

/**
 * The screens to replace the splash with, or null to open Main and leave the tap
 * to it: nothing tapped, no answer yet, or an answer that belongs on Main itself.
 */
export const takeLaunchRoutes = (
  setActiveConversation: (id: number | null) => void,
): LaunchRoute[] | null => {
  const push = peekPendingPush();
  if (!push || early?.push !== push || !early.resolution) return null;

  const routes: LaunchRoute[] = [];
  let showSheet: (() => void) | null = null;
  let isLaunching = true;
  const navigate = ((name: keyof RootStackParamList, params?: object) => {
    if (isLaunching) routes.push({ name, params });
    else (navigationRef.navigate as (name: string, params?: object) => void)(name, params);
  }) as PushNavigator['navigate'];
  routeResolvedNotification(
    early.resolution,
    setActiveConversation,
    { isReady: () => true, navigate },
    { runAfterTransition: (task) => (showSheet = task) },
  );
  isLaunching = false;
  if (routes.length === 0 || routes.some((route) => route.name === 'Main')) return null;

  takePendingPush();
  early = null;
  const target = routes[routes.length - 1].name;
  followUp = () => {
    // The sheet is a native modal, which would show above the bloom. Skip it if
    // the person has already moved on.
    if (!peekPendingPush() && navigationRef.getCurrentRoute()?.name === target) showSheet?.();
  };
  return [{ name: 'Main' }, ...routes];
};

/** What is left to do once the launch bloom has faded over a tapped screen. */
export const takeLaunchFollowUp = () => {
  const task = followUp;
  followUp = null;
  return task;
};

/** Test-only reset of module state. */
export const resetLaunchPushForTests = () => {
  early = null;
  followUp = null;
};
