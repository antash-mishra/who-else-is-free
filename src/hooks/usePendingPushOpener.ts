import { useEffect, useState } from 'react';

import { Alert } from 'react-native';

import { ApiError } from '@api/errors';
import { useAuth } from '@context/AuthContext';
import { useBloom } from '@context/BloomContext';
import { useChat } from '@context/ChatContext';
import { useNotifications } from '@context/NotificationsContext';
import { openNotification, PushData, resolutionRequestFromPushData } from '@context/pushRouting';
import { takeLaunchFollowUp, takeLaunchResolution } from '@navigation/launchPush';
import { navigationRef } from '@navigation/navigationRef';
import {
  queuePush,
  subscribePendingPush,
  takePendingPush,
  trackPushOpening,
} from '@navigation/pendingPush';
import { logger } from '@services/logger';

const FAILED_TITLE = "Couldn't open this notification";

// The newest tap being opened; answers to older ones are ignored.
let latestOpening = 0;

const isOnboarding = () =>
  navigationRef.getRootState()?.routes.some((route) => route.name === 'Onboarding') ?? false;

// The tap stays queued, so it opens after signing in.
const askToSignIn = (push: PushData) => {
  queuePush(push);
  Alert.alert("You've been signed out", 'Sign in to open this notification.');
};

// Alerts rather than a notice on Discover: the tap may have come while the
// person was elsewhere in the app, and a failure must not move them.
const showOpenFailure = (error: unknown, push: PushData, hasSession: () => boolean) => {
  if (!hasSession()) {
    askToSignIn(push);
    return;
  }
  const status = error instanceof ApiError ? error.status : null;
  if (status === 400 || status === 404) {
    Alert.alert(FAILED_TITLE, 'It is no longer available.');
    return;
  }
  // A 401 with the session intact means the refresh could not reach the server.
  const message =
    status === null || status === 401
      ? 'Check your connection and try again.'
      : 'Something went wrong. Please try again.';
  Alert.alert(FAILED_TITLE, message, [
    { text: 'Not now', style: 'cancel' },
    {
      text: 'Try again',
      onPress: () => (hasSession() ? queuePush(push) : askToSignIn(push)),
    },
  ]);
};

/**
 * Opens the tapped push once Main is mounted (so Splash and onboarding have
 * finished), the launch bloom has faded and sign-in is over, because signing in
 * resets the stack. A new member's reset goes to Onboarding: their tap is queued
 * again until Main returns. Do not wait for a complete profile, because creating
 * a plan while signed out can lead to Main without one. Mount inside the Main
 * tabs, beside the plan link opener. A tap answered during the splash opens
 * there instead (`launchPush.ts`).
 */
export const usePendingPushOpener = () => {
  const { transitionComplete } = useBloom();
  const { token, user, isSigningIn, hasSession, authFetch } = useAuth();
  const { setActiveConversation } = useChat();
  const { refreshUnreadCount } = useNotifications();
  const userId = user?.id;
  const [pendingVersion, setPendingVersion] = useState(0);

  useEffect(() => subscribePendingPush(() => setPendingVersion((value) => value + 1)), []);

  // The splash already opened the tap: finish it now that the bloom has gone.
  useEffect(() => {
    if (!transitionComplete) return;
    const followUp = takeLaunchFollowUp();
    if (!followUp) return;
    followUp();
    refreshUnreadCount().catch((error: unknown) => {
      logger.warn('push: unread count refresh failed', error);
    });
  }, [refreshUnreadCount, transitionComplete]);

  useEffect(() => {
    if (!transitionComplete || !token || isSigningIn) return;
    const push = takePendingPush();
    const request = push && resolutionRequestFromPushData(push);
    if (!request) return;
    latestOpening += 1;
    const opening = latestOpening;
    const isLatest = () => opening === latestOpening;

    const open = async () => {
      try {
        await trackPushOpening(
          openNotification({
            request,
            token,
            setActiveConversation,
            navigator: navigationRef,
            fetchImpl: authFetch,
            resolution: takeLaunchResolution(push, userId),
            canRoute: () => isLatest() && !isOnboarding(),
          }),
        );
      } catch (error) {
        logger.warn('push: notification action resolution failed', error);
        if (isLatest()) showOpenFailure(error, push, hasSession);
        return;
      }
      if (isLatest() && isOnboarding()) queuePush(push);
      refreshUnreadCount().catch((error: unknown) => {
        logger.warn('push: unread count refresh failed', error);
      });
    };
    void open();
  }, [
    authFetch,
    hasSession,
    isSigningIn,
    pendingVersion,
    refreshUnreadCount,
    setActiveConversation,
    token,
    transitionComplete,
    userId,
  ]);
};
