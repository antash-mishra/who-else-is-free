import { useEffect, useState } from 'react';

import { Alert } from 'react-native';

import { ApiError } from '@api/errors';
import { useAuth } from '@context/AuthContext';
import { useBloom } from '@context/BloomContext';
import { useChat } from '@context/ChatContext';
import { useNotifications } from '@context/NotificationsContext';
import { openNotification, PushData, resolutionRequestFromPushData } from '@context/pushRouting';
import { navigationRef } from '@navigation/navigationRef';
import {
  queuePush,
  subscribePendingPush,
  takePendingPush,
  trackPushOpening,
} from '@navigation/pendingPush';
import { logger } from '@services/logger';

const FAILED_TITLE = "Couldn't open this notification";

// An alert rather than a notice on Discover: the tap may have come while the
// person was elsewhere in the app, and a failure must not move them.
const showOpenFailure = (error: unknown, push: PushData) => {
  if (error instanceof ApiError && (error.status === 400 || error.status === 404)) {
    Alert.alert(FAILED_TITLE, 'It is no longer available.');
    return;
  }
  Alert.alert(FAILED_TITLE, 'Check your connection and try again.', [
    { text: 'Not now', style: 'cancel' },
    { text: 'Try again', onPress: () => queuePush(push) },
  ]);
};

/**
 * Opens the tapped push once Main is mounted (so Splash and onboarding have
 * finished), the launch bloom has faded and someone is fully signed in. Signing
 * in resets the stack to Main or Onboarding, so it must be over first. Mount
 * inside the Main tabs, beside the plan link opener.
 */
export const usePendingPushOpener = () => {
  const { transitionComplete } = useBloom();
  const { token, user, isSigningIn, authFetch } = useAuth();
  const { setActiveConversation } = useChat();
  const { refreshUnreadCount } = useNotifications();
  const [pendingVersion, setPendingVersion] = useState(0);
  const isSignedIn = Boolean(user?.profileComplete) && !isSigningIn;

  useEffect(() => subscribePendingPush(() => setPendingVersion((value) => value + 1)), []);

  useEffect(() => {
    if (!transitionComplete || !token || !isSignedIn) return;
    const push = takePendingPush();
    const request = push && resolutionRequestFromPushData(push);
    if (!request) return;

    const open = async () => {
      try {
        await trackPushOpening(
          openNotification({
            request,
            token,
            setActiveConversation,
            navigator: navigationRef,
            fetchImpl: authFetch,
          }),
        );
      } catch (error) {
        logger.warn('push: notification action resolution failed', error);
        showOpenFailure(error, push);
        return;
      }
      refreshUnreadCount().catch((error: unknown) => {
        logger.warn('push: unread count refresh failed', error);
      });
    };
    void open();
  }, [
    authFetch,
    isSignedIn,
    pendingVersion,
    refreshUnreadCount,
    setActiveConversation,
    token,
    transitionComplete,
  ]);
};
