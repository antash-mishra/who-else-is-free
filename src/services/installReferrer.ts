import { Platform } from 'react-native';

import { requireOptionalNativeModule } from 'expo-modules-core';
import * as SecureStore from 'expo-secure-store';

import { parseInstallReferrerPlanCode } from '@utils/planLink';

import { logger } from './logger';

interface InstallReferrerModule {
  getInstallReferrer(): Promise<string | null>;
}

export const INSTALL_REFERRER_CHECKED_KEY = 'whoelseisfree.installReferrerChecked';
export const INSTALL_REFERRER_TIMEOUT_MS = 3_000;

const withTimeout = <T>(promise: Promise<T>, timeoutMs: number, fallback: T): Promise<T> =>
  new Promise((resolve) => {
    const timer = setTimeout(() => resolve(fallback), timeoutMs);
    promise.then(
      (value) => {
        clearTimeout(timer);
        resolve(value);
      },
      (error: unknown) => {
        clearTimeout(timer);
        logger.warn('install referrer: read failed', error);
        resolve(fallback);
      },
    );
  });

const readInstallReferrer = (): Promise<string | null> => {
  // Optional: a JS bundle delivered over the air to an older native build
  // has no module, and the lookup must not throw there.
  const native = requireOptionalNativeModule<InstallReferrerModule>('InstallReferrer');
  if (!native) return Promise.resolve(null);
  try {
    return withTimeout(native.getInstallReferrer(), INSTALL_REFERRER_TIMEOUT_MS, null);
  } catch (error) {
    logger.warn('install referrer: read failed', error);
    return Promise.resolve(null);
  }
};

/**
 * On the first launch after an Android install, returns the plan code the Play
 * Store carried in the install referrer (`plan={code}`), if any. Every later
 * launch, iOS, and every failure return null. Never throws and never waits
 * longer than the referrer timeout.
 */
export const consumeInstallReferrerPlanCode = async (): Promise<string | null> => {
  if (Platform.OS !== 'android') return null;
  try {
    const checked = await SecureStore.getItemAsync(INSTALL_REFERRER_CHECKED_KEY);
    if (checked) return null;
  } catch (error) {
    // Unreadable storage (e.g. restored from a backup without its key): skip
    // rather than risk reopening an old plan on every launch.
    logger.warn('install referrer: flag unreadable', error);
    return null;
  }

  const referrer = await readInstallReferrer();
  try {
    await SecureStore.setItemAsync(INSTALL_REFERRER_CHECKED_KEY, '1');
  } catch (error) {
    logger.warn('install referrer: flag not saved', error);
    return null;
  }
  return parseInstallReferrerPlanCode(referrer);
};
