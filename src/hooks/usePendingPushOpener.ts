import { useEffect, useState } from 'react';

import { useAuth } from '@context/AuthContext';
import { useBloom } from '@context/BloomContext';
import { useChat } from '@context/ChatContext';
import { useNotifications } from '@context/NotificationsContext';
import { openNotification, resolutionRequestFromPushData } from '@context/pushRouting';
import { navigationRef } from '@navigation/navigationRef';
import { subscribePendingPush, takePendingPush } from '@navigation/pendingPush';
import { logger } from '@services/logger';

/**
 * Opens the tapped push once Main is mounted (so Splash and onboarding have
 * finished), the launch bloom has faded and the session is restored. Mount
 * inside the Main tabs, beside the plan link opener.
 */
export const usePendingPushOpener = () => {
  const { transitionComplete } = useBloom();
  const { token, authFetch } = useAuth();
  const { setActiveConversation } = useChat();
  const { refreshUnreadCount } = useNotifications();
  const [pendingVersion, setPendingVersion] = useState(0);

  useEffect(() => subscribePendingPush(() => setPendingVersion((value) => value + 1)), []);

  useEffect(() => {
    if (!transitionComplete || !token) return;
    const push = takePendingPush();
    const request = push && resolutionRequestFromPushData(push);
    if (!request) return;
    openNotification({
      request,
      token,
      setActiveConversation,
      navigator: navigationRef,
      fetchImpl: authFetch,
    })
      .then(() => refreshUnreadCount())
      .catch((error: unknown) => {
        logger.warn('push: notification action resolution failed', error);
      });
  }, [
    authFetch,
    pendingVersion,
    refreshUnreadCount,
    setActiveConversation,
    token,
    transitionComplete,
  ]);
};
