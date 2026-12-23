import { useEffect, useState } from 'react';

import { resolveNotificationAction } from '@api/notifications';
import { useAuth } from '@context/AuthContext';
import { resolutionRequestFromPushData } from '@context/pushRouting';
import { resolveLaunchPush } from '@navigation/launchPush';
import { peekPendingPush, subscribePendingPush } from '@navigation/pendingPush';

/** Asks where a tapped push leads while the splash is still showing. */
export const useLaunchPush = () => {
  const { token, user, isSigningIn, authFetch } = useAuth();
  const [pendingVersion, setPendingVersion] = useState(0);
  // Without a complete profile the splash leads to Onboarding, not Main.
  const userId = user?.profileComplete && !isSigningIn ? user.id : null;

  useEffect(() => subscribePendingPush(() => setPendingVersion((value) => value + 1)), []);

  useEffect(() => {
    const push = peekPendingPush();
    const request = push && resolutionRequestFromPushData(push);
    if (!request || !token || userId == null) return;
    resolveLaunchPush(push, userId, () => resolveNotificationAction(token, request, authFetch));
  }, [authFetch, pendingVersion, token, userId]);
};
