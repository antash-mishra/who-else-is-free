import { Platform } from 'react-native';

import * as Clipboard from 'expo-clipboard';
import * as SecureStore from 'expo-secure-store';

import { logger } from './logger';

/**
 * Set on the first iOS launch once the clipboard has been looked at (or the
 * check was skipped), so the paste offer appears at most once per install.
 */
export const CLIPBOARD_PLAN_CHECKED_KEY = 'whoelseisfree.clipboardPlanChecked';

/**
 * iOS has no install referrer. The plan page copies its link when the App
 * Store button is tapped, so on the first launch after install the clipboard
 * may hold the plan the person was looking at.
 *
 * Returns true when the paste offer should be shown: iOS 16+ (the system
 * Paste button reads the clipboard without the "Allow Paste" alert), the
 * first launch, no plan link already arrived (`skip`), and the clipboard
 * holds a URL. `hasUrlAsync` only reports whether a URL is there; it neither
 * reads the contents nor prompts. Every iOS call marks the check done, so it
 * runs once per install. Never throws.
 */
export const consumeClipboardPlanCheck = async ({ skip }: { skip: boolean }): Promise<boolean> => {
  if (Platform.OS !== 'ios') return false;
  try {
    if (await SecureStore.getItemAsync(CLIPBOARD_PLAN_CHECKED_KEY)) return false;
  } catch (error) {
    logger.warn('clipboard plan: flag unreadable', error);
    return false;
  }
  try {
    await SecureStore.setItemAsync(CLIPBOARD_PLAN_CHECKED_KEY, '1');
  } catch (error) {
    // Without the flag the offer could return on every launch.
    logger.warn('clipboard plan: flag not saved', error);
    return false;
  }
  if (skip || !Clipboard.isPasteButtonAvailable) return false;
  try {
    return await Clipboard.hasUrlAsync();
  } catch (error) {
    logger.warn('clipboard plan: URL check failed', error);
    return false;
  }
};
