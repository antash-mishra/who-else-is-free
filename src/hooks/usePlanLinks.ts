import { useEffect, useState } from 'react';

import { Linking } from 'react-native';

import { useBloom } from '@context/BloomContext';
import { navigationRef } from '@navigation/navigationRef';
import {
  hasPendingPlanLink,
  openPlanLink,
  queuePlanLink,
  queuePlanLinkUrl,
  setLaunchPlanLinkCapture,
  subscribePendingPlanLink,
  takePendingPlanLink,
} from '@navigation/planLinks';
import { consumeInstallReferrerPlanCode } from '@services/installReferrer';
import { logger } from '@services/logger';

// Remember the last cold-start URL consumed in this JS process so a JS tree
// remount does not reopen a stale launch URL, while a recreated Android
// Activity launched by a new link intent is still captured.
let lastHandledInitialUrl: string | null | undefined;

/**
 * Captures plan links for the whole app lifetime: the URL that launched the
 * app, links tapped while it runs, and (first Android launch only) the Play
 * install referrer. Mount once, above every route.
 */
export const usePlanLinkCapture = () => {
  useEffect(() => {
    let cancelled = false;

    const subscription = Linking.addEventListener('url', ({ url }) => {
      queuePlanLinkUrl(url);
    });

    const captureLaunch = async () => {
      let launchedFromLink = false;
      try {
        const initialUrl = await Linking.getInitialURL();
        if (initialUrl !== lastHandledInitialUrl) {
          lastHandledInitialUrl = initialUrl;
          launchedFromLink = !cancelled && queuePlanLinkUrl(initialUrl);
        }
      } catch (error) {
        logger.warn('plan link: initial URL unavailable', error);
      }
      // Always consume the first-launch referrer so it cannot fire later, but
      // a link the person tapped wins over the install that preceded it.
      const referrerCode = await consumeInstallReferrerPlanCode();
      if (!cancelled && referrerCode && !launchedFromLink && !hasPendingPlanLink()) {
        queuePlanLink({ code: referrerCode, via: 'install_referrer' });
      }
    };
    setLaunchPlanLinkCapture(captureLaunch());

    return () => {
      cancelled = true;
      subscription.remove();
    };
  }, []);
};

/**
 * Opens the pending plan link once Main is mounted (so Splash and onboarding
 * have finished) and the launch bloom has faded, like the startup permission
 * prompts. Mount inside the Main tabs.
 */
export const usePendingPlanLinkOpener = () => {
  const { transitionComplete } = useBloom();
  const [pendingVersion, setPendingVersion] = useState(0);

  useEffect(() => subscribePendingPlanLink(() => setPendingVersion((value) => value + 1)), []);

  useEffect(() => {
    if (!transitionComplete) return;
    const link = takePendingPlanLink();
    if (!link) return;
    openPlanLink(link, navigationRef).catch((error: unknown) => {
      logger.warn('plan link: could not open plan', error);
    });
  }, [pendingVersion, transitionComplete]);
};

/** Test-only reset of the cold-start guard. */
export const resetPlanLinkCaptureForTests = () => {
  lastHandledInitialUrl = undefined;
};
