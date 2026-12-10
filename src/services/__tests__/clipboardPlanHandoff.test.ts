import { Platform } from 'react-native';

import * as Clipboard from 'expo-clipboard';
import * as SecureStore from 'expo-secure-store';

import {
  CLIPBOARD_PLAN_CHECKED_KEY,
  consumeClipboardPlanCheck,
} from '@services/clipboardPlanHandoff';

let mockPasteButtonAvailable = true;

jest.mock('expo-clipboard', () => ({
  get isPasteButtonAvailable() {
    return mockPasteButtonAvailable;
  },
  hasUrlAsync: jest.fn(),
}));
jest.mock('@services/logger', () => ({
  logger: { warn: jest.fn(), error: jest.fn(), log: jest.fn() },
}));

const mockHasUrl = Clipboard.hasUrlAsync as jest.Mock;
const originalOS = Platform.OS;

const setOS = (os: typeof Platform.OS) => {
  Object.defineProperty(Platform, 'OS', { configurable: true, get: () => os });
};

beforeEach(async () => {
  jest.clearAllMocks();
  setOS('ios');
  mockPasteButtonAvailable = true;
  mockHasUrl.mockResolvedValue(true);
  await SecureStore.deleteItemAsync(CLIPBOARD_PLAN_CHECKED_KEY);
});

afterAll(() => setOS(originalOS));

it('offers once when the clipboard holds a URL, then marks the check done', async () => {
  await expect(consumeClipboardPlanCheck({ skip: false })).resolves.toBe(true);
  await expect(SecureStore.getItemAsync(CLIPBOARD_PLAN_CHECKED_KEY)).resolves.toBe('1');

  await expect(consumeClipboardPlanCheck({ skip: false })).resolves.toBe(false);
  expect(mockHasUrl).toHaveBeenCalledTimes(1);
});

it('does not offer without a URL, and still marks the check done', async () => {
  mockHasUrl.mockResolvedValue(false);

  await expect(consumeClipboardPlanCheck({ skip: false })).resolves.toBe(false);
  await expect(SecureStore.getItemAsync(CLIPBOARD_PLAN_CHECKED_KEY)).resolves.toBe('1');
});

it('is skipped once the flag is set', async () => {
  await SecureStore.setItemAsync(CLIPBOARD_PLAN_CHECKED_KEY, '1');

  await expect(consumeClipboardPlanCheck({ skip: false })).resolves.toBe(false);
  expect(mockHasUrl).not.toHaveBeenCalled();
});

it('is a no-op on Android', async () => {
  setOS('android');

  await expect(consumeClipboardPlanCheck({ skip: false })).resolves.toBe(false);
  expect(mockHasUrl).not.toHaveBeenCalled();
  await expect(SecureStore.getItemAsync(CLIPBOARD_PLAN_CHECKED_KEY)).resolves.toBeNull();
});

it('skips and marks done when a plan link already opened the app', async () => {
  await expect(consumeClipboardPlanCheck({ skip: true })).resolves.toBe(false);
  expect(mockHasUrl).not.toHaveBeenCalled();
  await expect(SecureStore.getItemAsync(CLIPBOARD_PLAN_CHECKED_KEY)).resolves.toBe('1');
});

it('skips before iOS 16, where there is no system Paste button', async () => {
  mockPasteButtonAvailable = false;

  await expect(consumeClipboardPlanCheck({ skip: false })).resolves.toBe(false);
  expect(mockHasUrl).not.toHaveBeenCalled();
});

it('treats a failed URL check as nothing to offer', async () => {
  mockHasUrl.mockRejectedValue(new Error('unavailable'));

  await expect(consumeClipboardPlanCheck({ skip: false })).resolves.toBe(false);
});
